// Package desktop opens the local workspace in a native window or browser.
package desktop

import (
	"context"
	"errors"
	"net"
	"net/url"
	"os"
	"os/exec"
	"runtime"
)

const ChildCommand = "__desktop-window"

// Native runs the native window in a separate process so a WebView startup
// failure leaves the loopback server available for the browser.
func Native(ctx context.Context, address string) error {
	if runtime.GOOS != "windows" {
		return errors.New("native WebView2 is available on Windows")
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	return exec.CommandContext(ctx, exe, ChildCommand, address).Run()
}

func RunWindow(address string) error {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "http" || !net.ParseIP(u.Hostname()).IsLoopback() ||
		u.Path != "/app/" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("the desktop window needs a local DevShop workspace URL")
	}
	return runWindow(address)
}
