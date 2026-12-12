package cli

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"DevShopChatBoard/internal/board"
	"DevShopChatBoard/internal/config"
	"DevShopChatBoard/internal/gitx"
)

func (p *project) allowMove(c *board.Card, to board.Status, force bool) error {
	if force {
		return nil
	}
	switch to {
	case board.QA:
		return errors.New("assigned reviewers must run devshop review to advance to qa")
	case board.PR:
		return errors.New("qa must run devshop qa to advance to pr")
	case board.Done:
		return errors.New("only a merge can move the card to done; run devshop merge")
	case board.Split:
		return errors.New("use devshop card split to create child cards")
	}
	if c.ReviewFailures >= p.cfg.Rules.MaxReviewFailures && c.Status == board.Blocked {
		return fmt.Errorf("%s reached the review failure limit; split it with devshop card split", c.ID)
	}
	if p.role == config.User {
		return nil
	}
	if to == board.Backlog || c.Status == board.Backlog {
		return permissionError{"only the user can move a card into or out of the backlog"}
	}
	if c.Assignee == p.role || (c.Assignee == "" && to == board.InProgress && c.Status == board.Todo) {
		return nil
	}
	return permissionError{fmt.Sprintf("only the card's assignee or the user can move %s", c.ID)}
}

func (p *project) checkDependencies(c *board.Card) error {
	if c.Parent != "" {
		parent, err := p.cards.Get(c.Parent)
		if err != nil {
			return err
		}
		if parent.Status != board.Split {
			return waitingDependency{fmt.Sprintf("%s cannot start until its parent %s is split", c.ID, parent.ID)}
		}
	}
	for _, id := range c.DependsOn {
		dep, err := p.cards.Get(id)
		if err != nil {
			return fmt.Errorf("dependency of %s: %w", c.ID, err)
		}
		done, err := p.dependencyDone(dep)
		if err != nil {
			return err
		}
		if !done {
			return waitingDependency{fmt.Sprintf("%s cannot start until %s is done (currently %s)", c.ID, dep.ID, dep.Status)}
		}
	}
	return nil
}

type waitingDependency struct{ message string }

func (e waitingDependency) Error() string { return e.message }

// A split prerequisite is complete when all of its replacement cards are
// done. The original dependency remains visible on the card.
func (p *project) dependencyDone(dep *board.Card) (bool, error) {
	if dep.Status != board.Split {
		return dep.Status == board.Done, nil
	}
	cards, err := p.cards.List()
	if err != nil {
		return false, err
	}
	children := make(map[string][]*board.Card)
	for _, c := range cards {
		children[c.Parent] = append(children[c.Parent], c)
	}
	return splitDone(dep, children, map[string]bool{}), nil
}

func splitDone(c *board.Card, children map[string][]*board.Card, visiting map[string]bool) bool {
	if c.Status != board.Split {
		return c.Status == board.Done
	}
	if visiting[c.ID] || len(children[c.ID]) == 0 {
		return false
	}
	visiting[c.ID] = true
	defer delete(visiting, c.ID)
	for _, child := range children[c.ID] {
		if !splitDone(child, children, visiting) {
			return false
		}
	}
	return true
}

func (p *project) routeReviewers(c *board.Card) error {
	reviewers := slices.Clone(c.Reviewers)
	switch c.Assignee {
	case "jr-dev":
		if p.cfg.IsRole("sr-dev") {
			reviewers = append(reviewers, "sr-dev")
		}
	case "sr-dev":
		if p.cfg.IsRole("cto") {
			reviewers = append(reviewers, "cto")
		}
	}
	for _, requirement := range []struct{ label, role string }{{"db", "dba"}, {"security", "sec"}} {
		if !slices.Contains(c.Labels, requirement.label) || c.Assignee == requirement.role {
			continue
		}
		if !p.cfg.IsRole(requirement.role) {
			return fmt.Errorf("%s needs the %s reviewer for its %s label", c.ID, requirement.role, requirement.label)
		}
		reviewers = append(reviewers, requirement.role)
	}
	c.Reviewers = nil
	for _, role := range reviewers {
		if role != c.Assignee && !slices.Contains(c.Reviewers, role) {
			c.Reviewers = append(c.Reviewers, role)
		}
	}
	if len(c.Reviewers) == 0 {
		for _, role := range []string{"cto", "sr-dev"} {
			if role != c.Assignee && p.cfg.IsRole(role) {
				c.Reviewers = []string{role}
				break
			}
		}
	}
	if len(c.Reviewers) == 0 {
		return fmt.Errorf("%s needs an independent reviewer; set reviewers on the card", c.ID)
	}
	return p.checkRoles("reviewer", c.Reviewers, false)
}

// reviewEvents returns approvals for the current review cycle.
func reviewEvents(c *board.Card) []board.Event {
	var approvals []board.Event
	for _, event := range c.History {
		if event.To == string(board.Review) {
			approvals = nil
		} else if event.Event == "review_approved" {
			approvals = append(approvals, event)
		}
	}
	return approvals
}

func latestQA(c *board.Card) *board.Event {
	for i := len(c.History) - 1; i >= 0; i-- {
		e := &c.History[i]
		if e.Event == "qa_passed" || e.Event == "qa_failed" {
			return e
		}
		if e.To == string(board.Review) {
			break
		}
	}
	return nil
}

func cmdReview(p *project, args []string) error {
	const synopsis = `review <ID> approve|changes "notes"`
	fs := newFlags(p.env, "review", synopsis)
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := wantArgs(pos, 3, synopsis); err != nil {
		return err
	}
	decision, note := pos[1], strings.TrimSpace(pos[2])
	if (decision != "approve" && decision != "changes") || note == "" {
		return usagef("usage: devshop %s", synopsis)
	}
	if err := p.needSprint(); err != nil {
		return err
	}
	c, err := p.cards.Get(pos[0])
	if err != nil {
		return err
	}
	if !slices.Contains(c.Reviewers, p.role) || c.Assignee == p.role || p.role == config.User {
		return permissionError{fmt.Sprintf("only an assigned reviewer can review %s", c.ID)}
	}
	if err := p.syncWorkflow(c); err != nil {
		return err
	}
	if c.Status != board.Review {
		return fmt.Errorf("%s is in %s; reviews require review status", c.ID, c.Status)
	}
	tip, err := gitx.BranchTip(p.repo(), c.Branch)
	if err != nil {
		return err
	}
	if c.ReviewCommit != tip {
		return fmt.Errorf("%s changed since it entered review; move it to in_progress and request review again", c.ID)
	}
	if decision == "changes" {
		c.Log(board.Event{By: p.role, Event: "review_changes", Note: note, Commit: tip})
		err = p.reject(c, note)
	} else {
		err = p.approve(c, note, tip)
	}
	if err != nil {
		return err
	}
	return p.syncWorkflow(c)
}

func (p *project) approve(c *board.Card, note, tip string) error {
	approved := map[string]bool{}
	for _, e := range reviewEvents(c) {
		approved[e.By] = true
	}
	if approved[p.role] {
		return fmt.Errorf("%s already approved %s in this review cycle", p.role, c.ID)
	}
	c.Log(board.Event{By: p.role, Event: "review_approved", Note: note, Commit: tip})
	approved[p.role] = true
	for _, reviewer := range c.Reviewers {
		if !approved[reviewer] {
			if err := p.cards.Save(c); err != nil {
				return err
			}
			fmt.Fprintf(p.out(), "%s approved %s. Waiting for other reviewers.\n", p.role, c.ID)
			return nil
		}
	}
	return p.saveMove(c, board.QA, false, "All assigned reviewers approved")
}

func cmdQA(p *project, args []string) error {
	const synopsis = `qa <ID> pass|fail "notes" [--test FILE]`
	fs := newFlags(p.env, "qa", synopsis)
	var tests multiFlag
	fs.Var(&tests, "test", "a test file or command used in QA; repeat for each one")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := wantArgs(pos, 3, synopsis); err != nil {
		return err
	}
	decision, note := pos[1], strings.TrimSpace(pos[2])
	if (decision != "pass" && decision != "fail") || note == "" {
		return usagef("usage: devshop %s", synopsis)
	}
	if p.role != "qa" {
		return permissionError{"only the qa role can record a QA result"}
	}
	if err := p.needSprint(); err != nil {
		return err
	}
	c, err := p.cards.Get(pos[0])
	if err != nil {
		return err
	}
	if err := p.syncWorkflow(c); err != nil {
		return err
	}
	if c.Status != board.QA {
		return fmt.Errorf("%s is in %s; QA results require qa status", c.ID, c.Status)
	}
	tip, err := gitx.BranchTip(p.repo(), c.Branch)
	if err != nil {
		return err
	}
	for _, test := range tests {
		if !slices.Contains(c.Tests, test) {
			c.Tests = append(c.Tests, test)
		}
	}
	if decision == "fail" {
		c.Log(board.Event{By: p.role, Event: "qa_failed", Note: note, Commit: tip, Tests: slices.Clone(c.Tests)})
		err = p.reject(c, note)
	} else {
		c.Log(board.Event{By: p.role, Event: "qa_passed", Note: note, Commit: tip, Tests: slices.Clone(c.Tests)})
		err = p.preparePR(c, false, "QA passed")
	}
	if err != nil {
		return err
	}
	return p.syncWorkflow(c)
}

func (p *project) reject(c *board.Card, note string) error {
	c.ReviewFailures++
	if c.ReviewFailures >= p.cfg.Rules.MaxReviewFailures {
		c.Log(board.Event{By: p.role, Event: "split_requested", Note: "Review failure limit reached. Split this card into smaller cards."})
		return p.saveMove(c, board.Blocked, false, note)
	}
	return p.returnToWork(c, false, note)
}

func (p *project) returnToWork(c *board.Card, force bool, note string) error {
	c.ReviewCommit, c.PRCommit = "", ""
	return p.saveMove(c, board.InProgress, force, note)
}

func cardSplit(p *project, args []string) error {
	const synopsis = `card split <ID> "<child>" "<child>" [...]`
	fs := newFlags(p.env, "card split", synopsis)
	var titles multiFlag
	fs.Var(&titles, "child", "title of a child card; repeat for each child")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) == 0 || len(titles)+len(pos) < 3 {
		return usagef("usage: devshop %s", synopsis)
	}
	if p.role != config.User && p.role != "cto" && p.role != "sr-dev" {
		return permissionError{"only cto, sr-dev or the user can split a card"}
	}
	parent, err := p.cards.Get(pos[0])
	if err != nil {
		return err
	}
	if parent.Status == board.Done || parent.Status == board.Split {
		return fmt.Errorf("%s is already %s", parent.ID, parent.Status)
	}
	titles = append(titles, pos[1:]...)
	seen := map[string]bool{}
	for i, title := range titles {
		title = strings.TrimSpace(title)
		if title == "" || seen[title] {
			return errors.New("each child must have a different non-empty title")
		}
		titles[i] = title
		seen[title] = true
	}
	if err := p.allocateCardIDs(); err != nil {
		return err
	}
	cards, err := p.cards.List()
	if err != nil {
		return err
	}
	children := map[string]string{}
	for _, c := range cards {
		if c.Parent == parent.ID {
			children[c.Title] = c.ID
		}
	}
	var ids []string
	for _, title := range titles {
		id := children[title]
		if id == "" {
			child := &board.Card{
				Title: title, Parent: parent.ID, Status: board.Todo, Type: parent.Type,
				Priority: parent.Priority, Assignee: parent.Assignee,
				Labels: parent.Labels, DependsOn: parent.DependsOn,
			}
			child.Log(board.Event{By: p.role, Event: "created", Note: "Split from " + parent.ID})
			if err := p.cards.Create(child); err != nil {
				return err
			}
			id = child.ID
		}
		ids = append(ids, id)
	}
	if err := parent.Move(board.Split, p.role, true, "Child cards: "+strings.Join(ids, ", ")); err != nil {
		return err
	}
	parent.History[len(parent.History)-1].Event = "split"
	if err := p.cards.Save(parent); err != nil {
		return err
	}
	fmt.Fprintf(p.out(), "%s split into %s\n", parent.ID, strings.Join(ids, ", "))
	return nil
}
