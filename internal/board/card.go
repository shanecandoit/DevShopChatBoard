// Package board holds the kanban cards: one YAML file per card.
package board

import (
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"DevShopChatBoard/internal/clock"
)

// Types a card can have.
var Types = []string{"feature", "bug", "chore", "docs", "test"}

// Priority runs from 1 (highest) to 5.
const (
	MinPriority     = 1
	MaxPriority     = 5
	DefaultPriority = 3
)

// Card is one ticket on the board. Its YAML file is the source of truth.
type Card struct {
	ID             string   `yaml:"id" json:"id"`
	Title          string   `yaml:"title" json:"title"`
	Type           string   `yaml:"type" json:"type"`
	Status         Status   `yaml:"status" json:"status"`
	Priority       int      `yaml:"priority" json:"priority"`
	Assignee       string   `yaml:"assignee,omitempty" json:"assignee,omitempty"`
	Reviewers      []string `yaml:"reviewers,omitempty,flow" json:"reviewers,omitempty"`
	Labels         []string `yaml:"labels,omitempty,flow" json:"labels,omitempty"`
	Branch         string   `yaml:"branch,omitempty" json:"branch,omitempty"`
	Worktree       string   `yaml:"worktree,omitempty" json:"worktree,omitempty"`
	StartCommit    string   `yaml:"start_commit,omitempty" json:"start_commit,omitempty"`
	ReviewCommit   string   `yaml:"review_commit,omitempty" json:"review_commit,omitempty"`
	PRCommit       string   `yaml:"pr_commit,omitempty" json:"pr_commit,omitempty"`
	DependsOn      []string `yaml:"depends_on,omitempty,flow" json:"depends_on,omitempty"`
	Parent         string   `yaml:"parent,omitempty" json:"parent,omitempty"`
	PlanKey        string   `yaml:"plan_key,omitempty" json:"-"`
	ReviewFailures int      `yaml:"review_failures" json:"review_failures"`
	Description    string   `yaml:"description,omitempty" json:"description,omitempty"`
	Acceptance     []string `yaml:"acceptance,omitempty" json:"acceptance,omitempty"`
	Tests          []string `yaml:"tests,omitempty" json:"tests,omitempty"`
	History        []Event  `yaml:"history,omitempty" json:"history,omitempty"`
}

// Event is one line of a card's history.
type Event struct {
	At     time.Time `yaml:"at" json:"at"`
	By     string    `yaml:"by" json:"by"`
	Event  string    `yaml:"event" json:"event"`
	From   string    `yaml:"from,omitempty" json:"from,omitempty"`
	To     string    `yaml:"to,omitempty" json:"to,omitempty"`
	Note   string    `yaml:"note,omitempty" json:"note,omitempty"`
	Commit string    `yaml:"commit,omitempty" json:"commit,omitempty"`
	Tests  []string  `yaml:"tests,omitempty" json:"tests,omitempty"`
}

// Validate checks the fields a person might get wrong when editing by hand.
func (c *Card) Validate() error {
	var problems []string
	if strings.TrimSpace(c.Title) == "" {
		problems = append(problems, "title is empty")
	}
	if !slices.Contains(Types, c.Type) {
		problems = append(problems, fmt.Sprintf("type %q is not one of: %s", c.Type, strings.Join(Types, ", ")))
	}
	if !slices.Contains(Columns, c.Status) {
		problems = append(problems, fmt.Sprintf("status %q is not one of: %s", c.Status, joinStatuses(Columns)))
	}
	if c.Priority < MinPriority || c.Priority > MaxPriority {
		problems = append(problems, fmt.Sprintf("priority %d is not between %d and %d", c.Priority, MinPriority, MaxPriority))
	}
	if c.ReviewFailures < 0 {
		problems = append(problems, "review_failures can't be negative")
	}
	if len(problems) > 0 {
		name := c.ID
		if name == "" {
			name = "card"
		}
		return fmt.Errorf("%s: %s", name, strings.Join(problems, "; "))
	}
	return nil
}

// Log appends an event to the card's history, stamping the time if unset.
func (c *Card) Log(e Event) {
	if e.At.IsZero() {
		e.At = clock.Now()
	}
	c.History = append(c.History, e)
}

// Move changes the card's status if the workflow allows it. With force set,
// any move is allowed and is logged as "forced".
func (c *Card) Move(to Status, by string, force bool, note string) error {
	from := c.Status
	if from == to {
		return fmt.Errorf("%s is already in %s", c.ID, to)
	}
	allowed := CanMove(from, to)
	if !allowed && !force {
		options := from.Next()
		if len(options) == 0 {
			return fmt.Errorf("%s is %s and can't move", c.ID, from)
		}
		return fmt.Errorf("%s can't move from %s to %s; from %s it can go to: %s",
			c.ID, from, to, from, joinStatuses(options))
	}
	c.Status = to
	event := "moved"
	if !allowed {
		event = "forced"
	}
	c.Log(Event{By: by, Event: event, From: string(from), To: string(to), Note: note})
	return nil
}

// SetPriority changes the card's priority and logs it.
func (c *Card) SetPriority(p int, by string) error {
	if p < MinPriority || p > MaxPriority {
		return fmt.Errorf("priority must be between %d (highest) and %d", MinPriority, MaxPriority)
	}
	if p == c.Priority {
		return fmt.Errorf("%s already has priority %d", c.ID, p)
	}
	old := c.Priority
	c.Priority = p
	c.Log(Event{By: by, Event: "priority", From: strconv.Itoa(old), To: strconv.Itoa(p)})
	return nil
}

// FormatID builds a card ID such as DS-012.
func FormatID(prefix string, n int) string { return fmt.Sprintf("%s-%03d", prefix, n) }

// ParseID returns the number in a card ID such as DS-012.
func ParseID(prefix, id string) (int, bool) {
	num, ok := strings.CutPrefix(id, prefix+"-")
	if !ok {
		return 0, false
	}
	n, err := strconv.Atoi(num)
	if err != nil || n <= 0 {
		return 0, false
	}
	return n, true
}

// NormalizeID accepts "ds-12", "DS-012" or just "12" and returns "DS-012".
// Input it can't read is returned upper-cased, so the lookup fails clearly.
func NormalizeID(prefix, s string) string {
	s = strings.ToUpper(strings.TrimSpace(s))
	if n, ok := ParseID(prefix, s); ok {
		return FormatID(prefix, n)
	}
	if n, err := strconv.Atoi(s); err == nil && n > 0 {
		return FormatID(prefix, n)
	}
	return s
}

// ErrNotFound means there is no card with the given ID.
var ErrNotFound = errors.New("no such card")
