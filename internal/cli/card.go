package cli

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"

	"DevShopChatBoard/internal/board"
	"DevShopChatBoard/internal/config"
	"DevShopChatBoard/internal/fileio"
	"DevShopChatBoard/internal/gitx"
)

func cmdCard(p *project, args []string) error {
	if len(args) == 0 {
		return usagef("card needs a subcommand: add, show, list, move, diff or split")
	}
	sub, rest := args[0], args[1:]
	run := map[string]func(*project, []string) error{
		"add":   cardAdd,
		"show":  cardShow,
		"list":  cardList,
		"move":  cardMove,
		"diff":  cardDiff,
		"split": cardSplit,
	}[sub]
	if run == nil {
		return usagef("unknown card subcommand %q (want add, show, list, move, diff or split)", sub)
	}
	if err := p.needSprint(); err != nil {
		return err
	}
	return run(p, rest)
}

const cardAddSynopsis = `card add "<title>" [--role R] [--priority N] [--type T] [--accept "..."] [flags]`

type cardInput struct {
	Title       string   `json:"title"`
	Type        string   `json:"type"`
	Priority    int      `json:"priority"`
	Assignee    string   `json:"assignee"`
	Reviewers   []string `json:"reviewers"`
	Labels      []string `json:"labels"`
	Description string   `json:"description"`
	Acceptance  []string `json:"acceptance"`
	DependsOn   []string `json:"depends_on"`
	Parent      string   `json:"parent"`
	Backlog     bool     `json:"backlog"`
}

func cardAdd(p *project, args []string) error {
	fs := newFlags(p.env, "card add", cardAddSynopsis)
	title := fs.String("title", "", "card title (or give it as the only argument)")
	typ := fs.String("type", "feature", "feature, bug, chore, docs or test")
	prio := fs.Int("priority", board.DefaultPriority, "1 (highest) to 5")
	role := fs.String("role", "", "the role that should do the work")
	desc := fs.String("desc", "", "a longer description")
	parent := fs.String("parent", "", "the card this one was split from")
	backlog := fs.Bool("backlog", false, "put the card in the backlog instead of todo")
	var reviewers, labels, depends csvFlag
	var accept multiFlag
	fs.Var(&reviewers, "reviewer", "reviewer role; repeat or comma-separate")
	fs.Var(&labels, "label", "label such as db, security or ui; repeat or comma-separate")
	fs.Var(&depends, "depends", "ID of a card that must be done first; repeat or comma-separate")
	fs.Var(&accept, "accept", "an acceptance criterion; repeat for each one")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	switch {
	case len(pos) == 1 && *title == "":
		*title = pos[0]
	case len(pos) > 0:
		return usagef("card add takes one title; put it in quotes")
	}
	if strings.TrimSpace(*title) == "" {
		return usagef("usage: devshop %s", cardAddSynopsis)
	}

	c, err := p.createCard(cardInput{Title: *title, Type: *typ, Priority: *prio, Assignee: *role,
		Reviewers: reviewers, Labels: labels, Description: *desc, Acceptance: accept,
		DependsOn: depends, Parent: *parent, Backlog: *backlog})
	if err != nil {
		return err
	}
	fmt.Fprintf(p.out(), "Created %s: %s\n", c.ID, c.Title)
	return nil
}

func (p *project) createCard(in cardInput) (*board.Card, error) {
	c := &board.Card{
		Title:       strings.TrimSpace(in.Title),
		Type:        strings.ToLower(strings.TrimSpace(in.Type)),
		Status:      board.Todo,
		Priority:    in.Priority,
		Assignee:    strings.TrimSpace(in.Assignee),
		Reviewers:   in.Reviewers,
		Description: strings.TrimSpace(in.Description),
		Acceptance:  in.Acceptance,
	}
	if in.Backlog {
		c.Status = board.Backlog
	}
	if err := c.Validate(); err != nil {
		return nil, err
	}
	if c.Assignee != "" {
		if err := p.checkRoles("assignee", []string{c.Assignee}, false); err != nil {
			return nil, err
		}
	}
	if err := p.checkRoles("reviewer", in.Reviewers, false); err != nil {
		return nil, err
	}
	for _, label := range in.Labels {
		if label := strings.ToLower(strings.TrimSpace(label)); label != "" {
			c.Labels = append(c.Labels, label)
		}
	}
	for _, d := range in.DependsOn {
		id, err := p.existingCard(d)
		if err != nil {
			return nil, fmt.Errorf("--depends: %w", err)
		}
		c.DependsOn = append(c.DependsOn, id)
	}
	if in.Parent != "" {
		id, err := p.existingCard(in.Parent)
		if err != nil {
			return nil, fmt.Errorf("--parent: %w", err)
		}
		c.Parent = id
	}
	c.Log(board.Event{By: p.role, Event: "created"})
	if err := p.allocateCardIDs(); err != nil {
		return nil, err
	}
	if err := p.cards.Create(c); err != nil {
		return nil, err
	}
	return c, nil
}

// existingCard normalizes a card ID and checks that the card exists.
func (p *project) existingCard(id string) (string, error) {
	norm := board.NormalizeID(p.cfg.Rules.CardPrefix, id)
	if !p.cards.Exists(norm) {
		return "", fmt.Errorf("%w: %s", board.ErrNotFound, norm)
	}
	return norm, nil
}

func cardArg(p *project, command string, args []string) (*board.Card, error) {
	synopsis := command + " <ID>"
	fs := newFlags(p.env, command, synopsis)
	pos, err := parse(fs, args)
	if err != nil {
		return nil, err
	}
	if err := wantArgs(pos, 1, synopsis); err != nil {
		return nil, err
	}
	return p.cards.Get(pos[0])
}

func cardShow(p *project, args []string) error {
	c, err := cardArg(p, "card show", args)
	if err != nil {
		return err
	}
	data, err := fileio.MarshalYAML(c)
	if err != nil {
		return err
	}
	_, err = p.out().Write(data)
	return err
}

func cardList(p *project, args []string) error {
	const synopsis = "card list [--status S] [--role R] [--label L]"
	fs := newFlags(p.env, "card list", synopsis)
	status := fs.String("status", "", "only cards with this status")
	role := fs.String("role", "", "only cards assigned to this role")
	label := fs.String("label", "", "only cards with this label")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := wantArgs(pos, 0, synopsis); err != nil {
		return err
	}
	var want board.Status
	if *status != "" {
		if want, err = board.ParseStatus(*status); err != nil {
			return err
		}
	}
	cards, err := p.cards.List()
	if err != nil {
		return err
	}
	var shown []*board.Card
	for _, c := range cards {
		if (want == "" || c.Status == want) &&
			(*role == "" || c.Assignee == *role) &&
			(*label == "" || slices.Contains(c.Labels, strings.ToLower(*label))) {
			shown = append(shown, c)
		}
	}
	if len(shown) == 0 {
		fmt.Fprintln(p.out(), "No cards.")
		return nil
	}
	tw := tabwriter.NewWriter(p.out(), 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, "ID\tSTATUS\tP\tROLE\tTITLE")
	for _, c := range shown {
		fmt.Fprintf(tw, "%s\t%s\t%d\t%s\t%s%s\n", c.ID, c.Status, c.Priority, orDash(c.Assignee), c.Title, cardNotes(c))
	}
	return tw.Flush()
}

const cardMoveSynopsis = `card move <ID> <status> [--note "..."] [--force]`

func cardMove(p *project, args []string) error {
	fs := newFlags(p.env, "card move", cardMoveSynopsis)
	force := fs.Bool("force", false, "allow a move the workflow doesn't (user only)")
	note := fs.String("note", "", "why the card is moving")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := wantArgs(pos, 2, cardMoveSynopsis); err != nil {
		return err
	}
	to, err := board.ParseStatus(pos[1])
	if err != nil {
		return err
	}
	if *force && p.role != config.User {
		return permissionError{"only the user can use --force"}
	}
	c, err := p.cards.Get(pos[0])
	if err != nil {
		return err
	}
	if c.Status != to && !board.CanMove(c.Status, to) && !*force {
		return c.Move(to, p.role, false, "")
	}
	if err := p.allowMove(c, to, *force); err != nil {
		return err
	}
	n := strings.TrimSpace(*note)
	switch to {
	case board.InProgress:
		if err := p.checkDependencies(c); err != nil {
			return err
		}
		if err := p.startWorktree(c); err != nil {
			return err
		}
		if c.Status == to {
			fmt.Fprintf(p.out(), "%s worktree: %s\n", c.ID, c.Worktree)
			return nil
		}
		if c.Assignee == "" && p.role != config.User {
			c.Assignee = p.role
		}
		c.ReviewCommit, c.PRCommit = "", ""
	case board.Review:
		if c.Status == to {
			return c.Move(to, p.role, *force, n)
		}
		if err := p.routeReviewers(c); err != nil {
			return err
		}
		if err := p.startWorktree(c); err != nil {
			return err
		}
		c.ReviewCommit, err = gitx.BranchTip(p.repo(), c.Branch)
		if err != nil {
			return err
		}
	case board.PR:
		if c.Status != to {
			return p.preparePR(c, *force, n)
		}
	}
	return p.saveMove(c, to, *force, n)
}

func (p *project) saveMove(c *board.Card, to board.Status, force bool, note string) error {
	from := c.Status
	if err := c.Move(to, p.role, force, note); err != nil {
		return err
	}
	if err := p.cards.Save(c); err != nil {
		return err
	}
	fmt.Fprintf(p.out(), "%s: %s → %s\n", c.ID, from, to)
	return nil
}

const prioritySynopsis = "priority <ID> <1-5>"

func cmdPriority(p *project, args []string) error {
	fs := newFlags(p.env, "priority", prioritySynopsis)
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := wantArgs(pos, 2, prioritySynopsis); err != nil {
		return err
	}
	n, err := strconv.Atoi(pos[1])
	if err != nil {
		return usagef("priority must be a number from %d (highest) to %d", board.MinPriority, board.MaxPriority)
	}
	if err := p.needSprint(); err != nil {
		return err
	}
	c, err := p.cards.Get(pos[0])
	if err != nil {
		return err
	}
	old := c.Priority
	if err := c.SetPriority(n, p.role); err != nil {
		return err
	}
	if err := p.cards.Save(c); err != nil {
		return err
	}
	fmt.Fprintf(p.out(), "%s priority: %d → %d\n", c.ID, old, n)
	return nil
}
