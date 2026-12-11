package gitx

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestRepoName(t *testing.T) {
	for in, want := range map[string]string{
		"https://github.com/acme/shop.git": "shop",
		"https://github.com/acme/shop/":    "shop",
		"git@github.com:acme/shop.git":     "shop",
		`C:\code\my shop`:                  "my-shop",
		"/home/me/api":                     "api",
		"../thing.git":                     "thing",
		"":                                 "repo",
	} {
		if got := RepoName(in); got != want {
			t.Errorf("RepoName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCloneLocal(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	src := makeTestRepo(t)
	dst := filepath.Join(t.TempDir(), "clone")
	if err := Clone(src, dst); err != nil {
		t.Fatal(err)
	}
	if !IsRepo(dst) {
		t.Error("clone is not a repo")
	}
	if !HasBranch(dst, "main") || HasBranch(dst, "nope") {
		t.Error("HasBranch is wrong")
	}
}

// makeTestRepo creates a git repo with one commit on main and returns its path.
func makeTestRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# test\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"init", "--quiet", "-b", "main"},
		{"add", "README.md"},
		{"-c", "user.name=test", "-c", "user.email=test@example.com", "commit", "--quiet", "-m", "first"},
	} {
		if _, err := Run(dir, args...); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}
