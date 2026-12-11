package gitx

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// EnsureBase seeds a truly empty clone or creates a local tracking branch
// when the requested base exists only at origin.
func EnsureBase(dir, base string) error {
	if err := validateBranch(dir, base); err != nil {
		return err
	}
	if HasBranch(dir, base) {
		return nil
	}
	if _, err := Run(dir, "show-ref", "--verify", "--quiet", "refs/remotes/origin/"+base); err == nil {
		_, err = Run(dir, "switch", "--track", "-c", base, "origin/"+base)
		return err
	} else if !exited(err, 1) {
		return err
	}
	refs, err := Run(dir, "for-each-ref", "--count=1", "--format=%(refname)")
	if err != nil {
		return err
	}
	if refs != "" {
		return fmt.Errorf("no %q branch in the clone or at origin; set rules.base_branch in devshop.yaml", base)
	}
	if _, err := Run(dir, "rev-parse", "--verify", "--quiet", "HEAD"); !exited(err, 1) {
		if err != nil {
			return err
		}
		return fmt.Errorf("cannot initialize %q from a detached HEAD", base)
	}
	if err := requireClean(dir); err != nil {
		return err
	}
	if _, err := Run(dir, "symbolic-ref", "HEAD", branchRef(base)); err != nil {
		return err
	}
	_, err = run(dir, Identity("devshop"), "-c", "commit.gpgSign=false", "commit",
		"--allow-empty", "-m", "Initialize repository")
	return err
}

func branchRef(branch string) string { return "refs/heads/" + branch }

func validateBranch(dir, branch string) error {
	// Checking a full ref avoids option parsing and checkout shorthand.
	_, err := Run(dir, "check-ref-format", branchRef(branch))
	return err
}

// BranchTip returns the commit at a local branch.
func BranchTip(dir, branch string) (string, error) {
	return Run(dir, "rev-parse", "--verify", "--end-of-options", branchRef(branch)+"^{commit}")
}

// CheckWorktree verifies that path is registered to this repo and branch.
func CheckWorktree(dir, branch, path string) error {
	current, err := worktreeRef(dir, path)
	if err != nil {
		return err
	}
	if current != branchRef(branch) || !IsRepo(path) {
		return fmt.Errorf("%s is not a worktree on %s", path, branch)
	}
	return nil
}

// EnsureWorktree creates a card worktree, or reuses one from an interrupted
// start. An existing branch can be reattached if its worktree was removed.
func EnsureWorktree(dir, start, branch, path string) error {
	if err := validateBranch(dir, branch); err != nil {
		return err
	}
	current, err := worktreeRef(dir, path)
	if err != nil {
		return err
	}
	if current != "" {
		return CheckWorktree(dir, branch, path)
	}
	if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
		if err != nil {
			return err
		}
		return fmt.Errorf("%s already exists outside the repository's registered worktrees", path)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if HasBranch(dir, branch) {
		_, err = Run(dir, "worktree", "add", "--", path, branch)
	} else {
		_, err = Run(dir, "worktree", "add", "-b", branch, "--", path, start)
	}
	return err
}

// worktreeRef returns the registered ref at path. Detached worktrees are
// reported as HEAD so they cannot be mistaken for a free path.
func worktreeRef(dir, path string) (string, error) {
	out, err := Run(dir, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return "", err
	}
	path = filepath.Clean(path)
	for _, entry := range strings.Split(out, "\x00\x00") {
		first, rest, _ := strings.Cut(entry, "\x00")
		name, ok := strings.CutPrefix(first, "worktree ")
		if !ok {
			continue
		}
		name = filepath.Clean(name)
		if name != path && !(runtime.GOOS == "windows" && strings.EqualFold(name, path)) {
			continue
		}
		for _, field := range strings.Split(rest, "\x00") {
			if ref, ok := strings.CutPrefix(field, "branch "); ok {
				return ref, nil
			}
		}
		return "HEAD", nil
	}
	return "", nil
}

// RemoveWorktree removes a card's clean worktree. Git protects local changes.
func RemoveWorktree(dir, branch, path string) error {
	ref, err := worktreeRef(dir, path)
	if err != nil || ref == "" {
		return err
	}
	if ref != branchRef(branch) {
		return fmt.Errorf("worktree %s is on %s", path, ref)
	}
	_, err = Run(dir, "worktree", "remove", "--", path)
	return err
}

// Diff renders a patch starting where the card diverged from the base.
func Diff(dir, base, commit string) ([]byte, error) {
	return run(dir, nil, "diff", "--binary", "--full-index", "--no-ext-diff", "--no-textconv",
		branchRef(base)+"..."+commit, "--")
}

// MergeConflict checks the proposed merge without changing either checkout.
func MergeConflict(dir, base, commit string) (bool, error) {
	_, err := Run(dir, "merge-tree", "--write-tree", branchRef(base), commit)
	if exited(err, 1) {
		return true, nil
	}
	return false, err
}

// IsAncestor reports whether commit is reachable from the local base branch.
func IsAncestor(dir, commit, base string) (bool, error) {
	_, err := Run(dir, "merge-base", "--is-ancestor", commit, branchRef(base))
	if exited(err, 1) {
		return false, nil
	}
	return err == nil, err
}

// Merge records a merge commit on the base in a clean main checkout.
func Merge(dir, base, commit, branch, role string) error {
	head, err := Run(dir, "symbolic-ref", "--quiet", "HEAD")
	if err != nil || head != branchRef(base) {
		return fmt.Errorf("check out %s in the main clone (%s) before merging", base, dir)
	}
	if err := requireClean(dir); err != nil {
		return err
	}
	_, err = run(dir, Identity(role), "merge", "--no-ff", "--no-edit", "-m",
		"Merge branch '"+branch+"'", "--", commit)
	return err
}

func requireClean(dir string) error {
	state, err := Run(dir, "status", "--porcelain", "--untracked-files=all")
	if err == nil && state != "" {
		return fmt.Errorf("%s has local changes; commit or set them aside first", dir)
	}
	return err
}
