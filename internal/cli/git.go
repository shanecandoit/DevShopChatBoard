package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"DevShopChatBoard/internal/board"
	"DevShopChatBoard/internal/config"
	"DevShopChatBoard/internal/fileio"
	"DevShopChatBoard/internal/gitx"
)

var nonSlug = regexp.MustCompile(`[^a-z0-9]+`)

func (p *project) repo() string { return filepath.Join(p.root, p.sprint.RepoDir) }

func (p *project) worktree(c *board.Card) string {
	return filepath.Join(p.root, "workspace", "cards", c.ID)
}

func (p *project) startWorktree(c *board.Card) error {
	repo, path := p.repo(), p.worktree(c)
	if c.Branch == "" {
		slug := strings.Trim(nonSlug.ReplaceAllString(strings.ToLower(c.Title), "-"), "-")
		if slug == "" {
			slug = "work"
		}
		branch := "card/" + c.ID + "-" + strings.TrimRight(slug[:min(80, len(slug))], "-")
		if gitx.HasBranch(repo, branch) {
			return fmt.Errorf("branch %s already exists", branch)
		}
		c.Branch = branch
	}
	if c.Worktree != p.rel(path) || c.StartCommit == "" {
		start, err := gitx.BranchTip(repo, p.sprint.BaseBranch)
		if err != nil {
			return err
		}
		c.Worktree = p.rel(path)
		c.StartCommit = start
		c.Log(board.Event{By: p.role, Event: "worktree_assigned", Note: c.Worktree})
		// Reserve the branch before touching Git. A retry uses the same
		// branch and base commit even if the title or base changes.
		if err := p.cards.Save(c); err != nil {
			return err
		}
	}
	return gitx.EnsureWorktree(repo, c.StartCommit, c.Branch, path)
}

func cardDiff(p *project, args []string) error {
	c, err := cardArg(p, "card diff", args)
	if err != nil {
		return err
	}
	diff, err := p.diff(c)
	if err != nil {
		return err
	}
	_, err = p.out().Write(diff)
	return err
}

func (p *project) diff(c *board.Card) ([]byte, error) {
	if c.Branch == "" {
		return nil, fmt.Errorf("%s has no work branch; start the card first", c.ID)
	}
	tip, err := gitx.BranchTip(p.repo(), c.Branch)
	if err != nil {
		return nil, err
	}
	return gitx.Diff(p.repo(), p.sprint.BaseBranch, tip)
}

func (p *project) preparePR(c *board.Card, force bool, note string) error {
	if c.Branch == "" {
		return fmt.Errorf("%s has no work branch; start the card first", c.ID)
	}
	commit, err := gitx.BranchTip(p.repo(), c.Branch)
	if err != nil {
		return err
	}
	if !force {
		result := latestQA(c)
		if result == nil || result.Event != "qa_passed" || result.Commit != commit {
			return fmt.Errorf("%s changed during QA; check the current commit and record a result again", c.ID)
		}
	}
	conflict, err := gitx.MergeConflict(p.repo(), p.sprint.BaseBranch, commit)
	if err != nil {
		return err
	}
	if conflict {
		note := fmt.Sprintf("Merge conflicts with %s. Bring the branch up to date before requesting review again.", p.sprint.BaseBranch)
		if err := p.returnToWork(c, force, note); err != nil {
			return err
		}
		fmt.Fprintf(p.out(), "%s returned to in_progress. %s\n", c.ID, note)
		return nil
	}
	diff, err := gitx.Diff(p.repo(), p.sprint.BaseBranch, commit)
	if err != nil {
		return err
	}
	if !force && len(diff) == 0 {
		return fmt.Errorf("%s has no committed changes against %s", c.ID, p.sprint.BaseBranch)
	}
	if err := p.writePR(c, commit, diff); err != nil {
		return err
	}
	c.PRCommit = commit
	return p.saveMove(c, board.PR, force, note)
}

func (p *project) writePR(c *board.Card, commit string, diff []byte) error {
	var doc strings.Builder
	fmt.Fprintf(&doc, "# %s %s\n\n## Summary\n\n%s\n", c.ID, c.Title, c.Title)
	if c.Description != "" {
		fmt.Fprintf(&doc, "\n%s\n", c.Description)
	}
	fmt.Fprintf(&doc, "\nBranch: `%s`\n\nBase: `%s`\n\nCommit: `%s`\n",
		c.Branch, p.sprint.BaseBranch, commit)
	fmt.Fprint(&doc, "\n## Review\n\n")
	reviews := reviewEvents(c)
	if len(reviews) == 0 {
		fmt.Fprintln(&doc, "No review recorded.")
	}
	for _, e := range reviews {
		fmt.Fprintf(&doc, "- %s approved: %s\n", e.By, e.Note)
	}
	fmt.Fprint(&doc, "\n## QA\n\n")
	if e := latestQA(c); e != nil {
		fmt.Fprintf(&doc, "%s %s: %s\n", e.By, strings.TrimPrefix(e.Event, "qa_"), e.Note)
	} else {
		fmt.Fprintln(&doc, "No QA result recorded.")
	}
	fmt.Fprint(&doc, "\n## How to test\n\n")
	if c.Worktree != "" {
		fmt.Fprintf(&doc, "Run the checks from `%s` relative to the DevShop project root.\n\n", c.Worktree)
	}
	for _, test := range c.Tests {
		fmt.Fprintf(&doc, "- %s\n", test)
	}
	for _, criterion := range c.Acceptance {
		fmt.Fprintf(&doc, "- Verify: %s\n", criterion)
	}
	if len(c.Tests)+len(c.Acceptance) == 0 {
		fmt.Fprintln(&doc, "See the QA notes above for checks.")
	}
	fmt.Fprintf(&doc, "\n## Merge\n\nFrom the DevShop project root:\n\n```sh\ndevshop merge %s\n```\n", c.ID)
	dir := filepath.Join(p.sprint.Dir, "prs")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := fileio.WriteAtomic(filepath.Join(dir, c.ID+".patch"), diff); err != nil {
		return err
	}
	return fileio.WriteAtomic(filepath.Join(dir, c.ID+".md"), []byte(doc.String()))
}

func cmdMerge(p *project, args []string) error {
	if err := p.needSprint(); err != nil {
		return err
	}
	c, err := cardArg(p, "merge", args)
	if err != nil {
		return err
	}
	if p.role != config.User {
		return errors.New("only the user can merge a card")
	}
	if c.Status == board.Done && c.Branch != "" {
		return p.reconcileMerge(c)
	}
	if c.Status != board.PR || c.Branch == "" {
		return fmt.Errorf("%s must be in pr with a work branch before merging", c.ID)
	}
	repo, base := p.repo(), p.sprint.BaseBranch
	tip, err := gitx.BranchTip(repo, c.Branch)
	if err != nil {
		return err
	}
	merged, err := gitx.IsAncestor(repo, tip, base)
	if err != nil {
		return err
	}
	if !merged {
		if c.PRCommit != tip {
			return fmt.Errorf("%s changed since its PR was written; move it to in_progress and review it again", c.ID)
		}
		conflict, err := gitx.MergeConflict(repo, base, tip)
		if err != nil {
			return err
		}
		if conflict {
			note := fmt.Sprintf("Merge conflicts with %s. Bring the branch up to date before requesting review again.", base)
			if err := p.returnToWork(c, false, note); err != nil {
				return err
			}
			return fmt.Errorf("%s returned to in_progress. %s", c.ID, note)
		}
		if err := gitx.Merge(repo, base, tip, c.Branch, p.role); err != nil {
			return err
		}
	}
	return p.finishMerge(c, p.role, "Merged into "+base)
}

// reconcileMerge also runs after an interrupted devshop merge. A new branch
// pointing at its original base commit alone does not count as a merge.
func (p *project) reconcileMerge(c *board.Card) error {
	if c.Branch == "" || c.Worktree == "" || c.Status == board.Split {
		return nil
	}
	tip := c.PRCommit
	if gitx.HasBranch(p.repo(), c.Branch) {
		var err error
		tip, err = gitx.BranchTip(p.repo(), c.Branch)
		if err != nil {
			return err
		}
	}
	if tip == "" || (tip == c.StartCommit && c.PRCommit == "") {
		return nil
	}
	merged, err := gitx.IsAncestor(p.repo(), tip, p.sprint.BaseBranch)
	if err != nil || !merged {
		return err
	}
	return p.finishMerge(c, config.User, "Detected merge into "+p.sprint.BaseBranch)
}

func (p *project) finishMerge(c *board.Card, role, note string) error {
	if c.Status != board.Done {
		if err := c.Move(board.Done, role, true, note); err != nil {
			return err
		}
		c.History[len(c.History)-1].Event = "merged"
		if err := p.cards.Save(c); err != nil {
			return err
		}
		fmt.Fprintf(p.out(), "%s is done. %s.\n", c.ID, note)
	}
	if c.Worktree == "" {
		return nil
	}
	path := p.worktree(c)
	if err := gitx.RemoveWorktree(p.repo(), c.Branch, path); err != nil {
		// The branch is already merged. Keep the worktree and retry cleanup
		// on a later status once the user has handled their local changes.
		fmt.Fprintf(p.env.Stderr, "%s: worktree cleanup pending: %v\n", c.ID, err)
		return nil
	}
	c.Worktree = ""
	c.Log(board.Event{By: role, Event: "worktree_removed"})
	return p.cards.Save(c)
}
