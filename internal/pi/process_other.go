//go:build !unix && !windows

package pi

import "os/exec"

func runProcess(cmd *exec.Cmd) error { return cmd.Run() }
