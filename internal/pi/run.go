// Package pi runs Pi in JSON mode and summarizes the resulting event log.
package pi

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// Request contains the inputs to one stateless Pi invocation.
type Request struct {
	Command, Dir, Provider, Model, Prompt string
	Tools, Env                            []string
	Timeout                               time.Duration
	ProbeMarker                           string
}

// Run writes Pi's raw stdout to log, then parses the saved JSONL.
func Run(req Request, log *os.File) (Summary, error) {
	ctx, cancel := context.WithTimeout(context.Background(), req.Timeout)
	defer cancel()
	args := []string{"--mode", "json", "--no-session", "--provider", req.Provider, "--model", req.Model}
	if len(req.Tools) == 0 {
		args = append(args, "--no-tools")
	} else {
		args = append(args, "--tools", strings.Join(req.Tools, ","))
	}
	if req.ProbeMarker != "" {
		args = append(args, "--offline", "--no-extensions", "--no-skills", "--no-prompt-templates", "--no-context-files")
	}
	// Pipe the prompt to avoid command-line length limits on Windows.
	args = append(args, "--", "Follow the instructions above.")
	cmd, err := command(ctx, req.Command, args...)
	if err != nil {
		return Summary{}, err
	}
	cmd.Dir = req.Dir
	cmd.Env = append(cmd.Environ(), req.Env...)
	cmd.Stdin = strings.NewReader(req.Prompt + "\n\n")
	cmd.Stdout = log
	var stderr limitedText
	cmd.Stderr = &stderr
	cmd.WaitDelay = 3 * time.Second
	start := time.Now()
	runErr := runProcess(cmd)
	elapsed := time.Since(start)
	if _, err := log.Seek(0, io.SeekStart); err != nil {
		return Summary{}, errors.Join(runErr, err)
	}
	summary, err := summarize(log, req.ProbeMarker)
	summary.Elapsed = elapsed
	if ctx.Err() != nil {
		return summary, fmt.Errorf("pi timed out after %s", req.Timeout)
	}
	if err != nil {
		return summary, errors.Join(runErr, err)
	}
	if summary.modelError != "" {
		return summary, fmt.Errorf("pi: %s", summary.modelError)
	}
	if runErr != nil {
		if detail := strings.TrimSpace(string(stderr)); detail != "" {
			return summary, fmt.Errorf("pi: %w: %s", runErr, detail)
		}
		return summary, fmt.Errorf("pi: %w", runErr)
	}
	if req.ProbeMarker != "" && !summary.ProbePassed {
		return summary, errors.New("model did not complete the read probe")
	}
	if !summary.ended {
		return summary, errors.New("pi ended without a complete agent_end event")
	}
	if summary.stopReason == "toolUse" {
		return summary, errors.New("pi stopped on a tool call before returning a final reply")
	}
	if summary.FinalText == "" {
		return summary, errors.New("pi returned no final text; check the turn log for thinking-only output or failed tool calls")
	}
	if summary.ToolCalls > 0 && summary.ToolErrors == summary.ToolCalls {
		return summary, errors.New("all tool calls failed; check the turn log for tool errors")
	}
	return summary, nil
}

// CheckCommand runs an executable's version check with the same launcher.
func CheckCommand(dir, name string, arg string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd, err := command(ctx, name, arg)
	if err != nil {
		return "", err
	}
	cmd.Dir = dir
	var out limitedText
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := runProcess(cmd); err != nil {
		return "", fmt.Errorf("%s %s: %w (%s)", name, arg, err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

func command(ctx context.Context, name string, args ...string) (*exec.Cmd, error) {
	if !filepath.IsAbs(name) && strings.ContainsAny(name, "/\\") {
		return nil, fmt.Errorf("use a command on PATH or an absolute executable path for %q", name)
	}
	path, err := exec.LookPath(name)
	if err != nil {
		return nil, err
	}
	ext := strings.ToLower(filepath.Ext(path))
	if runtime.GOOS == "windows" && (ext == ".cmd" || ext == ".bat") {
		// npm installs a POSIX launcher alongside pi.cmd. Use Git Bash
		// so role prompts and arguments never go through cmd.exe quoting.
		shim := strings.TrimSuffix(path, filepath.Ext(path))
		if _, err := os.Stat(shim); err != nil {
			return nil, fmt.Errorf("no Bash launcher next to %s; configure pi.command to point to a native executable", path)
		}
		bash, err := exec.LookPath("bash")
		if err != nil {
			return nil, fmt.Errorf("Git Bash is needed to run %s: %w", shim, err)
		}
		path, args = bash, append([]string{"-c", `exec "$@"`, "devshop-pi", filepath.ToSlash(shim)}, args...)
	}
	return exec.CommandContext(ctx, path, args...), nil
}

type limitedText []byte

func (b *limitedText) Write(p []byte) (int, error) {
	const limit = 8192
	*b = append(*b, p[:min(len(p), limit-len(*b))]...)
	return len(p), nil
}
