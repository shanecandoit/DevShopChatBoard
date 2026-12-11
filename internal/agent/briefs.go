// Package agent builds the context for a DevShop turn.
package agent

import (
	"embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"DevShopChatBoard/internal/fileio"
)

//go:embed roles/*.md
var briefs embed.FS

// WriteBriefs installs role briefs during init and preserves local edits.
func WriteBriefs(root string, roles []string) error {
	dir := filepath.Join(root, "roles")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for _, role := range roles {
		name := role + ".md"
		path := filepath.Join(dir, name)
		if _, err := os.Stat(path); err == nil {
			continue
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := fileio.CreateNew(path, defaultBrief(role)); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
	}
	return nil
}

// ReadBrief loads a project's role brief. Older projects can use the embedded
// default without starting a new sprint.
func ReadBrief(root, role string) ([]byte, error) {
	data, err := os.ReadFile(filepath.Join(root, "roles", role+".md"))
	if errors.Is(err, os.ErrNotExist) {
		return defaultBrief(role), nil
	}
	return data, err
}

func defaultBrief(role string) []byte {
	data, err := briefs.ReadFile("roles/" + role + ".md")
	if err != nil {
		return fmt.Appendf(nil, "# %s\n\nWork on the assigned card, follow its acceptance criteria, and record the outcome on the card thread.\n", role)
	}
	return data
}
