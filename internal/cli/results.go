package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"

	"DevShopChatBoard/internal/board"
	"DevShopChatBoard/internal/config"
	"DevShopChatBoard/internal/fileio"
	"DevShopChatBoard/internal/mail"
)

// syncWorkflow publishes the results recorded in card history. Publishing
// happens after the card is saved, so status can finish interrupted writes.
func (p *project) syncWorkflow(cards ...*board.Card) error {
	var sent map[string]bool
	for _, c := range cards {
		for i, event := range c.History {
			var subject string
			switch event.Event {
			case "review_approved":
				subject = "Review approved"
			case "review_changes":
				subject = "Review changes requested"
			case "qa_passed":
				subject = "QA passed"
			case "qa_failed":
				subject = "QA failed"
			case "split_requested":
				subject = "Split requested"
			default:
				continue
			}
			if sent == nil {
				msgs, err := p.mail.List()
				if err != nil {
					return err
				}
				sent = make(map[string]bool)
				for _, m := range msgs {
					sent[m.WorkflowEvent] = true
				}
			}
			if event.Event == "qa_passed" || event.Event == "qa_failed" {
				if err := p.writeQA(c, event, i); err != nil {
					return err
				}
			}
			key := fmt.Sprintf("%s/%d/%d/%s", c.ID, i, event.At.Unix(), event.Event)
			if sent[key] {
				continue
			}
			to := []string{config.User}
			switch {
			case event.Event == "split_requested":
				for _, role := range []string{"cto", "sr-dev"} {
					if p.cfg.IsRole(role) {
						to = append(to, role)
					}
				}
			case c.Assignee != "" && c.Assignee != config.User:
				to = append(to, c.Assignee)
			}
			if event.Event == "review_approved" && i+1 < len(c.History) &&
				c.History[i+1].To == string(board.QA) && p.cfg.IsRole("qa") && !slices.Contains(to, "qa") {
				to = append(to, "qa")
			}
			m := &mail.Message{
				Thread: c.ID, From: event.By, To: to, At: event.At, WorkflowEvent: key,
				Subject: subject + " for " + c.ID + " " + c.Title, Body: event.Note + "\n",
			}
			if err := p.mail.Send(m); err != nil {
				return err
			}
			sent[key] = true
		}
	}
	return nil
}

func (p *project) writeQA(c *board.Card, event board.Event, index int) error {
	dir := filepath.Join(p.sprint.Dir, "qa", c.ID)
	path := filepath.Join(dir, fmt.Sprintf("%04d.yaml", index+1))
	if _, err := os.Stat(path); err == nil {
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	report := struct {
		Card        string `yaml:"card"`
		board.Event `yaml:",inline"`
	}{c.ID, event}
	data, err := fileio.MarshalYAML(report)
	if err != nil {
		return err
	}
	return fileio.WriteAtomic(path, data)
}
