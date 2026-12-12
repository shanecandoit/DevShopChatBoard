package cli

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"DevShopChatBoard/internal/gitx"
	"DevShopChatBoard/internal/pi"
)

// shop is a devshop project in a temp folder, with a local repo to work on.
type shop struct {
	t     *testing.T
	root  string
	repo  string
	ctx   context.Context
	runPi func(pi.Request, *os.File) (pi.Summary, error)
}

func newShop(t *testing.T) *shop {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	repo := filepath.Join(t.TempDir(), "todo-api")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("# todo api\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"init", "--quiet", "-b", "main"},
		{"add", "README.md"},
		{"-c", "user.name=test", "-c", "user.email=test@example.com", "commit", "--quiet", "-m", "first"},
	} {
		if _, err := gitx.Run(repo, args...); err != nil {
			t.Fatal(err)
		}
	}
	return &shop{t: t, root: t.TempDir(), repo: repo}
}

type result struct {
	code           int
	stdout, stderr string
}

// run runs devshop in dir (relative to the project root) as role ("" for the user).
func (s *shop) run(dir, role, stdin string, args ...string) result {
	s.t.Helper()
	var out, errOut bytes.Buffer
	env := Env{
		Context: s.ctx,
		runPi:   s.runPi,
		Stdout:  &out,
		Stderr:  &errOut,
		Stdin:   strings.NewReader(stdin),
		Dir:     filepath.Join(s.root, dir),
		Getenv: func(k string) string {
			if k == "DEVSHOP_ROLE" {
				return role
			}
			return ""
		},
	}
	code := Run(args, env)
	return result{code, out.String(), errOut.String()}
}

// ok runs a command that must succeed and returns its stdout.
func (s *shop) ok(role string, args ...string) string {
	s.t.Helper()
	r := s.run("", role, "", args...)
	if r.code != 0 {
		s.t.Fatalf("devshop %s (as %q) exited %d\nstdout: %s\nstderr: %s", strings.Join(args, " "), role, r.code, r.stdout, r.stderr)
	}
	return r.stdout
}

// fails runs a command that must fail and returns its stderr.
func (s *shop) fails(role string, args ...string) string {
	s.t.Helper()
	r := s.run("", role, "", args...)
	if r.code == 0 {
		s.t.Fatalf("devshop %s (as %q) should have failed\nstdout: %s", strings.Join(args, " "), role, r.stdout)
	}
	return r.stderr
}

func mustContain(t *testing.T, what, got string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(got, w) {
			t.Errorf("%s doesn't contain %q:\n%s", what, w, got)
		}
	}
}

func TestSprintLifecycle(t *testing.T) {
	s := newShop(t)

	// Before init there is no project.
	mustContain(t, "status before init", s.fails("", "status"), "devshop init")

	out := s.ok("", "init", "--repo", s.repo, "--prompt", "Build a todo API with login")
	mustContain(t, "init output", out, "Wrote devshop.yaml", "Started sprint-001", "workspace/todo-api", "sent to cto")
	for _, path := range []string{"devshop.yaml", "sprints/sprint-001/sprint.yaml", "workspace/todo-api/.git", "sprints/sprint-001/mail/0001.yaml"} {
		if _, err := os.Stat(filepath.Join(s.root, path)); err != nil {
			t.Errorf("init didn't create %s: %v", path, err)
		}
	}
	mustContain(t, "second init", s.fails("", "init", "--repo", s.repo, "--prompt", "again"), "sprint-001 is still active")

	// The CTO has the kickoff mail.
	mustContain(t, "cto inbox", s.ok("cto", "mail", "list"), "*", "0001", "Sprint kickoff")
	mustContain(t, "kickoff", s.ok("cto", "mail", "show", "1"), "Build a todo API with login")
	if strings.Contains(s.ok("cto", "mail", "list", "--unread"), "0001") {
		t.Error("kickoff still unread after mail show")
	}

	// Cards.
	mustContain(t, "add", s.ok("sr-dev", "card", "add", "Set up the project", "--role", "jr-dev", "--priority", "2",
		"--accept", "npm test runs, and passes", "--label", "chore"), "Created DS-001")
	mustContain(t, "add", s.ok("sr-dev", "card", "add", "--title", "Login endpoint", "--role", "jr-dev",
		"--depends", "1", "--reviewer", "sr-dev,sec", "--label", "security"), "Created DS-002")
	mustContain(t, "add with bad role", s.fails("", "card", "add", "x", "--role", "intern"), `"intern" is not a role`)
	mustContain(t, "add with bad dep", s.fails("", "card", "add", "x", "--depends", "DS-099"), "DS-099")

	show := s.ok("", "card", "show", "ds-2")
	mustContain(t, "card show", show, "id: DS-002", "depends_on: [DS-001]", "reviewers: [sr-dev, sec]", "by: sr-dev")
	acc := s.ok("", "card", "show", "1")
	mustContain(t, "comma kept in acceptance", acc, "npm test runs, and passes")

	// Moves follow the workflow; the agent who starts a card owns it.
	s.ok("", "card", "add", "Unassigned", "--priority", "5")
	mustContain(t, "move", s.ok("jr-dev", "card", "move", "DS-003", "in-progress"), "todo → in_progress")
	mustContain(t, "owner", s.ok("", "card", "show", "3"), "assignee: jr-dev")
	mustContain(t, "skip review", s.fails("jr-dev", "card", "move", "3", "done"), "can't move from in_progress to done")
	mustContain(t, "agent force", s.fails("jr-dev", "card", "move", "3", "done", "--force"), "only the user")
	s.ok("", "card", "move", "--force", "3", "done", "--note", "done by hand")
	mustContain(t, "forced", s.ok("", "card", "show", "3"), "event: forced", "note: done by hand")

	// Priority.
	mustContain(t, "priority", s.ok("", "priority", "DS-002", "1"), "DS-002 priority: 3 → 1")
	mustContain(t, "bad priority", s.fails("", "priority", "DS-002", "9"), "between 1")

	// Mail between agents, and a team broadcast.
	mustContain(t, "send", s.ok("sr-dev", "mail", "send", "--to", "jr-dev", "--cc", "sec", "--thread", "2", "--body", "Use a constant-time compare."), "Sent 0002")
	in := s.ok("jr-dev", "mail", "list")
	mustContain(t, "jr-dev inbox", in, "0002", "DS-002: Login endpoint")
	if strings.Contains(in, "0001") {
		t.Error("jr-dev sees the cto's kickoff mail")
	}
	r := s.run("", "cto", "Plan is in plan.md.\n", "mail", "send", "--to", "team", "--subject", "Plan", "--body", "-")
	if r.code != 0 {
		t.Fatalf("send from stdin failed: %s", r.stderr)
	}
	mustContain(t, "qa sees broadcast", s.ok("qa", "mail", "list"), "Plan")
	mustContain(t, "thread filter", s.ok("", "mail", "list", "--all", "--thread", "DS-002"), "0002")
	mustContain(t, "bad recipient", s.fails("sr-dev", "mail", "send", "--to", "boss", "--body", "hi"), `"boss" is not a role`)
	mustContain(t, "bad role env", s.fails("intern", "status"), "DEVSHOP_ROLE")

	// Status works from inside the clone, too.
	r = s.run("workspace/todo-api", "", "", "status")
	if r.code != 0 {
		t.Fatalf("status from a subfolder failed: %s", r.stderr)
	}
	mustContain(t, "status", r.stdout, "sprint-001 (active)", "todo 2", "done 1", "DS-002", "P1", "after DS-001", "Mail: 1 unread for user")

	// Closing.
	mustContain(t, "agent close", s.fails("cto", "close"), "only the user")
	mustContain(t, "close with open cards", s.fails("", "close"), "2 cards are not done")
	mustContain(t, "close", s.ok("", "close", "--force"), "Closed sprint-001", "2 cards were left open")
	mustContain(t, "status after close", s.ok("", "status"), "No active sprint")

	// The next sprint reuses the clone.
	mustContain(t, "second sprint", s.ok("", "init", "--repo", s.repo, "--prompt", "Add search"), "Using the existing clone", "sprint-002")
}

func TestUsageErrors(t *testing.T) {
	s := newShop(t)
	if r := s.run("", "", "", "frobnicate"); r.code != 2 || !strings.Contains(r.stderr, "unknown command") {
		t.Errorf("unknown command: %+v", r)
	}
	if r := s.run("", "", "", "init", "--repo", s.repo); r.code != 2 {
		t.Errorf("init without a prompt: exit %d, want 2", r.code)
	}
	if r := s.run("", "", "", "init", "--nope"); r.code != 2 || !strings.Contains(r.stderr, "flag provided but not defined") {
		t.Errorf("bad flag: %+v", r)
	}
	if r := s.run("", "", "", "help"); r.code != 0 || !strings.Contains(r.stdout, "card move") {
		t.Errorf("help: %+v", r)
	}
}
