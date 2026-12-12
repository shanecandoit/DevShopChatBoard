package cli

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"text/tabwriter"

	"DevShopChatBoard/internal/board"
	"DevShopChatBoard/internal/config"
	"DevShopChatBoard/internal/sprint"
)

// cmdStatus prints the active sprint's board.
func cmdStatus(p *project, args []string) error {
	fs := newFlags(p.env, "status", "status")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := wantArgs(pos, 0, "status"); err != nil {
		return err
	}
	if err := p.needSprint(); err != nil {
		if _, cerr := sprint.Current(p.root); errors.Is(cerr, sprint.ErrNoActive) {
			fmt.Fprintln(p.out(), "No active sprint.")
			fmt.Fprintln(p.out(), `Start one with: devshop init --repo <url-or-path> --prompt "..."`)
			return nil
		}
		return err
	}
	cards, err := p.loadBoard()
	if err != nil {
		return err
	}

	s := p.sprint
	fmt.Fprintf(p.out(), "%s (%s), started %s\n", s.ID, s.Status, s.StartedAt.Format("2006-01-02 15:04 MST"))
	fmt.Fprintf(p.out(), "Repo:   %s\n", s.RepoDir)
	fmt.Fprintf(p.out(), "Prompt: %s\n", firstLine(s.Prompt, 70))
	if s.Goal != "" {
		fmt.Fprintf(p.out(), "Goal:   %s\n", firstLine(s.Goal, 70))
	}

	byStatus := map[board.Status][]*board.Card{}
	for _, c := range cards {
		byStatus[c.Status] = append(byStatus[c.Status], c)
	}
	var counts []string
	for _, col := range board.Columns {
		n := len(byStatus[col])
		if n == 0 && (col == board.Blocked || col == board.Split) {
			continue // only show these when something is in them
		}
		counts = append(counts, fmt.Sprintf("%s %d", col, n))
	}
	fmt.Fprintf(p.out(), "\n%s\n", strings.Join(counts, " · "))

	if len(cards) == 0 {
		fmt.Fprintln(p.out(), "\nNo cards yet.")
	}
	for _, col := range board.Columns {
		list := byStatus[col]
		if len(list) == 0 {
			continue
		}
		sortCards(list)
		fmt.Fprintf(p.out(), "\n%s (%d)\n", col.Label(), len(list))
		tw := tabwriter.NewWriter(p.out(), 0, 0, 2, ' ', 0)
		for _, c := range list {
			fmt.Fprintf(tw, "  %s\tP%d\t%s\t%s%s\n", c.ID, c.Priority, orDash(c.Assignee), c.Title, cardNotes(c))
		}
		tw.Flush()
	}

	if n, err := p.unreadCount(); err != nil {
		return err
	} else if n > 0 {
		fmt.Fprintf(p.out(), "\nMail: %d unread for %s (devshop mail list)\n", n, p.role)
	}
	return nil
}

func (p *project) loadBoard() ([]*board.Card, error) {
	cards, err := p.cards.List()
	if err != nil {
		return nil, err
	}
	if err := p.syncWorkflow(cards...); err != nil {
		return nil, err
	}
	for _, c := range cards {
		if err := p.reconcileMerge(c); err != nil {
			return nil, err
		}
	}
	return cards, nil
}

// cmdClose ends the active sprint.
func cmdClose(p *project, args []string) error {
	fs := newFlags(p.env, "close", "close [--force]")
	force := fs.Bool("force", false, "close even though some cards are not done")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := wantArgs(pos, 0, "close [--force]"); err != nil {
		return err
	}
	if p.role != config.User {
		return permissionError{"only the user can close a sprint"}
	}
	if err := p.needSprint(); err != nil {
		return err
	}
	cards, err := p.cards.List()
	if err != nil {
		return err
	}
	var open []string
	for _, c := range cards {
		if c.Status.Open() {
			open = append(open, c.ID)
		}
	}
	if len(open) > 0 && !*force {
		return fmt.Errorf("%d cards are not done (%s); finish them or close anyway with --force",
			len(open), strings.Join(open, ", "))
	}
	if err := p.sprint.Close(); err != nil {
		return err
	}
	fmt.Fprintf(p.out(), "Closed %s.", p.sprint.ID)
	if len(open) > 0 {
		fmt.Fprintf(p.out(), " %d cards were left open.", len(open))
	}
	fmt.Fprintln(p.out())
	return nil
}

// sortCards orders cards by priority, then ID.
func sortCards(cards []*board.Card) {
	sort.SliceStable(cards, func(i, j int) bool {
		if cards[i].Priority != cards[j].Priority {
			return cards[i].Priority < cards[j].Priority
		}
		return cards[i].ID < cards[j].ID
	})
}

// cardNotes adds warnings worth seeing on the board.
func cardNotes(c *board.Card) string {
	var notes []string
	if c.ReviewFailures > 0 {
		notes = append(notes, fmt.Sprintf("failed review %d×", c.ReviewFailures))
	}
	if len(c.DependsOn) > 0 && c.Status == board.Todo {
		notes = append(notes, "after "+strings.Join(c.DependsOn, ", "))
	}
	if len(notes) == 0 {
		return ""
	}
	return "  [" + strings.Join(notes, "; ") + "]"
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
