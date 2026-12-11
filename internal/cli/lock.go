package cli

import (
	"errors"
	"os"
	"path/filepath"

	"DevShopChatBoard/internal/sprint"
	"github.com/gofrs/flock"
)

func withProjectLock(root string, fn func() error) (err error) {
	dir := sprint.Root(root)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	lock := flock.New(filepath.Join(dir, ".lock"))
	if err := lock.Lock(); err != nil {
		return err
	}
	defer func() { err = errors.Join(err, lock.Unlock()) }()
	return fn()
}
