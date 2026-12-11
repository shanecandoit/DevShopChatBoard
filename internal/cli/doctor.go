package cli

import (
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"DevShopChatBoard/internal/pi"
)

type modelTarget struct{ provider, model string }

func cmdDoctor(p *project, args []string) error {
	const synopsis = "doctor [--switch] [--timeout DURATION]"
	fs := newFlags(p.env, "doctor", synopsis)
	switchModels := fs.Bool("switch", false, "measure warm and alternating Unsloth model requests")
	timeout := fs.Duration("timeout", min(p.cfg.Pi.TurnTimeout, 90*time.Second), "maximum time per model probe")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := wantArgs(pos, 0, synopsis); err != nil {
		return err
	}
	if *timeout <= 0 {
		return usagef("--timeout must be positive")
	}
	var problems []error
	var piOK bool
	for _, tool := range []struct {
		label string
		names []string
	}{
		{"git", []string{"git"}},
		{"node", []string{"node"}},
		{"python", []string{"python3", "python"}},
		{"pi", []string{p.cfg.Pi.Command}},
	} {
		var version string
		var err error
		for _, name := range tool.names {
			version, err = pi.CheckCommand(p.root, name, "--version")
			if err == nil {
				break
			}
		}
		if err != nil {
			problems = append(problems, fmt.Errorf("%s: %w", tool.label, err))
			continue
		}
		fmt.Fprintf(p.out(), "%s %s\n", tool.label, version)
		piOK = piOK || tool.label == "pi"
	}
	if !piOK {
		return errors.Join(problems...)
	}
	dir, err := os.MkdirTemp("", "devshop-doctor-*")
	if err != nil {
		return errors.Join(append(problems, err)...)
	}
	defer os.RemoveAll(dir)

	targets := []modelTarget{{p.cfg.Pi.Provider, p.cfg.Pi.Model}}
	for _, role := range p.cfg.RoleNames() {
		provider, model := p.cfg.ModelFor(role)
		target := modelTarget{provider, model}
		if !slices.Contains(targets, target) {
			targets = append(targets, target)
		}
	}
	var unsloth []modelTarget
	for _, target := range targets {
		if err := p.probe(dir, target, *timeout, "tool call"); err != nil {
			problems = append(problems, err)
		} else if target.provider == "unsloth" {
			unsloth = append(unsloth, target)
		}
	}
	if *switchModels {
		if len(unsloth) < 2 {
			problems = append(problems, errors.New("switch timing needs two working models configured with the unsloth provider"))
		} else if err := p.measureSwitches(dir, unsloth, *timeout); err != nil {
			problems = append(problems, err)
		}
	}
	return errors.Join(problems...)
}

func (p *project) probe(dir string, target modelTarget, timeout time.Duration, label string) error {
	marker := rand.Text()
	if err := os.WriteFile(filepath.Join(dir, "probe.txt"), []byte(marker+"\n"), 0o600); err != nil {
		return err
	}
	log, err := os.CreateTemp(dir, "probe-*.jsonl")
	if err != nil {
		return err
	}
	defer log.Close()
	name := target.provider + "/" + target.model
	fmt.Fprintf(p.out(), "Checking %s (%s)\n", name, label)
	s, err := pi.Run(pi.Request{
		Command: p.cfg.Pi.Command, Dir: dir, Provider: target.provider, Model: target.model, Tools: []string{"read"},
		Prompt:  "Use the read tool to read probe.txt in the current directory, then reply with its contents.",
		Timeout: timeout, ProbeMarker: marker,
	}, log)
	if err != nil {
		return fmt.Errorf("%s (%s): %w", name, label, err)
	}
	fmt.Fprintf(p.out(), "%s (%s) passed in %s\n", name, label, s.Elapsed.Round(time.Millisecond))
	return nil
}

func (p *project) measureSwitches(dir string, models []modelTarget, timeout time.Duration) error {
	first := models[0]
	fmt.Fprintln(p.out(), "Timings include Pi startup, model loading and the read probe.")
	if err := p.probe(dir, first, timeout, "baseline load"); err != nil {
		return err
	}
	if err := p.probe(dir, first, timeout, "warm baseline"); err != nil {
		return err
	}
	for _, target := range models[1:] {
		for _, check := range []struct {
			model modelTarget
			label string
		}{{target, "switch from " + first.model}, {target, "warm"}, {first, "switch back from " + target.model}} {
			if err := p.probe(dir, check.model, timeout, check.label); err != nil {
				return err
			}
		}
	}
	return nil
}
