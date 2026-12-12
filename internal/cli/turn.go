package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"DevShopChatBoard/internal/agent"
	"DevShopChatBoard/internal/board"
	"DevShopChatBoard/internal/config"
	"DevShopChatBoard/internal/gitx"
	"DevShopChatBoard/internal/pi"
	"DevShopChatBoard/internal/sprint"
	"github.com/gofrs/flock"
)

var errTurnBusy = errors.New("a Pi turn or planning session is already running for this sprint")

func cmdTurn(p *project, args []string) error {
	const synopsis = "turn <role> <ID>"
	fs := newFlags(p.env, "turn", synopsis)
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := wantArgs(pos, 2, synopsis); err != nil {
		return err
	}
	if p.role != config.User {
		return permissionError{"only the user can start a Pi turn"}
	}
	role := pos[0]
	if err := p.checkRoles("turn role", []string{role}, false); err != nil {
		return err
	}
	return p.withTurns(func() error {
		var c *board.Card
		if err := p.onSprint(func() error {
			var err error
			c, err = p.cards.Get(pos[1])
			if err == nil && !canRunTurn(role, c) {
				return fmt.Errorf("%s has no %s turn for %s", c.ID, role, c.Status)
			}
			return err
		}); err != nil {
			return err
		}
		return p.runCardTurn(role, c)
	})
}

// withTurns holds the sprint's turn lock while leaving the project lock free
// for CLI calls made by Pi.
func (p *project) withTurns(fn func() error) (err error) {
	if err := withProjectLock(p.root, p.needSprint); err != nil {
		return err
	}
	logDir := p.logDir()
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		return err
	}
	lock := flock.New(filepath.Join(logDir, ".turn.lock"))
	locked, err := lock.TryLock()
	if err != nil {
		return err
	}
	if !locked {
		return errTurnBusy
	}
	defer func() { err = errors.Join(err, lock.Unlock()) }()
	return fn()
}

func (p *project) logDir() string { return filepath.Join(p.sprint.Dir, "logs") }

// onSprint serializes a short operation and checks that the sprint captured
// by withTurns is still active.
func (p *project) onSprint(fn func() error) error {
	return withProjectLock(p.root, func() error {
		current, err := sprint.Current(p.root)
		if err != nil {
			return err
		}
		if current.ID != p.sprint.ID {
			return fmt.Errorf("%s closed while the command was running", p.sprint.ID)
		}
		p.sprint = current
		return fn()
	})
}

func canRunTurn(role string, c *board.Card) bool {
	switch c.Status {
	case board.InProgress:
		return c.Assignee == role
	case board.Review:
		if role == c.Assignee || !slices.Contains(c.Reviewers, role) {
			return false
		}
		for _, event := range reviewEvents(c) {
			if event.By == role {
				return false
			}
		}
		return true
	case board.QA:
		return role == "qa"
	}
	return false
}

func (p *project) runCardTurn(role string, c *board.Card) error {
	dir := p.worktree(c)
	if err := gitx.CheckWorktree(p.repo(), c.Branch, dir); err != nil {
		return err
	}
	brief, err := agent.ReadBrief(p.root, role)
	if err != nil {
		return err
	}
	msgs, err := p.mail.List()
	if err != nil {
		return err
	}
	diff, err := p.diff(c)
	if err != nil {
		return err
	}
	prompt, err := agent.CardPrompt(role, brief, c, msgs, diff, p.cfg.Pi.PromptMaxBytes)
	if err != nil {
		return err
	}
	_, err = p.runModelTurn(role, c.ID, c.ID, dir, prompt, p.cfg.Roles[role].Tools)
	return err
}

func (p *project) runModelTurn(role, task, cardID, dir, prompt string, tools []string) (summary pi.Summary, err error) {
	executable, err := os.Executable()
	if err != nil {
		return summary, err
	}
	env := append(gitx.Identity(role),
		"DEVSHOP_HOME="+p.root, "DEVSHOP_ROLE="+role, "DEVSHOP_SPRINT="+p.sprint.ID, "DEVSHOP_CARD="+cardID,
		"PATH="+filepath.Dir(executable)+string(os.PathListSeparator)+os.Getenv("PATH"),
	)
	provider, model := p.cfg.ModelFor(role)
	log, err := os.CreateTemp(p.logDir(), time.Now().UTC().Format("20060102T150405Z")+"-"+role+"-"+task+"-*.jsonl")
	if err != nil {
		return summary, err
	}
	defer func() { err = errors.Join(err, log.Close()) }()
	if err := p.env.Context.Err(); err != nil {
		return summary, err
	}
	fmt.Fprintf(p.out(), "Running %s on %s with %s/%s\nLog %s\n", role, task, provider, model, p.rel(log.Name()))
	launch := p.env.runPi
	if launch == nil {
		launch = pi.Run
	}
	var systemPrompt string
	if strings.HasPrefix(task, "plan-") {
		systemPrompt = "You are writing an artifact for a software sprint. The context contains the information you need. Write the requested artifact directly as the final reply."
	}
	summary, err = launch(pi.Request{
		Command: p.cfg.Pi.Command, Dir: dir, Provider: provider, Model: model, Tools: tools,
		Prompt: prompt, SystemPrompt: systemPrompt, Env: env, Timeout: p.cfg.Pi.TurnTimeout,
	}, log)
	fmt.Fprintf(p.out(), "%d tool calls, %d tool errors, %d malformed JSONL records (%s)\n",
		summary.ToolCalls, summary.ToolErrors, summary.MalformedLines, summary.Elapsed.Round(time.Millisecond))
	if summary.FinalText != "" {
		fmt.Fprintln(p.out(), firstLine(summary.FinalText, 240))
	}
	return summary, err
}
