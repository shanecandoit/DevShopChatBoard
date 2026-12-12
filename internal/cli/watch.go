package cli

import (
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"DevShopChatBoard/internal/config"
	"github.com/fsnotify/fsnotify"
)

var sprintFolder = regexp.MustCompile(`^sprint-\d+$`)

func (a api) watchEvents(w http.ResponseWriter, r *http.Request) {
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		apiFailure(w, http.StatusInternalServerError, err)
		return
	}
	defer watcher.Close()
	if err := watchSprintFiles(watcher, a.env.Dir); err != nil {
		apiFailure(w, http.StatusInternalServerError, err)
		return
	}
	openEventStream(w)
	if err := writeEvent(w, "ready", 0, struct{}{}); err != nil {
		return
	}
	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()
	var debounce *time.Timer
	defer func() {
		if debounce != nil {
			debounce.Stop()
		}
	}()
	var due <-chan time.Time
	for {
		select {
		case <-r.Context().Done():
			return
		case <-a.env.Context.Done():
			return
		case event, ok := <-watcher.Events:
			if !ok {
				return
			}
			if !sprintFileEvent(a.env.Dir, event) {
				continue
			}
			if debounce == nil {
				debounce = time.NewTimer(120 * time.Millisecond)
			} else {
				debounce.Reset(120 * time.Millisecond)
			}
			due = debounce.C
		case <-due:
			due = nil
			if err := watchSprintFiles(watcher, a.env.Dir); err != nil {
				_ = writeEvent(w, "watch-error", 0, err.Error())
				return
			}
			if err := writeEvent(w, "change", 0, struct{}{}); err != nil {
				return
			}
		case err, ok := <-watcher.Errors:
			if ok {
				_ = writeEvent(w, "watch-error", 0, err.Error())
			}
			return
		case <-heartbeat.C:
			if err := eventHeartbeat(w); err != nil {
				return
			}
		}
	}
}

func watchSprintFiles(watcher *fsnotify.Watcher, root string) error {
	if err := watcher.Add(root); err != nil {
		return err
	}
	dir := filepath.Join(root, "sprints")
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := watcher.Add(dir); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for _, entry := range entries {
		if !entry.IsDir() || !sprintFolder.MatchString(entry.Name()) {
			continue
		}
		sprint := filepath.Join(dir, entry.Name())
		for _, child := range []string{"", "cards", "mail", "prs"} {
			if err := watcher.Add(filepath.Join(sprint, child)); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
	}
	return nil
}

func sprintFileEvent(root string, event fsnotify.Event) bool {
	if event.Op&(fsnotify.Create|fsnotify.Write|fsnotify.Rename|fsnotify.Remove) == 0 {
		return false
	}
	rel, err := filepath.Rel(root, event.Name)
	if err != nil {
		return false
	}
	parts := strings.Split(filepath.ToSlash(rel), "/")
	if len(parts) == 1 {
		return parts[0] == config.FileName || parts[0] == "sprints"
	}
	if parts[0] != "sprints" || !sprintFolder.MatchString(parts[1]) {
		return false
	}
	switch len(parts) {
	case 2:
		return true
	case 3:
		switch parts[2] {
		case "cards", "mail", "prs", "sprint.yaml", "plan.md", "todo.md":
			return true
		}
	case 4:
		ext := filepath.Ext(parts[3])
		return (parts[2] == "cards" || parts[2] == "mail") && ext == ".yaml" ||
			parts[2] == "prs" && (ext == ".md" || ext == ".patch")
	}
	return false
}
