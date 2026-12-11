package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDefaultParses(t *testing.T) {
	c, err := Parse(DefaultYAML)
	if err != nil {
		t.Fatalf("default devshop.yaml doesn't parse: %v", err)
	}
	if c.Pi.TurnTimeout != 10*time.Minute {
		t.Errorf("turn_timeout = %v, want 10m", c.Pi.TurnTimeout)
	}
	if got := c.RoleNames(); len(got) != 8 || got[0] != "cto" {
		t.Errorf("RoleNames() = %v, want 8 roles starting with cto", got)
	}
	if p, m := c.ModelFor("sr-dev"); p != "unsloth" || m != "unsloth/Qwen4-35B-A3B-GGUF" {
		t.Errorf("ModelFor(sr-dev) = %s, %s", p, m)
	}
	if _, m := c.ModelFor("cto"); m != c.Pi.Model {
		t.Errorf("ModelFor(cto) = %s, want the default %s", m, c.Pi.Model)
	}
	if c.Rules.CardPrefix != "DS" || c.Rules.MaxReviewFailures != 2 || c.Rules.BaseBranch != "main" {
		t.Errorf("rules = %+v", c.Rules)
	}
}

func TestDefaultsFillGaps(t *testing.T) {
	c, err := Parse([]byte("pi: {model: m}\nroles: {b: {}, a: {}}\nrules: {card_prefix: tk}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if c.Pi.Command != "pi" || c.Pi.Provider != "unsloth" || c.Rules.CardPrefix != "TK" {
		t.Errorf("defaults not applied: %+v", c)
	}
	if got := strings.Join(c.Rules.TurnOrder, ","); got != "a,b" {
		t.Errorf("turn order = %s, want a,b", got)
	}
}

func TestParseRejects(t *testing.T) {
	cases := map[string]string{
		"unknown key":        "pi: {model: m, modle: x}\nroles: {a: {}}\n",
		"no model":           "roles: {a: {}}\n",
		"no roles":           "pi: {model: m}\n",
		"reserved role":      "pi: {model: m}\nroles: {user: {}}\n",
		"bad role name":      "pi: {model: m}\nroles: {Big Boss: {}}\n",
		"unknown turn role":  "pi: {model: m}\nroles: {a: {}}\nrules: {turn_order: [a, b]}\n",
		"duplicate turn":     "pi: {model: m}\nroles: {a: {}}\nrules: {turn_order: [a, a]}\n",
		"bad prefix":         "pi: {model: m}\nroles: {a: {}}\nrules: {card_prefix: D1}\n",
		"timeout as integer": "pi: {model: m, turn_timeout: 600}\nroles: {a: {}}\n",
		"empty file":         "",
	}
	for name, yaml := range cases {
		if _, err := Parse([]byte(yaml)); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

func TestFindRoot(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, FileName), DefaultYAML, 0o644); err != nil {
		t.Fatal(err)
	}
	deep := filepath.Join(root, "workspace", "cards", "DS-001")
	if err := os.MkdirAll(deep, 0o755); err != nil {
		t.Fatal(err)
	}
	noEnv := func(string) string { return "" }

	got, err := FindRoot(deep, noEnv)
	if err != nil || got != root {
		t.Errorf("FindRoot from a subfolder = %q, %v; want %q", got, err, root)
	}

	elsewhere := t.TempDir()
	if _, err := FindRoot(elsewhere, noEnv); !errors.Is(err, ErrNoProject) {
		t.Errorf("FindRoot outside a project: err = %v, want ErrNoProject", err)
	}

	env := func(k string) string {
		if k == "DEVSHOP_HOME" {
			return root
		}
		return ""
	}
	if got, err := FindRoot(elsewhere, env); err != nil || got != root {
		t.Errorf("FindRoot with DEVSHOP_HOME = %q, %v; want %q", got, err, root)
	}
}
