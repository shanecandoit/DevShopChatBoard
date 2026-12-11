package board

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseStatus(t *testing.T) {
	for in, want := range map[string]Status{"in-progress": InProgress, " QA ": QA, "todo": Todo, "in_progress": InProgress} {
		if got, err := ParseStatus(in); err != nil || got != want {
			t.Errorf("ParseStatus(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	if _, err := ParseStatus("doing"); err == nil {
		t.Error("ParseStatus(doing): expected an error")
	}
}

func TestWorkflow(t *testing.T) {
	// The happy path, start to finish.
	path := []Status{Backlog, Todo, InProgress, Review, QA, PR, Done}
	for i := 0; i < len(path)-1; i++ {
		if !CanMove(path[i], path[i+1]) {
			t.Errorf("can't move %s → %s", path[i], path[i+1])
		}
	}
	// Rejections send work back to the dev.
	for _, from := range []Status{Review, QA, PR} {
		if !CanMove(from, InProgress) {
			t.Errorf("can't send %s back to in_progress", from)
		}
	}
	// No skipping review or QA, and done is final.
	for _, bad := range [][2]Status{{InProgress, QA}, {InProgress, PR}, {Review, PR}, {Todo, Done}, {Done, Todo}} {
		if CanMove(bad[0], bad[1]) {
			t.Errorf("should not move %s → %s", bad[0], bad[1])
		}
	}
}

func TestMove(t *testing.T) {
	c := &Card{ID: "DS-001", Title: "x", Type: "feature", Status: Todo, Priority: 3}
	if err := c.Move(InProgress, "jr-dev", false, ""); err != nil {
		t.Fatal(err)
	}
	if err := c.Move(Done, "jr-dev", false, ""); err == nil || !strings.Contains(err.Error(), "review") {
		t.Errorf("skipping to done: err = %v, want one that lists the allowed moves", err)
	}
	if err := c.Move(Done, "user", true, "shipped by hand"); err != nil {
		t.Fatal(err)
	}
	if len(c.History) != 2 || c.History[0].Event != "moved" || c.History[1].Event != "forced" {
		t.Errorf("history = %+v", c.History)
	}
	if err := c.Move(Done, "user", true, ""); err == nil {
		t.Error("moving to the same status should fail")
	}
}

func TestNormalizeID(t *testing.T) {
	for in, want := range map[string]string{"12": "DS-012", "ds-12": "DS-012", "DS-012": "DS-012", "DS-1234": "DS-1234", "kickoff": "KICKOFF"} {
		if got := NormalizeID("DS", in); got != want {
			t.Errorf("NormalizeID(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestStore(t *testing.T) {
	s := &Store{Dir: filepath.Join(t.TempDir(), "cards"), Prefix: "DS"}
	a := &Card{Title: "First", Type: "feature", Status: Todo, Priority: 2, Description: "line one\nline two"}
	b := &Card{Title: "Second", Type: "bug", Status: Backlog, Priority: 1}
	for _, c := range []*Card{a, b} {
		if err := s.Create(c); err != nil {
			t.Fatal(err)
		}
	}
	if a.ID != "DS-001" || b.ID != "DS-002" {
		t.Fatalf("IDs = %s, %s", a.ID, b.ID)
	}

	got, err := s.Get("2")
	if err != nil || got.Title != "Second" {
		t.Fatalf("Get(2) = %+v, %v", got, err)
	}
	got.Priority = 4
	if err := s.Save(got); err != nil {
		t.Fatal(err)
	}
	all, err := s.List()
	if err != nil || len(all) != 2 || all[0].ID != "DS-001" || all[1].Priority != 4 {
		t.Fatalf("List() = %v, %v", all, err)
	}
	if all[0].Description != "line one\nline two" {
		t.Errorf("multi-line description came back as %q", all[0].Description)
	}

	if _, err := s.Get("DS-099"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Get(DS-099): err = %v, want ErrNotFound", err)
	}
	if _, err := s.Get("../sprint"); !errors.Is(err, ErrNotFound) {
		t.Errorf("Get(../sprint): err = %v, want ErrNotFound", err)
	}
	if s.Exists("../sprint") {
		t.Error("Exists(../sprint) should be false")
	}
	if err := s.Save(&Card{ID: "DS-003", Title: "", Type: "feature", Status: Todo, Priority: 3}); err == nil {
		t.Error("saving a card with no title should fail")
	}
}

func TestStoreRejectsHandEditTypos(t *testing.T) {
	dir := t.TempDir()
	s := &Store{Dir: dir, Prefix: "DS"}
	yaml := "id: DS-001\ntitle: x\ntype: feature\nstatus: todo\npriorty: 1\n"
	if err := os.WriteFile(filepath.Join(dir, "DS-001.yaml"), []byte(yaml), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Get("DS-001"); err == nil || !strings.Contains(err.Error(), "priorty") {
		t.Errorf("Get with a misspelled key: err = %v, want it to name the key", err)
	}
}
