// Package config loads devshop.yaml, the settings for one devshop project.
package config

import (
	_ "embed"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"DevShopChatBoard/internal/fileio"
)

// FileName is the settings file. The folder that holds it is the project root.
const FileName = "devshop.yaml"

// Names that appear in mail and card history but can never be roles.
const (
	User = "user" // the person running devshop
	Team = "team" // everyone, as a mail recipient
)

// DefaultYAML is the devshop.yaml that init writes when there is none.
//
//go:embed default.yaml
var DefaultYAML []byte

// ErrNoProject means no devshop.yaml was found.
var ErrNoProject = errors.New("not in a devshop project: no devshop.yaml in this folder or any folder above it (devshop init starts one)")

// Config is the parsed devshop.yaml.
type Config struct {
	Pi    Pi              `yaml:"pi"`
	Rules Rules           `yaml:"rules"`
	Roles map[string]Role `yaml:"roles"`
}

// Pi says how to run pi, the agent that does each turn.
type Pi struct {
	Command        string        `yaml:"command"`
	Provider       string        `yaml:"provider"`
	Model          string        `yaml:"model"`
	TurnTimeout    time.Duration `yaml:"turn_timeout"`
	PromptMaxBytes int           `yaml:"prompt_max_bytes"`
}

// Rules are the sprint's workflow settings.
type Rules struct {
	MaxReviewFailures int      `yaml:"max_review_failures"`
	BaseBranch        string   `yaml:"base_branch"`
	CardPrefix        string   `yaml:"card_prefix"`
	TurnOrder         []string `yaml:"turn_order"`
}

// Role is one agent on the team.
type Role struct {
	Provider string   `yaml:"provider,omitempty"`
	Model    string   `yaml:"model,omitempty"`
	Tools    []string `yaml:"tools"`
}

var (
	roleNameRE   = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)
	cardPrefixRE = regexp.MustCompile(`^[A-Z]+$`)
)

// Parse reads devshop.yaml content, fills in defaults and checks it.
func Parse(data []byte) (*Config, error) {
	var c Config
	if err := fileio.DecodeYAML(data, &c); err != nil {
		return nil, err
	}
	c.applyDefaults()
	if err := c.validate(); err != nil {
		return nil, err
	}
	return &c, nil
}

// Load reads devshop.yaml from the project root.
func Load(root string) (*Config, error) {
	path := filepath.Join(root, FileName)
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	c, err := Parse(data)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}

func (c *Config) applyDefaults() {
	if c.Pi.Command == "" {
		c.Pi.Command = "pi"
	}
	if c.Pi.Provider == "" {
		c.Pi.Provider = "unsloth"
	}
	if c.Pi.TurnTimeout == 0 {
		c.Pi.TurnTimeout = 10 * time.Minute
	}
	if c.Pi.PromptMaxBytes == 0 {
		c.Pi.PromptMaxBytes = 16000
	}
	if c.Rules.MaxReviewFailures == 0 {
		c.Rules.MaxReviewFailures = 2
	}
	if c.Rules.BaseBranch == "" {
		c.Rules.BaseBranch = "main"
	}
	c.Rules.CardPrefix = strings.ToUpper(strings.TrimSpace(c.Rules.CardPrefix))
	if c.Rules.CardPrefix == "" {
		c.Rules.CardPrefix = "DS"
	}
	if len(c.Rules.TurnOrder) == 0 {
		for name := range c.Roles {
			c.Rules.TurnOrder = append(c.Rules.TurnOrder, name)
		}
		sort.Strings(c.Rules.TurnOrder)
	}
}

func (c *Config) validate() error {
	var problems []string
	add := func(format string, a ...any) { problems = append(problems, fmt.Sprintf(format, a...)) }

	if strings.TrimSpace(c.Pi.Model) == "" {
		add("pi.model is required")
	}
	if c.Pi.TurnTimeout < 0 {
		add("pi.turn_timeout must be positive")
	}
	if c.Pi.PromptMaxBytes < 2048 {
		add("pi.prompt_max_bytes must be at least 2048")
	}
	if c.Rules.MaxReviewFailures < 1 {
		add("rules.max_review_failures must be at least 1")
	}
	if !cardPrefixRE.MatchString(c.Rules.CardPrefix) {
		add("rules.card_prefix must be letters only, not %q", c.Rules.CardPrefix)
	}
	if len(c.Roles) == 0 {
		add("roles: at least one role is required")
	}
	names := make([]string, 0, len(c.Roles))
	for name := range c.Roles {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		switch {
		case name == User || name == Team:
			add("roles: %q is reserved and can't be a role", name)
		case !roleNameRE.MatchString(name):
			add("roles: %q must use lowercase letters, digits and dashes", name)
		}
	}
	seen := map[string]bool{}
	for _, name := range c.Rules.TurnOrder {
		if _, ok := c.Roles[name]; !ok {
			add("rules.turn_order: %q is not one of the roles", name)
		}
		if seen[name] {
			add("rules.turn_order: %q is listed twice", name)
		}
		seen[name] = true
	}
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "; "))
	}
	return nil
}

// IsRole reports whether name is one of the configured roles.
func (c *Config) IsRole(name string) bool {
	_, ok := c.Roles[name]
	return ok
}

// RoleNames lists the roles in turn order, then any roles left out of it.
func (c *Config) RoleNames() []string {
	names := slices.Clone(c.Rules.TurnOrder)
	var rest []string
	for name := range c.Roles {
		if !slices.Contains(names, name) {
			rest = append(rest, name)
		}
	}
	sort.Strings(rest)
	return append(names, rest...)
}

// ModelFor returns the provider and model a role runs on.
func (c *Config) ModelFor(role string) (provider, model string) {
	provider, model = c.Pi.Provider, c.Pi.Model
	if r, ok := c.Roles[role]; ok {
		if r.Provider != "" {
			provider = r.Provider
		}
		if r.Model != "" {
			model = r.Model
		}
	}
	return provider, model
}

// FindRoot returns the project root. DEVSHOP_HOME wins if it is set;
// otherwise it is the nearest folder at or above start that holds
// devshop.yaml. Agents run inside workspace/cards/<ID>, so walking up
// finds the project from there too.
func FindRoot(start string, getenv func(string) string) (string, error) {
	if home := strings.TrimSpace(getenv("DEVSHOP_HOME")); home != "" {
		if !filepath.IsAbs(home) {
			home = filepath.Join(start, home)
		}
		home = filepath.Clean(home)
		if !isFile(filepath.Join(home, FileName)) {
			return "", fmt.Errorf("DEVSHOP_HOME is %s, but there is no %s there", home, FileName)
		}
		return home, nil
	}
	dir, err := filepath.Abs(start)
	if err != nil {
		return "", err
	}
	for {
		if isFile(filepath.Join(dir, FileName)) {
			return dir, nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", ErrNoProject
		}
		dir = parent
	}
}

func isFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular()
}
