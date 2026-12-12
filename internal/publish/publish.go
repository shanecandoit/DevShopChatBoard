// Package publish writes the static sprint board, inbox and card pages.
package publish

import (
	"bytes"
	"embed"
	"html/template"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"DevShopChatBoard/internal/board"
	"DevShopChatBoard/internal/config"
	"DevShopChatBoard/internal/fileio"
	"DevShopChatBoard/internal/mail"
	"DevShopChatBoard/internal/sprint"
)

//go:embed templates/*.html assets/*
var files embed.FS

var templates = template.Must(template.New("site").Funcs(template.FuncMap{
	"status": statusLabel,
	"join":   strings.Join,
	"date":   func(t time.Time) string { return t.Local().Format("Jan 2, 2006 · 15:04") },
	"event":  func(s string) string { return strings.ReplaceAll(s, "_", " ") },
}).ParseFS(files, "templates/*.html"))

type Snapshot struct {
	Sprint   *sprint.Sprint
	Cards    []*board.Card   // sorted by priority
	Messages []*mail.Message // oldest first
	Roles    []string
	Patches  map[string][]byte
}

type page struct {
	Title, Section, Prefix string
	Sprint                 *sprint.Sprint
}

type column struct {
	Status board.Status
	Cards  []*board.Card
}

type message struct {
	*mail.Message
	Inboxes []string
}

type patchLine struct{ Type, Text string }

// Site publishes a snapshot to an ordinary folder that can be opened in a browser.
func Site(dir string, s Snapshot) error {
	if err := os.MkdirAll(filepath.Join(dir, "cards"), 0o755); err != nil {
		return err
	}
	for _, name := range []string{"style.css", "inbox.js"} {
		data, err := files.ReadFile("assets/" + name)
		if err != nil {
			return err
		}
		if err := fileio.WriteAtomic(filepath.Join(dir, name), data); err != nil {
			return err
		}
	}

	byStatus := map[board.Status][]*board.Card{}
	byThread := map[string][]*mail.Message{}
	for _, c := range s.Cards {
		byStatus[c.Status] = append(byStatus[c.Status], c)
	}
	roles := append([]string{config.User}, s.Roles...)
	msgs := make([]message, 0, len(s.Messages))
	for i := len(s.Messages) - 1; i >= 0; i-- {
		m := s.Messages[i]
		view := message{Message: m}
		for _, role := range roles {
			if m.IsFor(role) {
				view.Inboxes = append(view.Inboxes, role)
			}
		}
		msgs = append(msgs, view)
		byThread[m.Thread] = append(byThread[m.Thread], m)
	}
	for _, c := range s.Cards {
		thread := byThread[c.ID]
		lines, trimmed := patchLines(s.Patches[c.ID])
		view := struct {
			page
			Card    *board.Card
			Thread  []*mail.Message
			Patch   []patchLine
			Trimmed bool
		}{page{c.ID + " " + c.Title, "card", "../", s.Sprint}, c, thread, lines, trimmed}
		if err := render(filepath.Join(dir, "cards", c.ID+".html"), "card", view); err != nil {
			return err
		}
	}
	folders := slices.Clone(s.Cards)
	slices.SortFunc(folders, func(a, b *board.Card) int { return strings.Compare(a.ID, b.ID) })
	if err := render(filepath.Join(dir, "inbox.html"), "inbox", struct {
		page
		Roles    []string
		Cards    []*board.Card
		Messages []message
	}{page{"Inbox", "inbox", "", s.Sprint}, roles, folders, msgs}); err != nil {
		return err
	}
	var columns []column
	for _, st := range board.Columns {
		if len(byStatus[st]) == 0 && (st == board.Blocked || st == board.Split) {
			continue
		}
		columns = append(columns, column{st, byStatus[st]})
	}
	return render(filepath.Join(dir, "index.html"), "board", struct {
		page
		Columns []column
		Cards   int
		Unread  int
	}{
		page:    page{"Board", "board", "", s.Sprint},
		Columns: columns, Cards: len(s.Cards), Unread: unread(s.Messages),
	})
}

func unread(messages []*mail.Message) int {
	n := 0
	for _, m := range messages {
		if m.IsFor(config.User) && !m.IsReadBy(config.User) {
			n++
		}
	}
	return n
}

func render(path, name string, view any) error {
	var buf bytes.Buffer
	if err := templates.ExecuteTemplate(&buf, name, view); err != nil {
		return err
	}
	return fileio.WriteAtomic(path, buf.Bytes())
}

func statusLabel(s board.Status) string {
	switch s {
	case board.Todo:
		return "To do"
	case board.InProgress:
		return "In progress"
	case board.QA:
		return "QA"
	case board.PR:
		return "PR"
	}
	text := string(s)
	if text == "" {
		return ""
	}
	return strings.ToUpper(text[:1]) + text[1:]
}

func patchLines(patch []byte) ([]patchLine, bool) {
	const limit = 192 * 1024
	trimmed := len(patch) > limit
	if trimmed {
		n := limit
		for n > 0 && !utf8.RuneStart(patch[n]) {
			n--
		}
		patch = patch[:n]
	}
	if len(patch) == 0 {
		return nil, trimmed
	}
	var lines []patchLine
	for line := range strings.SplitSeq(strings.TrimSuffix(string(patch), "\n"), "\n") {
		class := ""
		switch {
		case strings.HasPrefix(line, "diff --git "), strings.HasPrefix(line, "@@"):
			class = "hunk"
		case strings.HasPrefix(line, "+"):
			class = "added"
		case strings.HasPrefix(line, "-"):
			class = "removed"
		}
		lines = append(lines, patchLine{class, line})
	}
	return lines, trimmed
}
