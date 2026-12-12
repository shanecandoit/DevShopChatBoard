// Package sprint manages the sprints/ folder. Only one sprint is active at a time.
package sprint

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"DevShopChatBoard/internal/clock"
	"DevShopChatBoard/internal/fileio"
)

// FileName is the file in each sprint folder that describes the sprint.
const FileName = "sprint.yaml"

// Sprint states.
const (
	Active = "active"
	Closed = "closed"
)

// Subfolders created in every sprint folder.
var subdirs = []string{"cards", "mail", "prs", "qa", "logs", "site"}

var dirNameRE = regexp.MustCompile(`^sprint-(\d+)$`)

// ErrNoActive means no sprint is active.
var ErrNoActive = errors.New("no active sprint")

// Sprint is the contents of sprint.yaml.
type Sprint struct {
	ID         string     `yaml:"id" json:"id"`
	Status     string     `yaml:"status" json:"status"`
	Prompt     string     `yaml:"prompt" json:"prompt"`
	Repo       string     `yaml:"repo" json:"repo"`         // what the user gave: a URL or a path
	RepoDir    string     `yaml:"repo_dir" json:"repo_dir"` // the clone, relative to the project root
	BaseBranch string     `yaml:"base_branch" json:"base_branch"`
	Goal       string     `yaml:"goal,omitempty" json:"goal,omitempty"`
	StartedAt  time.Time  `yaml:"started_at" json:"started_at"`
	ClosedAt   *time.Time `yaml:"closed_at,omitempty" json:"closed_at,omitempty"`

	Dir string `yaml:"-" json:"-"` // absolute path of this sprint's folder
}

// Root returns the sprints/ folder of a project.
func Root(projectRoot string) string { return filepath.Join(projectRoot, "sprints") }

// CardsDir is where this sprint's card files live.
func (s *Sprint) CardsDir() string { return filepath.Join(s.Dir, "cards") }

// MailDir is where this sprint's messages live.
func (s *Sprint) MailDir() string { return filepath.Join(s.Dir, "mail") }

// Save writes sprint.yaml.
func (s *Sprint) Save() error {
	data, err := fileio.MarshalYAML(s)
	if err != nil {
		return err
	}
	return fileio.WriteAtomic(filepath.Join(s.Dir, FileName), data)
}

// Close marks the sprint closed and saves it.
func (s *Sprint) Close() error {
	now := clock.Now()
	s.Status = Closed
	s.ClosedAt = &now
	return s.Save()
}

// All loads every sprint in the project, oldest first. Folders without a
// sprint.yaml are skipped.
func All(projectRoot string) ([]*Sprint, error) {
	entries, err := os.ReadDir(Root(projectRoot))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	type numbered struct {
		n int
		s *Sprint
	}
	var found []numbered
	for _, e := range entries {
		m := dirNameRE.FindStringSubmatch(e.Name())
		if !e.IsDir() || m == nil {
			continue
		}
		dir := filepath.Join(Root(projectRoot), e.Name())
		var s Sprint
		if err := fileio.ReadYAML(filepath.Join(dir, FileName), &s); err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return nil, err
		}
		s.Dir = dir
		n, _ := strconv.Atoi(m[1])
		found = append(found, numbered{n, &s})
	}
	sort.Slice(found, func(i, j int) bool { return found[i].n < found[j].n })
	all := make([]*Sprint, len(found))
	for i, f := range found {
		all[i] = f.s
	}
	return all, nil
}

// Current returns the active sprint, or ErrNoActive.
func Current(projectRoot string) (*Sprint, error) {
	all, err := All(projectRoot)
	if err != nil {
		return nil, err
	}
	var active []*Sprint
	for _, s := range all {
		if s.Status == Active {
			active = append(active, s)
		}
	}
	switch len(active) {
	case 0:
		return nil, ErrNoActive
	case 1:
		return active[0], nil
	}
	ids := make([]string, len(active))
	for i, s := range active {
		ids[i] = s.ID
	}
	return nil, fmt.Errorf("more than one sprint is active (%s); only one may be. Set status: closed in the others' sprint.yaml",
		strings.Join(ids, ", "))
}

// Create starts a new sprint from s, which supplies the prompt, repo and
// base branch. It fails if a sprint is already active. On success s has
// its ID, folder and start time filled in.
func Create(projectRoot string, s *Sprint) error {
	cur, err := Current(projectRoot)
	if err == nil {
		return fmt.Errorf("%s is still active; close it first with: devshop close", cur.ID)
	}
	if !errors.Is(err, ErrNoActive) {
		return err
	}
	if err := os.MkdirAll(Root(projectRoot), 0o755); err != nil {
		return err
	}
	n, err := nextNumber(projectRoot)
	if err != nil {
		return err
	}
	for range 100 {
		id := fmt.Sprintf("sprint-%03d", n)
		dir := filepath.Join(Root(projectRoot), id)
		err := os.Mkdir(dir, 0o755)
		if errors.Is(err, fs.ErrExist) {
			n++
			continue
		}
		if err != nil {
			return err
		}
		for _, sub := range subdirs {
			if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
				return err
			}
		}
		s.ID = id
		s.Dir = dir
		s.Status = Active
		if s.StartedAt.IsZero() {
			s.StartedAt = clock.Now()
		}
		return s.Save()
	}
	return errors.New("could not find a free sprint number")
}

// nextNumber looks at every sprint-NNN folder, with or without a sprint.yaml.
func nextNumber(projectRoot string) (int, error) {
	entries, err := os.ReadDir(Root(projectRoot))
	if err != nil {
		return 0, err
	}
	max := 0
	for _, e := range entries {
		if m := dirNameRE.FindStringSubmatch(e.Name()); m != nil {
			if n, _ := strconv.Atoi(m[1]); n > max {
				max = n
			}
		}
	}
	return max + 1, nil
}
