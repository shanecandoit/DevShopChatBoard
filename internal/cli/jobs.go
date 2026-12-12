package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"DevShopChatBoard/internal/config"
	"DevShopChatBoard/internal/pi"
)

type jobSpec struct {
	Action string `json:"action"`
	Role   string `json:"role,omitempty"`
	Card   string `json:"card,omitempty"`
	Rounds int    `json:"rounds,omitempty"`
}

type jobStatus struct {
	jobSpec
	ID         string     `json:"id"`
	State      string     `json:"state"`
	StartedAt  time.Time  `json:"started_at"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
	Error      string     `json:"error,omitempty"`
	CanControl bool       `json:"can_control"`
}

type jobEvent struct {
	ID   int    `json:"id"`
	Kind string `json:"kind"`
	Text string `json:"text,omitempty"`
}

type job struct {
	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}

	mu      sync.Mutex
	status  jobStatus
	control chan pi.Control
	notify  chan struct{}
	events  []jobEvent
	nextID  int
	stopped bool
}

type jobManager struct {
	mu     sync.Mutex
	jobs   map[string]*job
	order  []string
	seq    int
	active *job
}

func (m *jobManager) start(ctx context.Context, spec jobSpec, work func(*job) error) (*job, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.active != nil {
		return nil, errTurnBusy
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	m.seq++
	id := "job-" + strconv.Itoa(m.seq)
	j := &job{ctx: ctx, cancel: cancel, done: make(chan struct{}), notify: make(chan struct{}),
		status: jobStatus{jobSpec: spec, ID: id, State: "running", StartedAt: time.Now().UTC()}}
	m.active, m.jobs[id] = j, j
	m.order = append(m.order, id)
	const keep = 16
	if len(m.order) > keep {
		delete(m.jobs, m.order[0])
		m.order = m.order[1:]
	}
	go func() {
		err := work(j)
		j.finish(err)
		cancel()
		m.mu.Lock()
		m.active = nil
		close(j.done)
		m.mu.Unlock()
	}()
	return j, nil
}

func (m *jobManager) get(id string) *job {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.jobs[id]
}

func (m *jobManager) list() []jobStatus {
	m.mu.Lock()
	defer m.mu.Unlock()
	list := make([]jobStatus, 0, len(m.order))
	for i := len(m.order) - 1; i >= 0; i-- {
		list = append(list, m.jobs[m.order[i]].current())
	}
	return list
}

func (m *jobManager) wait() {
	m.mu.Lock()
	active := m.active
	m.mu.Unlock()
	if active != nil {
		<-active.done
	}
}

func (j *job) finish(err error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	now := time.Now().UTC()
	j.status.FinishedAt = &now
	switch {
	case j.stopped, errors.Is(err, pi.ErrStopped), j.ctx.Err() != nil:
		j.status.State = "stopped"
	case err != nil:
		j.status.State, j.status.Error = "failed", err.Error()
	default:
		j.status.State = "completed"
	}
	j.addLocked("state", j.status.State)
}

func (j *job) current() jobStatus {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.status
}

func (j *job) add(kind, text string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.addLocked(kind, text)
}

func (j *job) addLocked(kind, text string) {
	const maxText = 4 * 1024
	if len(text) > maxText {
		stop := maxText
		for stop > 0 && !utf8.RuneStart(text[stop]) {
			stop--
		}
		text = text[:stop] + " …"
	}
	j.nextID++
	j.events = append(j.events, jobEvent{j.nextID, kind, text})
	const maxEvents = 384
	if len(j.events) > maxEvents {
		j.events = append(j.events[:0], j.events[len(j.events)-maxEvents:]...)
	}
	close(j.notify)
	j.notify = make(chan struct{})
}

func (j *job) since(id int) ([]jobEvent, <-chan struct{}, bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	i := 0
	for i < len(j.events) && j.events[i].ID <= id {
		i++
	}
	return append([]jobEvent(nil), j.events[i:]...), j.notify, j.status.FinishedAt != nil
}

func (j *job) stop() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	if j.status.FinishedAt != nil || j.stopped {
		return false
	}
	j.stopped, j.status.CanControl = true, false
	j.cancel()
	if j.control != nil {
		j.control <- pi.Control{Stop: true}
	}
	j.addLocked("control", "Stopping the job.")
	return true
}

func (j *job) steer(text string) bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	// Reserve a slot for Stop even after several steering requests.
	if !j.status.CanControl || len(j.control) >= cap(j.control)-1 {
		return false
	}
	j.control <- pi.Control{Message: text}
	return true
}

func (j *job) writer(kind string) jobWriter { return jobWriter{j, kind} }

type jobWriter struct {
	job  *job
	kind string
}

func (w jobWriter) Write(data []byte) (int, error) {
	w.job.add(w.kind, string(data))
	return len(data), nil
}

func (j *job) runRPC(req pi.Request, log *os.File) (pi.Summary, error) {
	j.mu.Lock()
	if j.ctx.Err() != nil {
		j.mu.Unlock()
		return pi.Summary{}, pi.ErrStopped
	}
	control := make(chan pi.Control, 5)
	j.control, j.status.CanControl = control, true
	j.addLocked("control", "Pi turn started.")
	j.mu.Unlock()
	defer func() {
		j.mu.Lock()
		j.control, j.status.CanControl = nil, false
		j.addLocked("control", "Pi turn finished.")
		j.mu.Unlock()
	}()
	return pi.RunRPC(req, log, control, j.recordPi)
}

func (j *job) recordPi(data json.RawMessage) {
	var event struct {
		Type, ToolName, Command, Error string
		Success, IsError               bool
		Assistant                      struct{ Type, Delta string } `json:"assistantMessageEvent"`
	}
	if json.Unmarshal(data, &event) != nil {
		return
	}
	switch {
	case event.Type == "message_update" && event.Assistant.Type == "text_delta":
		j.add("text", event.Assistant.Delta)
	case event.Type == "tool_execution_start":
		j.add("tool", "Running "+event.ToolName)
	case event.Type == "tool_execution_end" && event.IsError:
		j.add("warning", event.ToolName+" reported an error.")
	case event.Type == "response" && !event.Success:
		j.add("warning", event.Command+" failed: "+event.Error)
	case event.Type == "response" && event.Command == "steer":
		j.add("control", "Pi accepted the steering message.")
	}
}

func (a api) runJob(j *job, command string, args []string) error {
	env := a.jobEnv(j)
	return dispatch(env, command, args)
}

func (a api) jobEnv(j *job) Env {
	env := a.env
	env.Context, env.Stdout, env.Stderr = j.ctx, j.writer("output"), j.writer("warning")
	env.Stdin, env.Getenv = strings.NewReader(""), func(string) string { return "" }
	if env.runPi == nil {
		env.runPi = j.runRPC
	}
	return env
}

func requireOperator(role string) error {
	role = strings.TrimSpace(role)
	if role != "" && role != config.User {
		return permissionError{"only the user can manage live jobs or scheduling"}
	}
	return nil
}

func (s jobSpec) command() (string, []string, error) {
	switch s.Action {
	case "step", "plan":
		return s.Action, nil, nil
	case "run":
		if s.Rounds < 0 {
			return "", nil, usagef("rounds must be zero or greater")
		}
		return s.Action, []string{"--rounds", strconv.Itoa(s.Rounds)}, nil
	case "turn":
		if strings.TrimSpace(s.Role) == "" || strings.TrimSpace(s.Card) == "" {
			return "", nil, usagef("a card turn needs role and card")
		}
		return s.Action, []string{"--", s.Role, s.Card}, nil
	default:
		return "", nil, usagef("unknown job action %q (use turn, step, run, or plan)", s.Action)
	}
}

func (j *job) selected(role string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.status.Role = role
	j.addLocked("output", fmt.Sprintf("Scheduled turn for %s.\n", role))
}
