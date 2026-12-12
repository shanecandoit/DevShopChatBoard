package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"DevShopChatBoard/internal/agent"
	"DevShopChatBoard/internal/board"
	"DevShopChatBoard/internal/config"
	"DevShopChatBoard/internal/fileio"
	"DevShopChatBoard/internal/gitx"
	"DevShopChatBoard/internal/mail"
)

const planningThread = "planning"

type planningState struct {
	Draft     string    `yaml:"draft,omitempty"`
	Revised   string    `yaml:"revised,omitempty"`
	Breakdown string    `yaml:"breakdown,omitempty"`
	Tasks     *taskList `yaml:"tasks,omitempty"`
	Complete  bool      `yaml:"complete,omitempty"`
}

type taskList struct {
	Goal  string     `yaml:"goal"`
	Cards []planTask `yaml:"cards"`
}

type planTask struct {
	Key         string   `yaml:"key"`
	Title       string   `yaml:"title"`
	Role        string   `yaml:"role"`
	Type        string   `yaml:"type,omitempty"`
	Priority    int      `yaml:"priority,omitempty"`
	Labels      []string `yaml:"labels,omitempty"`
	DependsOn   []string `yaml:"depends_on,omitempty"`
	Description string   `yaml:"description,omitempty"`
	Acceptance  []string `yaml:"acceptance"`
}

func cmdPlan(p *project, args []string) error {
	fs := newFlags(p.env, "plan", "plan")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := wantArgs(pos, 0, "plan"); err != nil {
		return err
	}
	if p.role != config.User {
		return permissionError{"only the user can start sprint planning"}
	}
	if !p.cfg.IsRole("cto") || !p.cfg.IsRole("sr-dev") {
		return errors.New("planning requires cto and sr-dev in devshop.yaml")
	}
	return p.withTurns(func() error {
		err := p.planSprint()
		if stop := p.env.Context.Err(); stop != nil && errors.Is(err, stop) {
			fmt.Fprintln(p.out(), "Planning paused between turns. Run devshop plan to resume.")
			return nil
		}
		return err
	})
}

func (p *project) planningPath() string { return filepath.Join(p.sprint.Dir, "planning.yaml") }

func (p *project) savePlanning(state *planningState) error {
	data, err := fileio.MarshalYAML(state)
	if err != nil {
		return err
	}
	return fileio.WriteAtomic(p.planningPath(), data)
}

func (p *project) planSprint() error {
	var state planningState
	planPath := filepath.Join(p.sprint.Dir, "plan.md")
	err := fileio.ReadYAML(p.planningPath(), &state)
	if errors.Is(err, os.ErrNotExist) {
		data, readErr := os.ReadFile(planPath)
		if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
			return readErr
		}
		state.Draft = strings.TrimSpace(string(data))
		if state.Draft != "" {
			if err := p.onSprint(func() error { return p.savePlanning(&state) }); err != nil {
				return err
			}
		}
	} else if err != nil {
		return err
	}
	if state.Complete {
		fmt.Fprintf(p.out(), "%s already has a plan and cards.\n", p.sprint.ID)
		return nil
	}
	context := "Sprint request\n" + p.sprint.Prompt
	if state.Draft == "" {
		files, err := p.planningFiles()
		if err != nil {
			return err
		}
		state.Draft, err = p.planningTurn("cto", "plan-draft",
			"Use the repository snapshot to draft plan.md. Cover the goal, scope, implementation, verification, and risks in about 200 words. Return the Markdown draft in the final response.",
			context+"\n\nRepository snapshot\n"+files)
		if err != nil {
			return err
		}
		if err := p.onSprint(func() error { return p.savePlanning(&state) }); err != nil {
			return err
		}
	}
	if state.Revised == "" {
		if err := p.onSprint(func() error { return fileio.WriteAtomic(planPath, []byte(state.Draft+"\n")) }); err != nil {
			return err
		}
		feedback, err := p.reviewPlan(context + "\n\nDraft plan\n" + state.Draft)
		if err != nil {
			return err
		}
		state.Revised, err = p.planningTurn("cto", "plan-revise",
			"Revise the plan using the team feedback. Return the complete revised plan.md in Markdown, including the goal and verification.",
			context+"\n\nTeam feedback\n"+feedback+"\n\nDraft plan\n"+state.Draft)
		if err != nil {
			return err
		}
		if err := p.onSprint(func() error { return p.savePlanning(&state) }); err != nil {
			return err
		}
	}
	if err := p.onSprint(func() error { return fileio.WriteAtomic(planPath, []byte(state.Revised+"\n")) }); err != nil {
		return err
	}
	if state.Breakdown == "" {
		state.Breakdown, err = p.planningTurn("cto", "plan-breakdown",
			"Draft the sprint checklist from the revised plan. Identify independent cards, prerequisite order, suitable owners, and acceptance checks. Return a concise checklist for sr-dev.",
			context+"\n\nRevised plan\n"+state.Revised)
		if err != nil {
			return err
		}
		if err := p.onSprint(func() error { return p.savePlanning(&state) }); err != nil {
			return err
		}
	}
	if state.Tasks == nil {
		state.Tasks, err = p.planTasks(state)
		if err != nil {
			return err
		}
		if err := p.onSprint(func() error { return p.savePlanning(&state) }); err != nil {
			return err
		}
	}
	return p.onSprint(func() error { return p.finishPlanning(&state) })
}

func (p *project) planningTurn(role, task, instructions, context string) (string, error) {
	if err := p.env.Context.Err(); err != nil {
		return "", err
	}
	brief, err := agent.ReadBrief(p.root, role)
	if err != nil {
		return "", err
	}
	prompt, err := agent.RolePrompt(role, brief, instructions, context, p.cfg.Pi.PromptMaxBytes)
	if err != nil {
		return "", err
	}
	result, err := p.runModelTurn(role, task, "", p.repo(), prompt, nil)
	if err != nil {
		return "", fmt.Errorf("%s (%s): %w", task, role, err)
	}
	text := strings.TrimSpace(result.FinalText)
	if strings.Contains(text, "<tool_call>") || strings.Contains(text, "<function=") || strings.Contains(text, "<=tool_use>") {
		return "", fmt.Errorf("%s (%s) returned tool markup in place of the planning text", task, role)
	}
	return text, nil
}

func (p *project) reviewPlan(context string) (string, error) {
	msgs, err := p.mail.List()
	if err != nil {
		return "", err
	}
	comments := map[string]string{}
	for _, m := range msgs {
		if m.Thread == planningThread && m.WorkflowEvent == "planning-comment/"+m.From {
			comments[m.From] = m.Body
		}
	}
	var feedback strings.Builder
	for _, role := range p.cfg.RoleNames() {
		if role == "cto" {
			continue
		}
		note := comments[role]
		if note == "" {
			note, err = p.planningTurn(role, "plan-feedback",
				"Review the CTO's draft from your role's perspective. Return a short planning comment for the CTO, with at most three specific checks or changes.",
				context)
			if err != nil {
				return "", err
			}
			m := &mail.Message{Thread: planningThread, WorkflowEvent: "planning-comment/" + role,
				From: role, To: []string{"cto"}, Cc: []string{config.User},
				Subject: "Sprint plan feedback from " + role, Body: note + "\n"}
			if err := p.onSprint(func() error { return p.mail.Send(m) }); err != nil {
				return "", err
			}
		}
		fmt.Fprintf(&feedback, "\n%s\n%s\n", role, note)
	}
	return feedback.String(), nil
}

func (p *project) planningFiles() (string, error) {
	files, err := gitx.Run(p.repo(), "ls-files")
	if err != nil {
		return "", err
	}
	root, err := os.OpenRoot(p.repo())
	if err != nil {
		return "", err
	}
	defer root.Close()
	var snapshot strings.Builder
	for _, name := range []string{"README.md", "package.json", "go.mod", "pyproject.toml", "Cargo.toml"} {
		f, err := root.Open(name)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		data, readErr := io.ReadAll(io.LimitReader(f, 1024))
		closeErr := f.Close()
		if err := errors.Join(readErr, closeErr); err != nil {
			return "", err
		}
		fmt.Fprintf(&snapshot, "\n%s\n%s\n", name, data)
	}
	fmt.Fprintf(&snapshot, "\nTracked paths\n%s\n", files)
	return snapshot.String(), nil
}

func (p *project) planTasks(state planningState) (*taskList, error) {
	instructions := "Turn the CTO checklist into cards. Return only one YAML document. Use the tracked paths for existing file names. Choose owners from the configured roles and list prerequisites before the cards that depend on them.\n\n" +
		"goal: a one-line sprint goal\ncards:\n  - key: short-lowercase-key\n    title: a card title\n    role: jr-dev\n    type: feature\n    priority: 3\n    labels: []\n    depends_on: []\n    description: what to build\n    acceptance: [a verifiable outcome]\n"
	cards, err := p.cards.List()
	if err != nil {
		return nil, err
	}
	files, err := p.planningFiles()
	if err != nil {
		return nil, err
	}
	var context strings.Builder
	fmt.Fprintf(&context, "Sprint request\n%s\n\nConfigured roles\n%s\n\nExisting cards\n", p.sprint.Prompt, strings.Join(p.cfg.RoleNames(), ", "))
	for _, c := range cards {
		fmt.Fprintf(&context, "%s %s\n", c.ID, c.Title)
	}
	fmt.Fprintf(&context, "\nCTO checklist\n%s\n\nRevised plan\n%s\n\nRepository snapshot\n%s", state.Breakdown, state.Revised, files)
	text, err := p.planningTurn("sr-dev", "plan-cards", instructions, context.String())
	if err != nil {
		return nil, err
	}
	var tasks taskList
	if err := decodeTasks(text, &tasks); err != nil {
		return nil, fmt.Errorf("sr-dev returned invalid card YAML: %w", err)
	}
	if err := p.validateTasks(&tasks); err != nil {
		return nil, err
	}
	return &tasks, nil
}

func decodeTasks(text string, tasks *taskList) error {
	err := fileio.DecodeYAML([]byte(text), tasks)
	if err == nil {
		return nil
	}
	if _, fenced, ok := strings.Cut(text, "```yaml"); ok {
		text, _, _ = strings.Cut(fenced, "```")
	} else if strings.HasPrefix(text, "```") && strings.HasSuffix(text, "```") {
		_, text, _ = strings.Cut(text, "\n")
		text = strings.TrimSuffix(text, "```")
	} else {
		return err
	}
	*tasks = taskList{}
	return fileio.DecodeYAML([]byte(strings.TrimSpace(text)), tasks)
}

var taskKeyPattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

func (p *project) validateTasks(tasks *taskList) error {
	tasks.Goal = strings.TrimSpace(tasks.Goal)
	if tasks.Goal == "" || len(tasks.Cards) == 0 {
		return errors.New("the card plan needs a goal and at least one card")
	}
	keys := map[string]bool{}
	for i := range tasks.Cards {
		task := &tasks.Cards[i]
		if !taskKeyPattern.MatchString(task.Key) || keys[task.Key] {
			return fmt.Errorf("planned card %d needs a unique lowercase key", i+1)
		}
		if !p.cfg.IsRole(task.Role) {
			return fmt.Errorf("planned card %s has unknown owner %q", task.Key, task.Role)
		}
		if task.Type == "" {
			task.Type = "feature"
		}
		if task.Priority == 0 {
			task.Priority = board.DefaultPriority
		}
		if err := task.card().Validate(); err != nil {
			return fmt.Errorf("planned card %s: %w", task.Key, err)
		}
		if len(task.Acceptance) == 0 {
			return fmt.Errorf("planned card %s needs acceptance criteria", task.Key)
		}
		for _, item := range task.Acceptance {
			if strings.TrimSpace(item) == "" {
				return fmt.Errorf("planned card %s has an empty acceptance criterion", task.Key)
			}
		}
		for _, key := range task.DependsOn {
			if !keys[key] {
				return fmt.Errorf("planned card %s depends on %q, which must appear earlier", task.Key, key)
			}
		}
		keys[task.Key] = true
	}
	return nil
}

func (t planTask) card() *board.Card {
	return &board.Card{Title: strings.TrimSpace(t.Title), Assignee: t.Role, Type: t.Type,
		Priority: t.Priority, Status: board.Todo, Labels: t.Labels, Description: t.Description,
		Acceptance: t.Acceptance, PlanKey: t.Key}
}

func (p *project) finishPlanning(state *planningState) error {
	if err := p.validateTasks(state.Tasks); err != nil {
		return err
	}
	if err := p.allocateCardIDs(); err != nil {
		return err
	}
	cards, err := p.cards.List()
	if err != nil {
		return err
	}
	ids := map[string]string{}
	for _, c := range cards {
		if c.PlanKey != "" {
			ids[c.PlanKey] = c.ID
		}
	}
	for _, task := range state.Tasks.Cards {
		if ids[task.Key] != "" {
			continue
		}
		c := task.card()
		for _, key := range task.DependsOn {
			c.DependsOn = append(c.DependsOn, ids[key])
		}
		c.Log(board.Event{By: "sr-dev", Event: "created", Note: "Added from the sprint plan"})
		if err := p.cards.Create(c); err != nil {
			return err
		}
		ids[task.Key] = c.ID
		fmt.Fprintf(p.out(), "Created %s: %s\n", c.ID, c.Title)
	}
	p.sprint.Goal = state.Tasks.Goal
	if err := p.sprint.Save(); err != nil {
		return err
	}
	msgs, err := p.mail.List()
	if err != nil {
		return err
	}
	for _, m := range msgs {
		if m.Thread == "kickoff" || (m.Thread == planningThread && strings.HasPrefix(m.WorkflowEvent, "planning-comment/")) {
			if err := p.markRead(m, "cto"); err != nil {
				return err
			}
		}
	}
	if err := p.refreshSprint(); err != nil {
		return err
	}
	state.Complete = true
	if err := p.savePlanning(state); err != nil {
		return err
	}
	fmt.Fprintf(p.out(), "Planned %s and published its checklist.\n", p.sprint.ID)
	return nil
}
