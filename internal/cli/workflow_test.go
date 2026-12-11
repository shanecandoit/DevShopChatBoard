package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"DevShopChatBoard/internal/gitx"
)

func (s *shop) git(dir string, args ...string) string {
	s.t.Helper()
	out, err := gitx.Run(filepath.Join(s.root, dir), args...)
	if err != nil {
		s.t.Fatal(err)
	}
	return out
}

func (s *shop) commit(dir, name, text string) {
	s.t.Helper()
	if err := os.WriteFile(filepath.Join(s.root, dir, name), []byte(text), 0o644); err != nil {
		s.t.Fatal(err)
	}
	s.git(dir, "add", "--", name)
	s.git(dir, "-c", "user.name=test", "-c", "user.email=test@example.com", "commit", "-m", "Update "+name)
}

func TestCardThroughMerge(t *testing.T) {
	s := newShop(t)
	s.ok("", "init", "--repo", s.repo, "--prompt", "Build and document a feature")
	s.ok("", "card", "add", "Add the feature", "--role", "jr-dev", "--label", "db,security", "--accept", "Feature is documented")
	s.ok("", "card", "add", "Follow-up docs", "--role", "sr-dev", "--depends", "1")
	mustContain(t, "owner permission", s.fails("sr-dev", "card", "move", "1", "in_progress"), "only the card's assignee")
	mustContain(t, "dependency", s.fails("sr-dev", "card", "move", "2", "in_progress"), "until DS-001 is done")
	s.ok("jr-dev", "card", "move", "1", "in_progress")
	mustContain(t, "no premature merge", s.ok("", "status"), "in_progress 1", "done 0")
	const tree = "workspace/cards/DS-001"
	const clone = "workspace/todo-api"
	if branch := s.git(tree, "branch", "--show-current"); branch != "card/DS-001-add-the-feature" {
		t.Fatalf("unexpected card branch %q", branch)
	}
	s.commit(tree, "feature.txt", "feature details\n")
	diff := s.ok("", "card", "diff", "1")
	if !strings.HasSuffix(diff, "+feature details\n") {
		t.Fatalf("unexpected diff: %q", diff)
	}
	s.ok("jr-dev", "card", "move", "1", "review")
	mustContain(t, "reviewers", s.ok("", "card", "show", "1"), "reviewers: [sr-dev, dba, sec]")
	mustContain(t, "review permission", s.fails("jr-dev", "review", "1", "approve", "OK"), "only an assigned reviewer")
	mustContain(t, "direct QA move", s.fails("", "card", "move", "1", "qa"), "must run devshop review")
	s.ok("sr-dev", "review", "1", "approve", "Code is clear")
	s.ok("dba", "review", "1", "approve", "Schema checked")
	mustContain(t, "remaining reviewer", s.ok("", "card", "show", "1"), "status: review")
	s.ok("sec", "review", "1", "approve", "Input checked")
	mustContain(t, "QA permission", s.fails("", "qa", "1", "pass", "Works"), "only the qa role")
	s.ok("qa", "qa", "1", "pass", "Smoke test passed", "--test", "cat feature.txt")
	prDir := filepath.Join(s.root, "sprints", "sprint-001", "prs")
	pr, err := os.ReadFile(filepath.Join(prDir, "DS-001.md"))
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, "PR", string(pr), "Schema checked", "Input checked", "Smoke test passed", "cat feature.txt", "devshop merge DS-001")
	patch, err := os.ReadFile(filepath.Join(prDir, "DS-001.patch"))
	if err != nil || string(patch) != diff {
		t.Fatalf("PR patch differs from card diff: %q, %v", patch, err)
	}
	if files, err := os.ReadDir(filepath.Join(s.root, "sprints", "sprint-001", "qa", "DS-001")); err != nil || len(files) != 1 {
		t.Fatalf("expected one QA report, got %v, %v", files, err)
	}
	out := s.ok("jr-dev", "mail", "list", "--thread", "1")
	mustContain(t, "thread", out, "Review approved", "QA passed")
	mustContain(t, "merge permission", s.fails("sr-dev", "merge", "1"), "only the user")
	s.ok("", "merge", "1")
	if _, err := os.Stat(filepath.Join(s.root, tree)); !os.IsNotExist(err) {
		t.Fatalf("merged worktree still exists: %v", err)
	}
	if parents := strings.Fields(s.git(clone, "rev-list", "--parents", "-n", "1", "HEAD")); len(parents) != 3 {
		t.Fatalf("expected merge commit with two parents: %v", parents)
	}
	s.ok("sr-dev", "card", "move", "2", "in_progress")
}

func TestConflictsAndManualMerge(t *testing.T) {
	s := newShop(t)
	s.ok("", "init", "--repo", s.repo, "--prompt", "Update docs")
	s.ok("", "card", "add", "Change README", "--role", "sr-dev")
	s.ok("sr-dev", "card", "move", "1", "in_progress")
	const tree = "workspace/cards/DS-001"
	const clone = "workspace/todo-api"
	s.commit(tree, "README.md", "card edit\n")
	s.commit(clone, "README.md", "base edit\n")
	s.ok("sr-dev", "card", "move", "1", "review")
	s.ok("cto", "review", "1", "approve", "Ready")
	mustContain(t, "conflict", s.ok("qa", "qa", "1", "pass", "Tested"), "returned to in_progress", "Merge conflicts")
	if s.git(clone, "status", "--porcelain") != "" {
		t.Fatal("merge-tree dirtied the main checkout")
	}
	s.git(tree, "-c", "user.name=test", "-c", "user.email=test@example.com", "merge", "--no-edit", "-X", "ours", "main")
	s.git(clone, "-c", "user.name=test", "-c", "user.email=test@example.com", "merge", "--no-ff", "--no-edit", "card/DS-001-change-readme")
	if err := os.WriteFile(filepath.Join(s.root, tree, "local.txt"), []byte("preserve this\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r := s.run("", "", "", "status")
	if r.code != 0 {
		t.Fatalf("status failed: %s", r.stderr)
	}
	mustContain(t, "hand merge", r.stdout, "Detected merge into main", "done 1")
	mustContain(t, "dirty worktree retained", r.stderr, "worktree cleanup pending")
	s.commit(tree, "local.txt", "preserve this\n")
	if _, err := os.Stat(filepath.Join(s.root, tree, "local.txt")); err != nil {
		t.Fatal(err)
	}
	// Cleanup cannot discard a commit added after the hand merge.
	s.ok("", "status")
	if _, err := os.Stat(filepath.Join(s.root, tree)); err != nil {
		t.Fatal(err)
	}
	s.git(clone, "-c", "user.name=test", "-c", "user.email=test@example.com", "merge", "--no-ff", "--no-edit", "card/DS-001-change-readme")
	s.ok("", "status")
	if _, err := os.Stat(filepath.Join(s.root, tree)); !os.IsNotExist(err) {
		t.Fatalf("clean merged worktree still exists: %v", err)
	}
}

func TestFailureLimitAndSplit(t *testing.T) {
	s := newShop(t)
	s.ok("", "init", "--repo", s.repo, "--prompt", "Break down a feature")
	s.ok("", "card", "add", "Large feature", "--role", "jr-dev")
	s.ok("", "card", "add", "Dependent work", "--role", "sr-dev", "--depends", "1")
	s.ok("jr-dev", "card", "move", "1", "in_progress")
	s.commit("workspace/cards/DS-001", "feature.txt", "first try\n")
	s.ok("jr-dev", "card", "move", "1", "review")
	s.ok("sr-dev", "review", "1", "changes", "Try a smaller implementation")
	s.ok("jr-dev", "card", "move", "1", "review")
	s.ok("sr-dev", "review", "1", "approve", "Ready for QA")
	s.ok("qa", "qa", "1", "fail", "Acceptance criteria fail")
	mustContain(t, "blocked", s.ok("", "card", "show", "1"), "status: blocked", "review_failures: 2")
	mustContain(t, "request", s.ok("cto", "mail", "list", "--thread", "1"), "Split requested")
	mustContain(t, "stop at limit", s.fails("jr-dev", "card", "move", "1", "in_progress"), "failure limit")
	mustContain(t, "split permission", s.fails("jr-dev", "card", "split", "1", "Part one", "Part two"), "only cto, sr-dev or the user")
	mustContain(t, "split", s.ok("cto", "card", "split", "1", "Part one", "Part two"), "DS-003, DS-004")
	mustContain(t, "parent", s.ok("", "card", "show", "1"), "status: split", "branch: card/DS-001-large-feature")
	mustContain(t, "child", s.ok("", "card", "show", "3"), "parent: DS-001", "assignee: jr-dev", "review_failures: 0")
	s.ok("jr-dev", "card", "move", "3", "in_progress")
	mustContain(t, "split prerequisite", s.fails("sr-dev", "card", "move", "2", "in_progress"), "until DS-001 is done")
	s.ok("", "card", "move", "3", "done", "--force")
	mustContain(t, "one remaining child", s.fails("sr-dev", "card", "move", "2", "in_progress"), "until DS-001 is done")
	s.ok("", "card", "move", "4", "done", "--force")
	s.ok("sr-dev", "card", "move", "2", "in_progress")
	s.ok("", "close", "--force")
	s.ok("", "init", "--repo", s.repo, "--prompt", "Next sprint")
	mustContain(t, "new ID", s.ok("", "card", "add", "Another feature"), "DS-005")
}

func TestInitSeedsEmptyRepositoryAndPreservesRoleBriefs(t *testing.T) {
	s := newShop(t)
	empty := filepath.Join(t.TempDir(), "empty")
	if _, err := gitx.Run(filepath.Dir(empty), "init", "--quiet", "-b", "master", empty); err != nil {
		t.Fatal(err)
	}
	s.ok("", "init", "--repo", empty, "--prompt", "Start empty")
	const clone = "workspace/empty"
	if branch := s.git(clone, "branch", "--show-current"); branch != "main" {
		t.Fatalf("base branch = %q", branch)
	}
	if commits := s.git(clone, "rev-list", "--count", "HEAD"); commits != "1" {
		t.Fatalf("expected one initial commit, got %q", commits)
	}
	if gitx.HasBranch(empty, "master") || gitx.HasBranch(empty, "main") {
		t.Fatal("init added a commit to the source repository")
	}
	brief := filepath.Join(s.root, "roles", "jr-dev.md")
	if _, err := os.ReadFile(brief); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(brief, []byte("Project-specific instructions\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s.ok("", "close")
	s.ok("", "init", "--repo", empty, "--prompt", "Second sprint")
	data, err := os.ReadFile(brief)
	if err != nil || string(data) != "Project-specific instructions\n" {
		t.Fatalf("init overwrote an existing brief: %q, %v", data, err)
	}
}
