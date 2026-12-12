// Package cli implements the devshop command line.
//
// The same commands serve the person running devshop and the agents: an
// agent's turn runs with DEVSHOP_ROLE set, and the commands check what that
// role may do.
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"DevShopChatBoard/internal/board"
	"DevShopChatBoard/internal/config"
	"DevShopChatBoard/internal/mail"
	"DevShopChatBoard/internal/pi"
	"DevShopChatBoard/internal/sprint"
)

// Version is the devshop version.
const Version = "0.1.0-dev"

// Env is everything a command touches outside its arguments, so tests can
// run commands without a real terminal or working directory.
type Env struct {
	Context context.Context // cancellation is observed between turns
	Stdout  io.Writer
	Stderr  io.Writer
	Stdin   io.Reader
	Dir     string                  // working directory
	Getenv  func(key string) string // environment lookup
	runPi   func(pi.Request, *os.File) (pi.Summary, error)
}

const usage = `devshop runs a dev shop of AI agents through one sprint at a time.

Usage: devshop <command> [arguments]

Sprint:
  init --repo <url-or-path> --prompt "..."    start a sprint (--prompt-file reads a file)
  status                                      show the board
  merge <ID>                                  merge a card's PR
  close [--force]                             end the sprint
  doctor [--switch]                           check the tools and model tool calls
  turn <role> <ID>                            run one Pi turn on a card
  plan                                        draft the sprint plan and create cards
  step                                        run one round
  run [--rounds N]                            run rounds while the team has work
  publish                                     build the sprint's HTML board and inbox
  serve [--listen HOST:PORT] [--desktop]      serve the API and open the desktop client on request

Cards:
  card add "<title>" [flags]                  add a card (devshop card add -h lists flags)
  card show <ID>                              print a card
  card list [--status S] [--role R]           list cards
  card move <ID> <status> [--note "..."]      move a card along the board
  card diff <ID>                              show the committed card diff
  card split <ID> "<child>" "<child>" [...]   replace a card with smaller cards
  review <ID> approve|changes "notes"         submit a review as an assigned reviewer
  qa <ID> pass|fail "notes" [--test FILE]     record QA as the qa role
  priority <ID> <1-5>                         set a card's priority (1 is highest)

Mail:
  mail send --to <roles> --body "..."         send a message (--to team for everyone)
  mail list [--all] [--unread] [--thread T]   list your inbox
  mail show <ID>                              read a message

Environment:
  DEVSHOP_ROLE   who is acting: a role from devshop.yaml, or "user" (the default)
  DEVSHOP_HOME   the project folder (default: nearest folder with devshop.yaml)
`

// Run runs one devshop command and returns the process exit code:
// 0 for success, 1 for a failed command, 2 for a usage mistake.
func Run(args []string, env Env) int {
	if env.Getenv == nil {
		env.Getenv = func(string) string { return "" }
	}
	if env.Context == nil {
		env.Context = context.Background()
	}
	if env.Stdin == nil {
		env.Stdin = strings.NewReader("")
	}
	if len(args) == 0 {
		fmt.Fprint(env.Stderr, usage)
		return 2
	}
	switch args[0] {
	case "help", "-h", "--help":
		fmt.Fprint(env.Stdout, usage)
		return 0
	case "version", "--version":
		fmt.Fprintln(env.Stdout, "devshop", Version)
		return 0
	}

	err := dispatch(env, args[0], args[1:])
	if err == nil || errors.Is(err, flag.ErrHelp) {
		return 0
	}
	var reported reportedError
	if errors.As(err, &reported) {
		return 2 // the flag package already printed the problem and usage
	}
	fmt.Fprintln(env.Stderr, "devshop:", err)
	var ue usageError
	if errors.As(err, &ue) {
		fmt.Fprintln(env.Stderr, "Run 'devshop help' for usage.")
		return 2
	}
	return 1
}

func dispatch(env Env, name string, args []string) error {
	switch name {
	case "init":
		return cmdInit(env, args)
	case "status":
		return inProject(env, args, cmdStatus)
	case "close":
		return inProject(env, args, cmdClose)
	case "card":
		return inProject(env, args, cmdCard)
	case "priority":
		return inProject(env, args, cmdPriority)
	case "merge":
		return inProject(env, args, cmdMerge)
	case "review":
		return inProject(env, args, cmdReview)
	case "qa":
		return inProject(env, args, cmdQA)
	case "publish":
		return inProject(env, args, cmdPublish)
	case "serve":
		return cmdServe(env, args)
	case "doctor", "turn", "plan", "step", "run":
		// Pi may call devshop itself, so do not hold the project lock.
		p, err := openProject(env)
		if err != nil {
			return err
		}
		switch name {
		case "doctor":
			return cmdDoctor(p, args)
		case "plan":
			return cmdPlan(p, args)
		case "run", "step":
			return cmdRounds(p, args, name)
		}
		return cmdTurn(p, args)
	case "mail":
		return inProject(env, args, cmdMail)
	}
	return usagef("unknown command %q", name)
}

// usageError is a mistake in how a command was called.
type usageError struct{ msg string }

func (e usageError) Error() string { return e.msg }

func usagef(format string, a ...any) error { return usageError{fmt.Sprintf(format, a...)} }

type permissionError struct{ msg string }

func (e permissionError) Error() string { return e.msg }

// project is a command's view of the devshop project it runs in.
type project struct {
	env    Env
	root   string
	cfg    *config.Config
	role   string         // who is acting
	sprint *sprint.Sprint // set by needSprint
	cards  *board.Store   // set by needSprint
	mail   *mail.Store    // set by needSprint
}

func inProject(env Env, args []string, run func(*project, []string) error) error {
	p, err := openProject(env)
	if err != nil {
		return err
	}
	return withProjectLock(p.root, func() error { return run(p, args) })
}

func openProject(env Env) (*project, error) {
	root, err := config.FindRoot(env.Dir, env.Getenv)
	if err != nil {
		return nil, err
	}
	cfg, err := config.Load(root)
	if err != nil {
		return nil, err
	}
	role, err := actingRole(env, cfg)
	if err != nil {
		return nil, err
	}
	return &project{env: env, root: root, cfg: cfg, role: role}, nil
}

// actingRole reads DEVSHOP_ROLE. Unset means the user.
func actingRole(env Env, cfg *config.Config) (string, error) {
	role := strings.TrimSpace(env.Getenv("DEVSHOP_ROLE"))
	if role == "" || role == config.User {
		return config.User, nil
	}
	if !cfg.IsRole(role) {
		return "", permissionError{fmt.Sprintf("DEVSHOP_ROLE is %q, which is not a role in devshop.yaml (roles: %s)",
			role, strings.Join(cfg.RoleNames(), ", "))}
	}
	return role, nil
}

// needSprint loads the active sprint, which most commands work on.
func (p *project) needSprint() error {
	s, err := sprint.Current(p.root)
	if errors.Is(err, sprint.ErrNoActive) {
		return fmt.Errorf(`%w; start one with: devshop init --repo <url-or-path> --prompt "..."`, sprint.ErrNoActive)
	}
	if err != nil {
		return err
	}
	if id := p.env.Getenv("DEVSHOP_SPRINT"); id != "" && id != s.ID {
		return fmt.Errorf("this turn belongs to %s; the active sprint is %s", id, s.ID)
	}
	p.sprint = s
	p.cards = &board.Store{Dir: s.CardsDir(), Prefix: p.cfg.Rules.CardPrefix}
	p.mail = &mail.Store{Dir: s.MailDir()}
	return nil
}

// allocateCardIDs keeps IDs unique across sprints, since worktree paths and
// branches are shared by the project.
func (p *project) allocateCardIDs() error {
	all, err := sprint.All(p.root)
	if err != nil {
		return err
	}
	for _, s := range all {
		if s.ID == p.sprint.ID {
			continue
		}
		other := board.Store{Dir: s.CardsDir(), Prefix: p.cards.Prefix}
		n, err := other.NextNumber()
		if err != nil {
			return err
		}
		p.cards.FirstID = max(p.cards.FirstID, n)
	}
	return nil
}

func (p *project) out() io.Writer { return p.env.Stdout }

// rel shows a path relative to the project root, with forward slashes.
func (p *project) rel(path string) string {
	if r, err := filepath.Rel(p.root, path); err == nil {
		return filepath.ToSlash(r)
	}
	return path
}

// checkRoles makes sure every name is a configured role. With people set,
// "user" and "team" are allowed too (for mail).
func (p *project) checkRoles(what string, names []string, people bool) error {
	for _, n := range names {
		if p.cfg.IsRole(n) || (people && (n == config.User || n == config.Team)) {
			continue
		}
		valid := strings.Join(p.cfg.RoleNames(), ", ")
		if people {
			valid += ", user, team"
		}
		return fmt.Errorf("%s %q is not a role (roles: %s)", what, n, valid)
	}
	return nil
}
