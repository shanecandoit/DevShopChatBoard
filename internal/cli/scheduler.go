package cli

import (
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"DevShopChatBoard/internal/config"
	"DevShopChatBoard/internal/sprint"
)

type scheduleStatus struct {
	Paused   bool       `json:"paused"`
	Interval string     `json:"interval"`
	NextAt   *time.Time `json:"next_at,omitempty"`
	LastRole string     `json:"last_role,omitempty"`
	LastJob  string     `json:"last_job,omitempty"`
	Error    string     `json:"error,omitempty"`
}

type scheduler struct {
	api      *api
	once     sync.Once
	wake     chan struct{}
	mu       sync.Mutex
	status   scheduleStatus
	interval time.Duration
}

func newScheduler(a *api) *scheduler {
	const interval = time.Minute
	return &scheduler{api: a, wake: make(chan struct{}, 1), interval: interval,
		status: scheduleStatus{Paused: true, Interval: interval.String()}}
}

func (s *scheduler) get() scheduleStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.status
}

func (s *scheduler) update(paused *bool, interval time.Duration) scheduleStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	if paused != nil {
		s.status.Paused = *paused
	}
	if interval > 0 {
		s.interval, s.status.Interval = interval, interval.String()
	}
	s.setNext()
	s.status.Error = ""
	s.once.Do(func() { go s.run() })
	select {
	case s.wake <- struct{}{}:
	default:
	}
	return s.status
}

func (s *scheduler) setNext() {
	s.status.NextAt = nil
	if !s.status.Paused {
		next := time.Now().UTC().Add(s.interval)
		s.status.NextAt = &next
	}
}

func (s *scheduler) run() {
	ctx := s.api.env.Context
	for {
		var timer *time.Timer
		var due <-chan time.Time
		if next := s.get().NextAt; next != nil {
			timer = time.NewTimer(time.Until(*next))
			due = timer.C
		}
		select {
		case <-ctx.Done():
			if timer != nil {
				timer.Stop()
			}
			return
		case <-s.wake:
			if timer != nil {
				timer.Stop()
			}
		case <-due:
			s.tick()
		}
	}
}

func (s *scheduler) tick() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.status.NextAt == nil || time.Now().Before(*s.status.NextAt) {
		return
	}
	s.setNext()
	after := s.status.LastRole
	j, err := s.api.jobs.start(s.api.env.Context, jobSpec{Action: "scheduled"}, func(j *job) error {
		p, err := openProject(s.api.jobEnv(j))
		if err == nil {
			var role string
			role, err = p.runScheduled(after, j.selected)
			s.mu.Lock()
			if role != "" {
				s.status.LastRole = role
			}
			s.mu.Unlock()
		}
		s.mu.Lock()
		defer s.mu.Unlock()
		if errors.Is(err, errTurnBusy) || errors.Is(err, sprint.ErrNoActive) || errors.Is(err, config.ErrNoProject) {
			j.add("output", "The scheduler is waiting for an available sprint.")
			err = nil
		}
		s.status.Error = ""
		if err != nil {
			s.status.Error = err.Error()
		}
		return err
	})
	if err == nil {
		s.status.LastJob = j.current().ID
	}
}

func (p *project) runScheduled(after string, selected func(string)) (role string, err error) {
	err = p.withTurns(func() (err error) {
		if err := p.onSprint(func() error { _, err := p.loadBoard(); return err }); err != nil {
			return err
		}
		roles := p.cfg.Rules.TurnOrder
		start := slices.Index(roles, after) + 1
		for i := range roles {
			if err := p.env.Context.Err(); err != nil {
				return err
			}
			name := roles[(start+i)%len(roles)]
			work, err := p.pickTurn(name)
			if err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
			if work.card == nil && work.message == nil {
				continue
			}
			role = name
			selected(role)
			defer func() { err = errors.Join(err, p.onSprint(p.refreshSprint)) }()
			if work.message != nil {
				return p.runMailTurn(role, work.message)
			}
			_, err = p.playCardTurn(role, work)
			return err
		}
		fmt.Fprintln(p.out(), "No roles have work.")
		return nil
	})
	return role, err
}
