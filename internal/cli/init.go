package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"DevShopChatBoard/internal/agent"
	"DevShopChatBoard/internal/config"
	"DevShopChatBoard/internal/fileio"
	"DevShopChatBoard/internal/gitx"
	"DevShopChatBoard/internal/mail"
	"DevShopChatBoard/internal/sprint"
)

const initSynopsis = `init --repo <url-or-path> --prompt "..." [--prompt-file FILE]`

// cmdInit starts a sprint: it writes a default devshop.yaml if there is
// none, clones the repo into workspace/, creates the sprint folder and
// mails the prompt to the CTO.
func cmdInit(env Env, args []string) error {
	fs := newFlags(env, "init", initSynopsis)
	repo := fs.String("repo", "", "git URL or local path of the repo to work on")
	prompt := fs.String("prompt", "", "what the team should build this sprint")
	promptFile := fs.String("prompt-file", "", "read the prompt from this file instead")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) > 0 {
		return usagef("init takes no arguments besides its flags; put the prompt in quotes")
	}

	resolve := func(path string) string {
		if filepath.IsAbs(path) {
			return filepath.Clean(path)
		}
		return filepath.Join(env.Dir, path)
	}
	text := *prompt
	if *promptFile != "" {
		data, err := os.ReadFile(resolve(*promptFile))
		if err != nil {
			return err
		}
		text = string(data)
	}
	text = strings.TrimSpace(text)
	if *repo == "" || text == "" {
		return usagef("usage: devshop %s", initSynopsis)
	}

	// Use the project we're in, or start one in the current folder.
	root, err := config.FindRoot(env.Dir, env.Getenv)
	if errors.Is(err, config.ErrNoProject) {
		root, err = filepath.Abs(env.Dir)
	}
	if err != nil {
		return err
	}
	return withProjectLock(root, func() error { return startSprint(env, root, resolve(*repo), *repo, text) })
}

func startSprint(env Env, root, localRepo, repo, text string) error {
	cfgPath := filepath.Join(root, config.FileName)
	if _, err := os.Stat(cfgPath); errors.Is(err, os.ErrNotExist) {
		if err := fileio.WriteAtomic(cfgPath, config.DefaultYAML); err != nil {
			return err
		}
		fmt.Fprintf(env.Stdout, "Wrote %s with the default team and models. Edit it to change them.\n", config.FileName)
	}
	cfg, err := config.Load(root)
	if err != nil {
		return err
	}
	if role, err := actingRole(env, cfg); err != nil {
		return err
	} else if role != config.User {
		return permissionError{"only the user can start a sprint"}
	}
	if cur, err := sprint.Current(root); err == nil {
		return fmt.Errorf("%s is still active; only one sprint runs at a time. End it first with: devshop close", cur.ID)
	} else if !errors.Is(err, sprint.ErrNoActive) {
		return err
	}

	// A local folder is recorded as an absolute path; URLs are kept as given.
	src := repo
	if info, err := os.Stat(localRepo); err == nil && info.IsDir() {
		src = localRepo
	}
	name := gitx.RepoName(src)
	if strings.EqualFold(name, "cards") {
		name = "cards-repo" // workspace/cards holds the card worktrees
	}
	dst := filepath.Join(root, "workspace", name)
	relDst := filepath.ToSlash(filepath.Join("workspace", name))
	switch {
	case gitx.IsRepo(dst):
		fmt.Fprintf(env.Stdout, "Using the existing clone in %s.\n", relDst)
	case exists(dst):
		return fmt.Errorf("%s already exists and is not a git repo; move it away or pick another repo", relDst)
	default:
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		fmt.Fprintf(env.Stdout, "Cloning %s into %s...\n", src, relDst)
		if err := gitx.Clone(src, dst); err != nil {
			return err
		}
	}
	base := cfg.Rules.BaseBranch
	if err := gitx.EnsureBase(dst, base); err != nil {
		return err
	}
	if err := agent.WriteBriefs(root, cfg.RoleNames()); err != nil {
		return err
	}

	s := &sprint.Sprint{Prompt: text, Repo: src, RepoDir: relDst, BaseBranch: base}
	if err := sprint.Create(root, s); err != nil {
		return err
	}

	// The prompt goes to the CTO as the sprint's first mail.
	to := "cto"
	if !cfg.IsRole(to) {
		to = cfg.RoleNames()[0]
	}
	kickoff := &mail.Message{From: config.User, To: []string{to}, Thread: "kickoff", Subject: "Sprint kickoff", Body: text + "\n"}
	if err := (&mail.Store{Dir: s.MailDir()}).Send(kickoff); err != nil {
		return err
	}

	fmt.Fprintf(env.Stdout, "Started %s.\n", s.ID)
	fmt.Fprintf(env.Stdout, "  repo:    %s\n", relDst)
	fmt.Fprintf(env.Stdout, "  prompt:  %s\n", firstLine(text, 70))
	fmt.Fprintf(env.Stdout, "  kickoff: mail %s sent to %s\n", kickoff.ID, to)
	fmt.Fprintln(env.Stdout, "\nNext: devshop status")
	return nil
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// firstLine returns the first line of s, cut to at most n characters.
func firstLine(s string, n int) string {
	line, _, more := strings.Cut(strings.TrimSpace(s), "\n")
	line = strings.TrimSpace(line)
	if r := []rune(line); len(r) > n {
		return string(r[:n-3]) + "..."
	}
	if more {
		return line + " ..."
	}
	return line
}
