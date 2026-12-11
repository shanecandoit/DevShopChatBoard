package sprint

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestOneSprintAtATime(t *testing.T) {
	root := t.TempDir()
	if _, err := Current(root); !errors.Is(err, ErrNoActive) {
		t.Fatalf("empty project: err = %v, want ErrNoActive", err)
	}

	first := &Sprint{Prompt: "build it", Repo: "x", RepoDir: "workspace/x", BaseBranch: "main"}
	if err := Create(root, first); err != nil {
		t.Fatal(err)
	}
	if first.ID != "sprint-001" || first.Status != Active || first.StartedAt.IsZero() {
		t.Fatalf("created %+v", first)
	}
	for _, sub := range subdirs {
		if _, err := os.Stat(filepath.Join(first.Dir, sub)); err != nil {
			t.Errorf("missing %s/: %v", sub, err)
		}
	}

	if err := Create(root, &Sprint{Prompt: "more"}); err == nil {
		t.Fatal("a second sprint started while the first is active")
	}

	cur, err := Current(root)
	if err != nil || cur.ID != "sprint-001" || cur.Prompt != "build it" {
		t.Fatalf("Current() = %+v, %v", cur, err)
	}
	if err := cur.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := Current(root); !errors.Is(err, ErrNoActive) {
		t.Fatalf("after close: err = %v, want ErrNoActive", err)
	}

	second := &Sprint{Prompt: "next"}
	if err := Create(root, second); err != nil {
		t.Fatal(err)
	}
	if second.ID != "sprint-002" {
		t.Errorf("second sprint is %s, want sprint-002", second.ID)
	}
	all, err := All(root)
	if err != nil || len(all) != 2 || all[0].ClosedAt == nil {
		t.Errorf("All() = %v, %v", all, err)
	}
}
