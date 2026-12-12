package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"DevShopChatBoard/internal/pi"
)

func (s *shop) turnOrder(order string) {
	s.t.Helper()
	path := filepath.Join(s.root, "devshop.yaml")
	data, err := os.ReadFile(path)
	if err != nil {
		s.t.Fatal(err)
	}
	yaml := strings.Replace(string(data), "[cto, sr-dev, jr-dev, dba, sec, qa, tech-writer, marketer]", order, 1)
	if err := os.WriteFile(path, []byte(yaml), 0o644); err != nil {
		s.t.Fatal(err)
	}
}

func requestValue(req pi.Request, key string) string {
	for _, item := range req.Env {
		if val, ok := strings.CutPrefix(item, key+"="); ok {
			return val
		}
	}
	return ""
}

func TestRoundsPickUnreadThenHighestReadyCard(t *testing.T) {
	s := newShop(t)
	s.ok("", "init", "--repo", s.repo, "--prompt", "Test the turn order")
	s.turnOrder("[jr-dev]")
	s.ok("", "card", "add", "A prerequisite", "--backlog")
	s.ok("", "card", "add", "Urgent but waiting", "--role", "jr-dev", "--priority", "1", "--depends", "1")
	s.ok("", "card", "add", "Ready card", "--role", "jr-dev", "--priority", "2")
	s.ok("", "mail", "send", "--to", "jr-dev", "--subject", "Read first", "--body", "Use the existing README.")
	var picked []string
	s.runPi = func(req pi.Request, _ *os.File) (pi.Summary, error) {
		if id := requestValue(req, "DEVSHOP_CARD"); id != "" {
			picked = append(picked, id)
			s.commit("workspace/cards/DS-003", "work.txt", "ready\n")
			s.ok("jr-dev", "card", "move", id, "review")
		} else {
			mustContain(t, "mail prompt", req.Prompt, "Read first", "Use the existing README.")
			picked = append(picked, "mail")
		}
		return pi.Summary{FinalText: "Finished the turn."}, nil
	}
	s.ok("", "step")
	if !slices.Equal(picked, []string{"mail"}) {
		t.Fatalf("first round picked %v", picked)
	}
	mustContain(t, "mail marked read", s.ok("jr-dev", "mail", "list", "--unread"), "No messages")
	mustContain(t, "idle round", s.ok("", "run", "--rounds", "4"), "Round 2", "No roles have work")
	if !slices.Equal(picked, []string{"mail", "DS-003"}) {
		t.Fatalf("expected mail then ready card, got %v", picked)
	}
	dir := filepath.Join(s.root, "sprints", "sprint-001")
	for _, name := range []string{"todo.md", "site/index.html", "site/inbox.html", "site/cards/DS-003.html"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	todo, err := os.ReadFile(filepath.Join(dir, "todo.md"))
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, "generated checklist", string(todo), "DS-002 Urgent but waiting (P1, todo", "DS-003 Ready card (P2, review")
	// A later round updates the checkbox from the on-disk card status.
	s.ok("", "card", "move", "3", "done", "--force")
	s.ok("", "step")
	todo, err = os.ReadFile(filepath.Join(dir, "todo.md"))
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, "finished item", string(todo), "- [x] DS-003 Ready card")
}

func TestRoundsFinishCurrentTurnWhenCancelled(t *testing.T) {
	s := newShop(t)
	s.ok("", "init", "--repo", s.repo, "--prompt", "Test stop between turns")
	s.turnOrder("[jr-dev, sr-dev]")
	s.ok("", "mail", "send", "--to", "jr-dev,sr-dev", "--subject", "Test", "--body", "Please review.")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s.ctx = ctx
	var roles []string
	s.runPi = func(req pi.Request, _ *os.File) (pi.Summary, error) {
		roles = append(roles, requestValue(req, "DEVSHOP_ROLE"))
		cancel()
		return pi.Summary{FinalText: "Turn completed."}, nil
	}
	mustContain(t, "cancelled run", s.ok("", "run"), "Stopped between turns")
	if !slices.Equal(roles, []string{"jr-dev"}) {
		t.Fatalf("unexpected turns after cancellation: %v", roles)
	}
	mustContain(t, "current finished", s.ok("jr-dev", "mail", "list", "--unread"), "No messages")
	mustContain(t, "next still unread", s.ok("sr-dev", "mail", "list", "--unread"), "Test")
}

func TestPlanningResumesAndCreatesCardsOnce(t *testing.T) {
	s := newShop(t)
	s.ok("", "init", "--repo", s.repo, "--prompt", "Make the README better")
	failed, invalidCards := false, false
	var calls []string
	s.runPi = func(req pi.Request, _ *os.File) (pi.Summary, error) {
		role := requestValue(req, "DEVSHOP_ROLE")
		switch {
		case strings.Contains(req.Prompt, "draft plan.md"):
			calls = append(calls, "draft")
			mustContain(t, "draft prompt", req.Prompt, "Repository snapshot", "# todo api")
			if len(req.Tools) != 0 || req.SystemPrompt == "" {
				t.Fatal("planning should use the snapshot and answer directly")
			}
			return pi.Summary{FinalText: "# Draft\n\nImprove the README."}, nil
		case strings.Contains(req.Prompt, "short planning comment"):
			calls = append(calls, role)
			if role == "jr-dev" && !failed {
				failed = true
				return pi.Summary{}, errors.New("model temporarily offline")
			}
			return pi.Summary{FinalText: "Cover setup and verification."}, nil
		case strings.Contains(req.Prompt, "Revise the plan"):
			calls = append(calls, "revise")
			mustContain(t, "CTO revision", req.Prompt, "Cover setup and verification")
			return pi.Summary{FinalText: "# Revised\n\nAdd verified setup steps."}, nil
		case strings.Contains(req.Prompt, "Draft the sprint checklist"):
			calls = append(calls, "breakdown")
			return pi.Summary{FinalText: "1. Add setup.\n2. Verify setup."}, nil
		case strings.Contains(req.Prompt, "one YAML document"):
			calls = append(calls, "cards")
			if !invalidCards {
				invalidCards = true
				return pi.Summary{FinalText: "Let me inspect the repository.<tool_call>tool/use</tool_call>"}, nil
			}
			return pi.Summary{FinalText: `goal: Verified setup steps
cards:
  - key: setup
    title: Document setup
    role: jr-dev
    acceptance: [README describes the steps]
  - key: verify
    title: Verify setup
    role: qa
    depends_on: [setup]
    acceptance: [The documented steps run]
`}, nil
		}
		t.Fatalf("unexpected planning prompt: %s", req.Prompt)
		return pi.Summary{}, nil
	}
	mustContain(t, "planning failure", s.fails("", "plan"), "model temporarily offline")
	mustContain(t, "malformed planner output", s.fails("", "plan"), "returned tool markup")
	mustContain(t, "resumed planning", s.ok("", "plan"), "Planned sprint-001 and published its checklist")
	want := []string{"draft", "sr-dev", "jr-dev", "jr-dev", "dba", "sec", "qa", "tech-writer", "marketer", "revise", "breakdown", "cards", "cards"}
	if !slices.Equal(calls, want) {
		t.Fatalf("planning calls = %v, want %v", calls, want)
	}
	mustContain(t, "dependent task", s.ok("", "card", "show", "2"), "title: Verify setup", "depends_on: [DS-001]")
	mustContain(t, "idempotent planning", s.ok("", "plan"), "already has a plan and cards")
	if !slices.Equal(calls, want) {
		t.Fatalf("completed plan ran more Pi turns: %v", calls)
	}
	for name, want := range map[string]string{"plan.md": "# Revised", "todo.md": "DS-002 Verify setup"} {
		data, err := os.ReadFile(filepath.Join(s.root, "sprints", "sprint-001", name))
		if err != nil {
			t.Fatal(err)
		}
		mustContain(t, name, string(data), want)
	}
}
