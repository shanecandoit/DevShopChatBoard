package cli

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"DevShopChatBoard/internal/config"
	"DevShopChatBoard/internal/desktop"
)

func cmdServe(env Env, args []string) error {
	const synopsis = "serve [--listen HOST:PORT] [--desktop]"
	fs := newFlags(env, "serve", synopsis)
	addr := fs.String("listen", "127.0.0.1:8080", "local address for the REST API and published board")
	window := fs.Bool("desktop", false, "open the interactive workspace in a desktop window or browser")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := wantArgs(pos, 0, synopsis); err != nil {
		return err
	}
	if role := strings.TrimSpace(env.Getenv("DEVSHOP_ROLE")); role != "" && role != config.User {
		return permissionError{"only the user can start the REST server"}
	}
	host, _, err := net.SplitHostPort(*addr)
	if err != nil || !loopbackHost(host) {
		return usagef("--listen must use a loopback address such as 127.0.0.1:8080")
	}
	root, err := config.FindRoot(env.Dir, env.Getenv)
	if errors.Is(err, config.ErrNoProject) {
		root, err = filepath.Abs(env.Dir)
	}
	if err != nil {
		return err
	}
	listener, err := net.Listen("tcp", *addr)
	if err != nil {
		return err
	}
	defer listener.Close()
	if !listener.Addr().(*net.TCPAddr).IP.IsLoopback() {
		return errors.New("the listen address resolved outside loopback")
	}
	env.Dir = root
	ctx, cancel := context.WithCancel(env.Context)
	defer cancel()
	env.Context = ctx
	local := newLocalAPI(env)
	server := &http.Server{
		Handler:           local.handler(),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
	}
	done := make(chan error, 1)
	go func() { done <- server.Serve(listener) }()
	address := "http://" + listener.Addr().String() + "/app/"
	fmt.Fprintf(env.Stdout, "Serving %s (API at /api/v1)\n", address)
	var closed <-chan bool
	if *window {
		result := make(chan bool, 1)
		closed = result
		go func() {
			err := desktop.Native(ctx, address)
			if err != nil && ctx.Err() == nil {
				fmt.Fprintln(env.Stderr, "Opening the workspace in your browser.")
				if browserErr := desktop.Browse(address); browserErr != nil {
					fmt.Fprintf(env.Stderr, "Open %s in a browser (%v)\n", address, browserErr)
				}
			}
			result <- err == nil
		}()
	}
	for {
		select {
		case err := <-done:
			cancel()
			local.jobs.wait()
			return err
		case nativeClosed := <-closed:
			if nativeClosed {
				cancel()
			}
			closed = nil
		case <-ctx.Done():
			err := server.Shutdown(context.Background())
			local.jobs.wait()
			if serveErr := <-done; !errors.Is(serveErr, http.ErrServerClosed) {
				err = errors.Join(err, serveErr)
			}
			return err
		}
	}
}

func loopbackHost(host string) bool {
	return strings.EqualFold(host, "localhost") || net.ParseIP(host).IsLoopback()
}

func localRequest(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.Host)
	if err != nil {
		host = strings.Trim(r.Host, "[]")
	}
	if !loopbackHost(host) || r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		return false
	}
	origin := r.Header.Get("Origin")
	return origin == "" || strings.EqualFold(origin, "http://"+r.Host)
}
