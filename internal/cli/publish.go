package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"DevShopChatBoard/internal/board"
	"DevShopChatBoard/internal/fileio"
	"DevShopChatBoard/internal/gitx"
	"DevShopChatBoard/internal/publish"
)

func cmdPublish(p *project, args []string) error {
	fs := newFlags(p.env, "publish", "publish")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := wantArgs(pos, 0, "publish"); err != nil {
		return err
	}
	if err := p.needSprint(); err != nil {
		return err
	}
	cards, err := p.loadBoard()
	if err != nil {
		return err
	}
	if err := p.publishBoard(cards); err != nil {
		return err
	}
	fmt.Fprintf(p.out(), "Published %s\n", p.rel(filepath.Join(p.sprint.Dir, "site", "index.html")))
	return nil
}

func (p *project) refreshSprint() error {
	cards, err := p.loadBoard()
	if err != nil {
		return err
	}
	if err := writeChecklist(filepath.Join(p.sprint.Dir, "todo.md"), p.sprint.ID, cards); err != nil {
		return err
	}
	return p.publishBoard(cards)
}

func writeChecklist(path, sprintID string, cards []*board.Card) error {
	var doc strings.Builder
	fmt.Fprintf(&doc, "# %s checklist\n\n", sprintID)
	for _, c := range cards {
		mark := " "
		if c.Status == board.Done {
			mark = "x"
		}
		title := strings.Join(strings.Fields(c.Title), " ")
		fmt.Fprintf(&doc, "- [%s] %s %s (P%d, %s", mark, c.ID, title, c.Priority, c.Status)
		if c.Assignee != "" {
			fmt.Fprintf(&doc, ", %s", c.Assignee)
		}
		fmt.Fprintln(&doc, ")")
	}
	return fileio.WriteAtomic(path, []byte(doc.String()))
}

func (p *project) publishBoard(cards []*board.Card) error {
	msgs, err := p.mail.List()
	if err != nil {
		return err
	}
	patches := make(map[string][]byte)
	for _, c := range cards {
		patch, err := p.cardPatch(c)
		if err != nil {
			return err
		}
		patches[c.ID] = patch
	}
	sortCards(cards)
	return publish.Site(filepath.Join(p.sprint.Dir, "site"), publish.Snapshot{
		Sprint: p.sprint, Cards: cards, Messages: msgs, Roles: p.cfg.RoleNames(), Patches: patches,
	})
}

func (p *project) pullRequestPath(id, suffix string) string {
	return filepath.Join(p.sprint.Dir, "prs", id+suffix)
}

func (p *project) cardPatch(c *board.Card) ([]byte, error) {
	switch c.Status {
	case board.PR, board.Done, board.Split:
		data, err := os.ReadFile(p.pullRequestPath(c.ID, ".patch"))
		if err == nil || !errors.Is(err, os.ErrNotExist) {
			return data, err
		}
	}
	if c.Branch == "" || !gitx.HasBranch(p.repo(), c.Branch) {
		return nil, nil
	}
	return p.diff(c)
}
