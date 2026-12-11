package board

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"DevShopChatBoard/internal/fileio"
)

// Store reads and writes the card files in one sprint's cards/ folder.
type Store struct {
	Dir     string // the sprint's cards/ folder
	Prefix  string // card ID prefix, e.g. "DS"
	FirstID int    // minimum ID number for new cards
}

func (s *Store) path(id string) string { return filepath.Join(s.Dir, id+".yaml") }

// Get loads one card. The ID may be given loosely, e.g. "12" or "ds-12".
func (s *Store) Get(id string) (*Card, error) {
	id = NormalizeID(s.Prefix, id)
	if _, ok := ParseID(s.Prefix, id); !ok {
		return nil, fmt.Errorf("%w: %q is not a card ID like %s", ErrNotFound, id, FormatID(s.Prefix, 1))
	}
	var c Card
	if err := fileio.ReadYAML(s.path(id), &c); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("%w: %s", ErrNotFound, id)
		}
		return nil, err
	}
	if c.ID != id {
		return nil, fmt.Errorf("%s: the file says id %q; the id must match the file name", s.path(id), c.ID)
	}
	return &c, nil
}

// Exists reports whether a card file exists for the ID.
func (s *Store) Exists(id string) bool {
	id = NormalizeID(s.Prefix, id)
	if _, ok := ParseID(s.Prefix, id); !ok {
		return false
	}
	_, err := os.Stat(s.path(id))
	return err == nil
}

// List loads every card, in ID order.
func (s *Store) List() ([]*Card, error) {
	ids, err := s.ids()
	if err != nil {
		return nil, err
	}
	cards := make([]*Card, 0, len(ids))
	for _, n := range ids {
		c, err := s.Get(FormatID(s.Prefix, n))
		if err != nil {
			return nil, err
		}
		cards = append(cards, c)
	}
	return cards, nil
}

// ids returns the numbers of the card files present, sorted.
func (s *Store) ids() ([]int, error) {
	entries, err := os.ReadDir(s.Dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var ids []int
	for _, e := range entries {
		name, ok := strings.CutSuffix(e.Name(), ".yaml")
		if !ok || e.IsDir() {
			continue
		}
		if n, ok := ParseID(s.Prefix, name); ok {
			ids = append(ids, n)
		}
	}
	sort.Ints(ids)
	return ids, nil
}

// Save writes an existing card back to its file.
func (s *Store) Save(c *Card) error {
	if err := c.Validate(); err != nil {
		return err
	}
	data, err := fileio.MarshalYAML(c)
	if err != nil {
		return err
	}
	return fileio.WriteAtomic(s.path(c.ID), data)
}

// Create gives the card the next free ID and writes it.
func (s *Store) Create(c *Card) error {
	if err := os.MkdirAll(s.Dir, 0o755); err != nil {
		return err
	}
	n, err := s.NextNumber()
	if err != nil {
		return err
	}
	// Someone else may claim the same number first; if so, try the next one.
	for range 100 {
		c.ID = FormatID(s.Prefix, n)
		if err := c.Validate(); err != nil {
			return err
		}
		data, err := fileio.MarshalYAML(c)
		if err != nil {
			return err
		}
		err = fileio.CreateNew(s.path(c.ID), data)
		if err == nil {
			return nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return err
		}
		n++
	}
	return errors.New("could not find a free card ID")
}

// NextNumber returns the next unused number in this store.
func (s *Store) NextNumber() (int, error) {
	ids, err := s.ids()
	if err != nil {
		return 0, err
	}
	n := max(1, s.FirstID)
	if len(ids) > 0 {
		n = max(n, ids[len(ids)-1]+1)
	}
	return n, nil
}
