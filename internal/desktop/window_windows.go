package desktop

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"

	webview "github.com/jchv/go-webview2"
	"github.com/jchv/go-webview2/webviewloader"
	"golang.org/x/sys/windows"
)

func runWindow(address string) error {
	if _, err := webviewloader.GetInstalledVersion(); err != nil {
		return err
	}
	dir, err := os.UserCacheDir()
	if err != nil {
		return err
	}
	dir = filepath.Join(dir, "DevShop", "WebView2")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	window := webview.NewWithOptions(webview.WebViewOptions{
		DataPath: dir, AutoFocus: true,
		WindowOptions: webview.WindowOptions{Title: "DevShop Workspace", Width: 1240, Height: 850, Center: true},
	})
	if window == nil {
		return errors.New("WebView2 could not open")
	}
	defer window.Destroy()
	window.Navigate(address)
	window.Run()
	return nil
}

func Browse(address string) error {
	open, _ := windows.UTF16PtrFromString("open")
	link, err := windows.UTF16PtrFromString(address)
	if err != nil {
		return err
	}
	return windows.ShellExecute(0, open, link, nil, nil, windows.SW_SHOWNORMAL)
}
