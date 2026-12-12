// Command devshop runs a dev shop of AI agents through a sprint: a plan,
// a kanban board of cards, mail between the agents, and branches to merge.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"

	"DevShopChatBoard/internal/cli"
)

func main() {
	dir, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(os.Stderr, "devshop:", err)
		os.Exit(1)
	}
	ctx, stop := context.Background(), func() {}
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "step", "run", "plan", "turn", "serve":
			ctx, stop = signal.NotifyContext(ctx, os.Interrupt)
		}
	}
	code := cli.Run(os.Args[1:], cli.Env{
		Context: ctx,
		Stdout:  os.Stdout,
		Stderr:  os.Stderr,
		Stdin:   os.Stdin,
		Dir:     dir,
		Getenv:  os.Getenv,
	})
	stop()
	os.Exit(code)
}
