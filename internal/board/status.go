package board

import (
	"fmt"
	"slices"
	"strings"
)

// Status is where a card sits on the board.
type Status string

const (
	Backlog    Status = "backlog"
	Todo       Status = "todo"
	InProgress Status = "in_progress"
	Review     Status = "review"
	QA         Status = "qa"
	PR         Status = "pr"
	Done       Status = "done"
	Blocked    Status = "blocked"
	Split      Status = "split" // replaced by smaller child cards
)

// Columns lists every status in board order.
var Columns = []Status{Backlog, Todo, InProgress, Review, QA, PR, Done, Blocked, Split}

// next holds the moves the workflow allows from each status.
//
//	backlog → todo → in_progress → review → qa → pr → done
//	                      ↑           │      │    │
//	                      └── changes ┴──────┴────┘
var next = map[Status][]Status{
	Backlog:    {Todo},
	Todo:       {InProgress, Backlog, Blocked},
	InProgress: {Review, Todo, Blocked},
	Review:     {QA, InProgress, Blocked},
	QA:         {PR, InProgress, Blocked},
	PR:         {Done, InProgress},
	Blocked:    {Todo, InProgress},
	Done:       nil,
	Split:      nil,
}

// ParseStatus turns input such as "in-progress" or "QA" into a Status.
func ParseStatus(s string) (Status, error) {
	norm := Status(strings.ReplaceAll(strings.ToLower(strings.TrimSpace(s)), "-", "_"))
	if slices.Contains(Columns, norm) {
		return norm, nil
	}
	return "", fmt.Errorf("unknown status %q (want one of: %s)", s, joinStatuses(Columns))
}

// Next returns the statuses a card in s may move to.
func (s Status) Next() []Status { return next[s] }

// CanMove reports whether the workflow allows a move from one status to another.
func CanMove(from, to Status) bool { return slices.Contains(next[from], to) }

// Open reports whether a card in s is still sprint work that isn't finished.
// Backlog cards are out of the sprint's scope, so they don't count.
func (s Status) Open() bool {
	switch s {
	case Todo, InProgress, Review, QA, PR, Blocked:
		return true
	}
	return false
}

// Label is the column heading for s, e.g. "IN PROGRESS".
func (s Status) Label() string {
	return strings.ToUpper(strings.ReplaceAll(string(s), "_", " "))
}

func joinStatuses(ss []Status) string {
	parts := make([]string, len(ss))
	for i, s := range ss {
		parts[i] = string(s)
	}
	return strings.Join(parts, ", ")
}
