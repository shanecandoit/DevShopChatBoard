package cli

import (
	"errors"
	"fmt"

	"DevShopChatBoard/internal/agent"
	"DevShopChatBoard/internal/board"
	"DevShopChatBoard/internal/config"
	"DevShopChatBoard/internal/gitx"
	"DevShopChatBoard/internal/mail"
)

func cmdRounds(p *project, args []string, command string) error {
	synopsis := command
	if command == "run" {
		synopsis += " [--rounds N]"
	}
	fs := newFlags(p.env, command, synopsis)
	limit := 1
	if command == "run" {
		fs.IntVar(&limit, "rounds", 0, "maximum rounds (0 runs until the team stalls or is idle)")
	}
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := wantArgs(pos, 0, synopsis); err != nil {
		return err
	}
	if limit < 0 {
		return usagef("--rounds must be zero or greater")
	}
	if p.role != config.User {
		return permissionError{"only the user can run sprint rounds"}
	}
	return p.withTurns(func() error {
		for n := 1; (limit == 0 || n <= limit) && p.env.Context.Err() == nil; n++ {
			fmt.Fprintf(p.out(), "Round %d\n", n)
			played, progress, err := p.runRound()
			if err != nil {
				return err
			}
			if p.env.Context.Err() != nil {
				break
			}
			if !played {
				fmt.Fprintln(p.out(), "No roles have work.")
				break
			}
			if !progress {
				fmt.Fprintln(p.out(), "No turn changed a card, committed work, or advanced the inbox.")
				break
			}
		}
		if p.env.Context.Err() != nil {
			fmt.Fprintln(p.out(), "Stopped between turns.")
		}
		return nil
	})
}

func (p *project) runRound() (played, progress bool, err error) {
	defer func() { err = errors.Join(err, p.onSprint(p.refreshSprint)) }()
	if err := p.onSprint(func() error { _, err := p.loadBoard(); return err }); err != nil {
		return false, false, err
	}
	for _, role := range p.cfg.Rules.TurnOrder {
		if p.env.Context.Err() != nil {
			break
		}
		task, pickErr := p.pickTurn(role)
		if pickErr != nil {
			err = errors.Join(err, fmt.Errorf("%s: %w", role, pickErr))
			continue
		}
		if p.env.Context.Err() != nil {
			break
		}
		if task.message == nil && task.card == nil {
			continue
		}
		played = true
		if task.message != nil {
			turnErr := p.runMailTurn(role, task.message)
			if stop := p.env.Context.Err(); stop != nil && errors.Is(turnErr, stop) {
				break
			}
			progress = progress || turnErr == nil
			err = errors.Join(err, turnErr)
			continue
		}
		changed, turnErr := p.playCardTurn(role, task)
		if stop := p.env.Context.Err(); stop != nil && errors.Is(turnErr, stop) {
			break
		}
		progress = progress || changed
		err = errors.Join(err, turnErr)
	}
	return played, progress, err
}

type turnWork struct {
	message      *mail.Message
	card         *board.Card
	started      bool
	messageCount int
}

func (p *project) pickTurn(role string) (work turnWork, err error) {
	err = p.onSprint(func() error {
		msgs, err := p.mail.List()
		if err != nil {
			return err
		}
		for _, m := range msgs {
			if m.IsFor(role) && !m.IsReadBy(role) {
				work.message = m
				return nil
			}
		}
		cards, err := p.cards.List()
		if err != nil {
			return err
		}
		sortCards(cards)
		for _, c := range cards {
			if canRunTurn(role, c) {
				work.card, work.messageCount = c, len(msgs)
				return nil
			}
			if c.Status != board.Todo || c.Assignee != role {
				continue
			}
			var waiting waitingDependency
			if err := p.checkDependencies(c); errors.As(err, &waiting) {
				continue
			} else if err != nil {
				return err
			}
			asRole := *p
			asRole.role = role
			if err := asRole.startWorktree(c); err != nil {
				return err
			}
			if err := asRole.saveMove(c, board.InProgress, false, "Picked up in a sprint round"); err != nil {
				return err
			}
			work.card, work.started, work.messageCount = c, true, len(msgs)
			return nil
		}
		return nil
	})
	return work, err
}

func (p *project) playCardTurn(role string, work turnWork) (bool, error) {
	c := work.card
	if c.Status == board.InProgress && c.Branch == "" {
		if err := p.onSprint(func() error {
			asRole := *p
			asRole.role = role
			return asRole.startWorktree(c)
		}); err != nil {
			return false, err
		}
		work.started = true
	}
	before, err := gitx.BranchTip(p.repo(), c.Branch)
	if err != nil {
		return work.started, err
	}
	if err := p.runCardTurn(role, c); err != nil {
		return work.started, fmt.Errorf("%s on %s: %w", role, c.ID, err)
	}
	changed := work.started
	err = p.onSprint(func() error {
		latest, err := p.cards.Get(c.ID)
		if err != nil {
			return err
		}
		if len(latest.History) != len(c.History) {
			changed = true
			return nil
		}
		tip, err := gitx.BranchTip(p.repo(), c.Branch)
		if err != nil {
			return err
		}
		msgs, err := p.mail.List()
		changed = changed || tip != before || len(msgs) != work.messageCount
		return err
	})
	return changed, err
}

func (p *project) runMailTurn(role string, m *mail.Message) error {
	brief, err := agent.ReadBrief(p.root, role)
	if err != nil {
		return err
	}
	dir, cardID := p.repo(), ""
	if c, err := p.cards.Get(m.Thread); err == nil {
		cardID = c.ID
		if c.Branch != "" && c.Worktree != "" && gitx.CheckWorktree(dir, c.Branch, p.worktree(c)) == nil {
			dir = p.worktree(c)
		}
	}
	const instructions = `Handle this one unread message before looking for other work. Reply through devshop when a response is useful, then summarize the outcome.
Use devshop mail show <ID> to read a message and devshop mail send --to <role> --thread <thread> --subject "..." --body "..." to respond. Use devshop card show <ID> for card details.`
	context := fmt.Sprintf("Message %s\nThread %s\nFrom %s\nSubject %s\n\n%s", m.ID, m.Thread, m.From, m.Subject, m.Body)
	prompt, err := agent.RolePrompt(role, brief, instructions, context, p.cfg.Pi.PromptMaxBytes)
	if err != nil {
		return err
	}
	if _, err := p.runModelTurn(role, "mail-"+m.ID, cardID, dir, prompt, p.cfg.Roles[role].Tools); err != nil {
		return fmt.Errorf("%s on mail %s: %w", role, m.ID, err)
	}
	return p.onSprint(func() error {
		latest, err := p.mail.Get(m.ID)
		if err != nil {
			return err
		}
		return p.markRead(latest, role)
	})
}
