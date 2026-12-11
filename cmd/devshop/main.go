// Command devshop runs a dev shop of AI agents through a sprint: a plan,
// a kanban board of cards, mail between the agents, and branches to merge.
package main

import (
	"fmt"
	"os"

	"DevShopChatBoard/internal/cli"
)

func main() {
	dir, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(os.Stderr, "devshop:", err)
		os.Exit(1)
	}
	os.Exit(cli.Run(os.Args[1:], cli.Env{
		Stdout: os.Stdout,
		Stderr: os.Stderr,
		Stdin:  os.Stdin,
		Dir:    dir,
		Getenv: os.Getenv,
	}))
}
