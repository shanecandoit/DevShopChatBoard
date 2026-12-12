//go:build !windows

package desktop

import (
	"errors"
	"os/exec"
	"runtime"
)

func runWindow(string) error { return errors.New("native WebView2 is available on Windows") }

func Browse(address string) error {
	name := "xdg-open"
	if runtime.GOOS == "darwin" {
		name = "open"
	}
	return exec.Command(name, address).Run()
}
