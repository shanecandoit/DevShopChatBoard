package fileio

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestCreateNewClaimsOnce(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "0001.yaml")
	if err := CreateNew(path, []byte("first")); err != nil {
		t.Fatal(err)
	}
	if err := CreateNew(path, []byte("second")); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("second CreateNew: err = %v, want fs.ErrExist", err)
	}
	if data, _ := os.ReadFile(path); string(data) != "first" {
		t.Errorf("file = %q, want the first write kept", data)
	}
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Errorf("temp files left behind: %v", entries)
	}
}

func TestWriteAtomicReplaces(t *testing.T) {
	path := filepath.Join(t.TempDir(), "card.yaml")
	for _, s := range []string{"one", "two"} {
		if err := WriteAtomic(path, []byte(s)); err != nil {
			t.Fatal(err)
		}
	}
	if data, _ := os.ReadFile(path); string(data) != "two" {
		t.Errorf("file = %q, want two", data)
	}
}
