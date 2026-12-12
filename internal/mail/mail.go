// Package mail holds the messages the team sends each other: one YAML file
// per message in the sprint's mail/ folder.
package mail

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"DevShopChatBoard/internal/clock"
	"DevShopChatBoard/internal/fileio"
)

// Team as a recipient means everyone except the sender.
const Team = "team"

// Message is one piece of mail.
type Message struct {
	ID            string    `yaml:"id" json:"id"`
	Thread        string    `yaml:"thread,omitempty" json:"thread,omitempty"` // usually a card ID
	From          string    `yaml:"from" json:"from"`
	To            []string  `yaml:"to,flow" json:"to"`
	Cc            []string  `yaml:"cc,omitempty,flow" json:"cc,omitempty"`
	Subject       string    `yaml:"subject" json:"subject"`
	At            time.Time `yaml:"at" json:"at"`
	Body          string    `yaml:"body" json:"body"`
	ReadBy        []string  `yaml:"read_by,omitempty,flow" json:"read_by,omitempty"`
	WorkflowEvent string    `yaml:"workflow_event,omitempty" json:"-"`
}

// IsFor reports whether the message is in role's inbox: addressed or copied
// to role, or sent to the team by someone else.
func (m *Message) IsFor(role string) bool {
	if slices.Contains(m.To, role) || slices.Contains(m.Cc, role) {
		return true
	}
	return role != m.From && (slices.Contains(m.To, Team) || slices.Contains(m.Cc, Team))
}

// IsReadBy reports whether role has read the message.
func (m *Message) IsReadBy(role string) bool { return slices.Contains(m.ReadBy, role) }

// MarkRead records that role read the message. It returns false if role had
// already read it.
func (m *Message) MarkRead(role string) bool {
	if m.IsReadBy(role) {
		return false
	}
	m.ReadBy = append(m.ReadBy, role)
	return true
}

// FormatID builds a message ID such as 0042.
func FormatID(n int) string { return fmt.Sprintf("%04d", n) }

// NormalizeID accepts "42" or "0042" and returns "0042".
func NormalizeID(s string) string {
	s = strings.TrimSpace(s)
	if n, err := strconv.Atoi(s); err == nil && n > 0 {
		return FormatID(n)
	}
	return s
}

// ErrNotFound means there is no message with the given ID.
var ErrNotFound = errors.New("no such message")

// Store reads and writes the message files in one sprint's mail/ folder.
type Store struct {
	Dir string
}

func (s *Store) path(id string) string { return filepath.Join(s.Dir, id+".yaml") }

// Send gives the message the next free ID, stamps the time and writes it.
func (s *Store) Send(m *Message) error {
	if len(m.To) == 0 {
		return errors.New("a message needs at least one recipient")
	}
	if m.At.IsZero() {
		m.At = clock.Now()
	}
	if err := os.MkdirAll(s.Dir, 0o755); err != nil {
		return err
	}
	ids, err := s.ids()
	if err != nil {
		return err
	}
	n := 1
	if len(ids) > 0 {
		n = ids[len(ids)-1] + 1
	}
	for range 100 {
		m.ID = FormatID(n)
		data, err := fileio.MarshalYAML(m)
		if err != nil {
			return err
		}
		err = fileio.CreateNew(s.path(m.ID), data)
		if err == nil {
			return nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return err
		}
		n++
	}
	return errors.New("could not find a free message ID")
}

// Save writes an existing message back, e.g. after MarkRead.
func (s *Store) Save(m *Message) error {
	data, err := fileio.MarshalYAML(m)
	if err != nil {
		return err
	}
	return fileio.WriteAtomic(s.path(m.ID), data)
}

// Get loads one message.
func (s *Store) Get(id string) (*Message, error) {
	id = NormalizeID(id)
	if n, err := strconv.Atoi(id); err != nil || n <= 0 {
		return nil, fmt.Errorf("%w: %q is not a message ID like 0042", ErrNotFound, id)
	}
	var m Message
	if err := fileio.ReadYAML(s.path(id), &m); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("%w: %s", ErrNotFound, id)
		}
		return nil, err
	}
	return &m, nil
}

// List loads every message, oldest first.
func (s *Store) List() ([]*Message, error) {
	ids, err := s.ids()
	if err != nil {
		return nil, err
	}
	msgs := make([]*Message, 0, len(ids))
	for _, n := range ids {
		m, err := s.Get(FormatID(n))
		if err != nil {
			return nil, err
		}
		msgs = append(msgs, m)
	}
	return msgs, nil
}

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
		if n, err := strconv.Atoi(name); err == nil && n > 0 {
			ids = append(ids, n)
		}
	}
	sort.Ints(ids)
	return ids, nil
}
