// Package gitx runs the git command line.
package gitx

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Run runs git in dir and returns its trimmed stdout. On failure the error
// includes git's stderr.
func Run(dir string, args ...string) (string, error) {
	out, err := run(dir, nil, args...)
	return strings.TrimSpace(string(out)), err
}

type commandError struct {
	message string
	err     error
}

func (e *commandError) Error() string { return e.message }
func (e *commandError) Unwrap() error { return e.err }

func run(dir string, env []string, args ...string) ([]byte, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(cmd.Environ(), env...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return stdout.Bytes(), &commandError{fmt.Sprintf("git %s: %s", strings.Join(args, " "), msg), err}
	}
	return stdout.Bytes(), nil
}

func exited(err error, code int) bool {
	var exit *exec.ExitError
	return errors.As(err, &exit) && exit.ExitCode() == code
}

// Identity sets the author and committer for Git commands run by a role.
func Identity(role string) []string {
	return []string{
		"GIT_AUTHOR_NAME=" + role, "GIT_AUTHOR_EMAIL=" + role + "@devshop.local",
		"GIT_COMMITTER_NAME=" + role, "GIT_COMMITTER_EMAIL=" + role + "@devshop.local",
	}
}

// Clone clones src (a URL or a local path) into dst.
func Clone(src, dst string) error {
	_, err := Run(filepath.Dir(dst), "clone", "--quiet", "--", src, dst)
	return err
}

// IsRepo reports whether dir is the top of a git checkout or worktree.
func IsRepo(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, ".git"))
	return err == nil
}

// HasBranch reports whether the repo in dir has a local branch with this name.
func HasBranch(dir, branch string) bool {
	_, err := Run(dir, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch)
	return err == nil
}

// RepoName picks a folder name for a clone from a URL or path, e.g.
// "https://github.com/acme/shop.git" and "C:\code\shop" both give "shop".
func RepoName(src string) string {
	s := strings.TrimRight(strings.TrimSpace(src), `/\`)
	s = strings.TrimSuffix(s, ".git")
	if i := strings.LastIndexAny(s, `/\:`); i >= 0 {
		s = s[i+1:]
	}
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			b.WriteRune(r)
		default:
			b.WriteRune('-')
		}
	}
	name := strings.Trim(b.String(), ".-")
	if name == "" {
		return "repo"
	}
	return name
}
