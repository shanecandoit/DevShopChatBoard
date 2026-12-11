package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"DevShopChatBoard/internal/agent"
	"DevShopChatBoard/internal/board"
	"DevShopChatBoard/internal/config"
	"DevShopChatBoard/internal/gitx"
	"DevShopChatBoard/internal/pi"
	"github.com/gofrs/flock"
)

func cmdTurn(p *project, args []string) (err error) {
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
		return errors.New("only the user can start a Pi turn")
	}
	role := pos[0]
	if err := p.checkRoles("turn role", []string{role}, false); err != nil {
		return err
	}
	if err := p.needSprint(); err != nil {
		return err
	}
	logDir := filepath.Join(p.sprint.Dir, "logs")
	if err := os.MkdirAll(logDir, 0o755); err != nil {
		return err
	}
	lock := flock.New(filepath.Join(logDir, ".turn.lock"))
	locked, err := lock.TryLock()
	if err != nil {
		return err
	}
	if !locked {
		return errors.New("a Pi turn is already running for this sprint")
	}
	defer func() { err = errors.Join(err, lock.Unlock()) }()

	c, err := p.cards.Get(pos[1])
	if err != nil {
		return err
	}
	if !canRunTurn(role, c) {
		return fmt.Errorf("%s has no %s turn for %s", c.ID, role, c.Status)
	}
	return p.runCardTurn(role, c, logDir)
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

func (p *project) runCardTurn(role string, c *board.Card, logDir string) (err error) {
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
	executable, err := os.Executable()
	if err != nil {
		return err
	}
	env := append(gitx.Identity(role),
		"DEVSHOP_HOME="+p.root, "DEVSHOP_ROLE="+role, "DEVSHOP_SPRINT="+p.sprint.ID, "DEVSHOP_CARD="+c.ID,
		"PATH="+filepath.Dir(executable)+string(os.PathListSeparator)+os.Getenv("PATH"),
	)
	provider, model := p.cfg.ModelFor(role)
	log, err := os.CreateTemp(logDir, time.Now().UTC().Format("20060102T150405Z")+"-"+role+"-"+c.ID+"-*.jsonl")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, log.Close()) }()
	fmt.Fprintf(p.out(), "Running %s on %s with %s/%s\nLog %s\n", role, c.ID, provider, model, p.rel(log.Name()))
	summary, err := pi.Run(pi.Request{
		Command: p.cfg.Pi.Command, Dir: dir, Provider: provider, Model: model, Tools: p.cfg.Roles[role].Tools,
		Prompt: prompt, Env: env, Timeout: p.cfg.Pi.TurnTimeout,
	}, log)
	fmt.Fprintf(p.out(), "%d tool calls, %d tool errors, %d malformed JSONL records (%s)\n",
		summary.ToolCalls, summary.ToolErrors, summary.MalformedLines, summary.Elapsed.Round(time.Millisecond))
	if summary.FinalText != "" {
		fmt.Fprintln(p.out(), firstLine(summary.FinalText, 240))
	}
	return err
}
