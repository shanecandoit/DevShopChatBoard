package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"DevShopChatBoard/internal/board"
	"DevShopChatBoard/internal/client"
	"DevShopChatBoard/internal/config"
	"DevShopChatBoard/internal/mail"
	"DevShopChatBoard/internal/sprint"
)

const apiPrefix = "/api/v1"

type api struct {
	env       Env
	jobs      *jobManager
	scheduler *scheduler
}

func newAPI(env Env) http.Handler {
	return newLocalAPI(env).handler()
}

func newLocalAPI(env Env) *api {
	if env.Context == nil {
		env.Context = context.Background()
	}
	a := &api{env: env, jobs: &jobManager{jobs: make(map[string]*job)}}
	a.scheduler = newScheduler(a)
	return a
}

func (a api) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+apiPrefix, a.info)
	mux.HandleFunc("GET "+apiPrefix+"/{$}", a.info)
	mux.HandleFunc("GET "+apiPrefix+"/sprints", a.sprints)
	mux.HandleFunc("POST "+apiPrefix+"/sprints", a.startSprint)
	mux.HandleFunc("GET "+apiPrefix+"/sprint", a.sprintInfo)
	mux.HandleFunc("GET "+apiPrefix+"/sprint/artifacts/{name}", a.artifact)
	mux.HandleFunc("GET "+apiPrefix+"/status", a.status)
	mux.HandleFunc("GET "+apiPrefix+"/cards", a.cards)
	mux.HandleFunc("POST "+apiPrefix+"/cards", a.createCard)
	mux.HandleFunc("GET "+apiPrefix+"/cards/{id}", a.card)
	mux.HandleFunc("GET "+apiPrefix+"/cards/{id}/diff", a.diff)
	mux.HandleFunc("GET "+apiPrefix+"/mail", a.listMail)
	mux.HandleFunc("POST "+apiPrefix+"/mail", a.sendMail)
	mux.HandleFunc("GET "+apiPrefix+"/mail/{id}", a.message)
	mux.HandleFunc("POST "+apiPrefix+"/mail/{id}/read", a.readMail)
	mux.HandleFunc("GET "+apiPrefix+"/prs", a.prs)
	mux.HandleFunc("GET "+apiPrefix+"/prs/{id}", a.pr)
	mux.HandleFunc("GET "+apiPrefix+"/prs/{id}/patch", a.prPatch)
	a.registerActions(mux)
	a.registerLive(mux)
	mux.Handle("GET /app/", http.StripPrefix("/app/", http.HandlerFunc(client.ServeHTTP)))
	mux.HandleFunc("GET /", a.site)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Cache-Control", "no-store")
		if !localRequest(r) {
			apiFailure(w, http.StatusForbidden, errors.New("DevShop accepts same-origin loopback requests"))
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func (a api) requestEnv(r *http.Request) Env {
	env := a.env
	env.Stdout, env.Stderr, env.Stdin = io.Discard, io.Discard, strings.NewReader("")
	env.Getenv = func(key string) string {
		if key == "DEVSHOP_ROLE" {
			return r.Header.Get("X-DevShop-Role")
		}
		return ""
	}
	return env
}

func (a api) inSprint(r *http.Request, fn func(*project) error) error {
	p, err := openProject(a.requestEnv(r))
	if err != nil {
		return err
	}
	return withProjectLock(p.root, func() error {
		if err := p.needSprint(); err != nil {
			return err
		}
		return fn(p)
	})
}

func (a api) respond(w http.ResponseWriter, r *http.Request, status int, fn func(*project) (any, error)) {
	var result any
	err := a.inSprint(r, func(p *project) error {
		var err error
		result, err = fn(p)
		return err
	})
	if err != nil {
		apiFailure(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, status, result)
}

func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}

type apiError struct {
	code int
	err  error
}

func (e apiError) Error() string { return e.err.Error() }
func (e apiError) Unwrap() error { return e.err }

func errorStatus(fallback int, err error) int {
	var explicit apiError
	var usage usageError
	var flags reportedError
	var denied permissionError
	switch {
	case errors.As(err, &explicit):
		return explicit.code
	case errors.As(err, &usage), errors.As(err, &flags):
		return http.StatusBadRequest
	case errors.As(err, &denied):
		return http.StatusForbidden
	case errors.Is(err, os.ErrNotExist), errors.Is(err, board.ErrNotFound), errors.Is(err, mail.ErrNotFound),
		errors.Is(err, config.ErrNoProject), errors.Is(err, sprint.ErrNoActive):
		return http.StatusNotFound
	default:
		return fallback
	}
}

func apiFailure(w http.ResponseWriter, fallback int, err error) {
	writeJSON(w, errorStatus(fallback, err), map[string]string{"error": err.Error()})
}

func readJSON(w http.ResponseWriter, r *http.Request, dst any, optional bool) bool {
	if r.ContentLength == 0 && optional {
		return true
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		apiFailure(w, http.StatusUnsupportedMediaType, errors.New("send an application/json request body"))
		return false
	}
	const maxBody = 1 << 20
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		var size *http.MaxBytesError
		if errors.As(err, &size) {
			apiFailure(w, http.StatusRequestEntityTooLarge, err)
		} else if errors.Is(err, io.EOF) && optional {
			return true
		} else {
			apiFailure(w, http.StatusBadRequest, err)
		}
		return false
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		apiFailure(w, http.StatusBadRequest, errors.New("send exactly one JSON object"))
		return false
	}
	return true
}

func (a api) info(w http.ResponseWriter, r *http.Request) {
	roles := []string{config.User}
	cfg, err := config.Load(a.env.Dir)
	if err == nil {
		roles = append(roles, cfg.RoleNames()...)
	} else if !errors.Is(err, os.ErrNotExist) {
		apiFailure(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"version": Version, "roles": roles})
}

func (a api) sprints(w http.ResponseWriter, _ *http.Request) {
	all, err := sprint.All(a.env.Dir)
	if err != nil {
		apiFailure(w, http.StatusInternalServerError, err)
		return
	}
	if all == nil {
		all = []*sprint.Sprint{}
	}
	writeJSON(w, http.StatusOK, all)
}

func (a api) sprintInfo(w http.ResponseWriter, r *http.Request) {
	a.respond(w, r, http.StatusOK, func(p *project) (any, error) { return p.sprint, nil })
}

func (a api) status(w http.ResponseWriter, r *http.Request) {
	a.respond(w, r, http.StatusOK, func(p *project) (any, error) {
		cards, err := p.loadBoard()
		if err != nil {
			return nil, err
		}
		counts := map[board.Status]int{}
		moves := map[board.Status][]board.Status{}
		for _, col := range board.Columns {
			counts[col] = 0
			for _, next := range col.Next() {
				switch next {
				case board.QA, board.PR, board.Done, board.Split:
				default:
					moves[col] = append(moves[col], next)
				}
			}
		}
		for _, c := range cards {
			counts[c.Status]++
		}
		unread, err := p.unreadCount()
		sortCards(cards)
		return map[string]any{"sprint": p.sprint, "columns": board.Columns, "counts": counts, "moves": moves, "unread": unread, "cards": cards}, err
	})
}

func (a api) cards(w http.ResponseWriter, r *http.Request) {
	a.respond(w, r, http.StatusOK, func(p *project) (any, error) {
		q := r.URL.Query()
		var status board.Status
		if value := q.Get("status"); value != "" {
			var err error
			status, err = board.ParseStatus(value)
			if err != nil {
				return nil, apiError{http.StatusBadRequest, err}
			}
		}
		cards, err := p.cards.List()
		if err != nil {
			return nil, err
		}
		role, label := q.Get("assignee"), strings.ToLower(q.Get("label"))
		result := slices.DeleteFunc(cards, func(c *board.Card) bool {
			return (status != "" && c.Status != status) ||
				(role != "" && c.Assignee != role) || (label != "" && !slices.Contains(c.Labels, label))
		})
		sortCards(result)
		return result, nil
	})
}

func (a api) card(w http.ResponseWriter, r *http.Request) {
	a.respond(w, r, http.StatusOK, func(p *project) (any, error) { return p.cards.Get(r.PathValue("id")) })
}

func (a api) createCard(w http.ResponseWriter, r *http.Request) {
	in := cardInput{Type: "feature", Priority: board.DefaultPriority}
	if !readJSON(w, r, &in, false) {
		return
	}
	a.respond(w, r, http.StatusCreated, func(p *project) (any, error) {
		c, err := p.createCard(in)
		if err != nil {
			return nil, apiError{errorStatus(http.StatusBadRequest, err), err}
		}
		w.Header().Set("Location", apiPrefix+"/cards/"+c.ID)
		return c, nil
	})
}

func (a api) listMail(w http.ResponseWriter, r *http.Request) {
	a.respond(w, r, http.StatusOK, func(p *project) (any, error) {
		q := r.URL.Query()
		all, unread := q.Get("all") == "true", q.Get("unread") == "true"
		thread := strings.TrimSpace(q.Get("thread"))
		if thread != "" {
			if id := board.NormalizeID(p.cards.Prefix, thread); p.cards.Exists(id) {
				thread = id
			}
		}
		msgs, err := p.mail.List()
		if err != nil {
			return nil, err
		}
		return slices.DeleteFunc(msgs, func(m *mail.Message) bool {
			mine := m.IsFor(p.role)
			return (!all && !mine) || (unread && (!mine || m.IsReadBy(p.role))) ||
				(thread != "" && m.Thread != thread)
		}), nil
	})
}

func (a api) sendMail(w http.ResponseWriter, r *http.Request) {
	var in mailInput
	if !readJSON(w, r, &in, false) {
		return
	}
	a.respond(w, r, http.StatusCreated, func(p *project) (any, error) {
		m, err := p.sendMail(in)
		if err != nil {
			return nil, apiError{errorStatus(http.StatusBadRequest, err), err}
		}
		w.Header().Set("Location", apiPrefix+"/mail/"+m.ID)
		return m, nil
	})
}

func (a api) message(w http.ResponseWriter, r *http.Request) {
	a.respond(w, r, http.StatusOK, func(p *project) (any, error) { return p.mail.Get(r.PathValue("id")) })
}

func (a api) readMail(w http.ResponseWriter, r *http.Request) {
	if !readJSON(w, r, &struct{}{}, true) {
		return
	}
	a.respond(w, r, http.StatusOK, func(p *project) (any, error) {
		m, err := p.mail.Get(r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		return m, p.markRead(m, p.role)
	})
}

type pullRequest struct {
	ID     string `json:"id"`
	Branch string `json:"branch"`
	Commit string `json:"commit"`
	Patch  string `json:"patch_url"`
	Notes  string `json:"markdown,omitempty"`
}

func describePR(c *board.Card) pullRequest {
	return pullRequest{ID: c.ID, Branch: c.Branch, Commit: c.PRCommit, Patch: apiPrefix + "/prs/" + c.ID + "/patch"}
}

func (a api) prs(w http.ResponseWriter, r *http.Request) {
	a.respond(w, r, http.StatusOK, func(p *project) (any, error) {
		cards, err := p.cards.List()
		if err != nil {
			return nil, err
		}
		result := []pullRequest{}
		for _, c := range cards {
			_, err := os.Stat(p.pullRequestPath(c.ID, ".md"))
			if err == nil {
				result = append(result, describePR(c))
			} else if !errors.Is(err, os.ErrNotExist) {
				return nil, err
			}
		}
		return result, nil
	})
}

func (a api) pr(w http.ResponseWriter, r *http.Request) {
	a.respond(w, r, http.StatusOK, func(p *project) (any, error) {
		c, err := p.cards.Get(r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		data, err := os.ReadFile(p.pullRequestPath(c.ID, ".md"))
		pr := describePR(c)
		pr.Notes = string(data)
		return pr, err
	})
}

func (a api) text(w http.ResponseWriter, r *http.Request, fn func(*project) ([]byte, error)) {
	var data []byte
	err := a.inSprint(r, func(p *project) error {
		var err error
		data, err = fn(p)
		return err
	})
	if err != nil {
		apiFailure(w, http.StatusInternalServerError, err)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write(data)
}

func (a api) diff(w http.ResponseWriter, r *http.Request) {
	a.text(w, r, func(p *project) ([]byte, error) {
		c, err := p.cards.Get(r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		if c.Branch == "" {
			return []byte{}, nil
		}
		return p.diff(c)
	})
}

func (a api) prPatch(w http.ResponseWriter, r *http.Request) {
	a.text(w, r, func(p *project) ([]byte, error) {
		c, err := p.cards.Get(r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		return os.ReadFile(p.pullRequestPath(c.ID, ".patch"))
	})
}

func (a api) artifact(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if name != "plan.md" && name != "todo.md" {
		apiFailure(w, http.StatusNotFound, os.ErrNotExist)
		return
	}
	a.text(w, r, func(p *project) ([]byte, error) { return os.ReadFile(filepath.Join(p.sprint.Dir, name)) })
}

func (a api) site(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimPrefix(r.URL.Path, "/")
	switch name {
	case "":
		name = "index.html"
	case "index.html", "inbox.html", "style.css", "inbox.js":
	default:
		child, ok := strings.CutPrefix(name, "cards/")
		if !ok || !strings.HasSuffix(child, ".html") || strings.ContainsAny(child, "/\\:") {
			http.NotFound(w, r)
			return
		}
	}
	s, err := sprint.Current(a.env.Dir)
	if errors.Is(err, sprint.ErrNoActive) {
		all, listErr := sprint.All(a.env.Dir)
		if listErr != nil {
			apiFailure(w, http.StatusInternalServerError, listErr)
			return
		}
		if len(all) > 0 {
			s, err = all[len(all)-1], nil
		}
	}
	if err != nil {
		apiFailure(w, http.StatusInternalServerError, err)
		return
	}
	root, err := os.OpenRoot(filepath.Join(s.Dir, "site"))
	if err != nil {
		apiFailure(w, http.StatusInternalServerError, err)
		return
	}
	defer root.Close()
	f, err := root.Open(name)
	if err != nil {
		if name == "index.html" && errors.Is(err, os.ErrNotExist) {
			err = fmt.Errorf("publish %s first with devshop publish: %w", s.ID, err)
		}
		apiFailure(w, http.StatusInternalServerError, err)
		return
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; script-src 'self'; base-uri 'none'; frame-ancestors 'none'")
	http.ServeContent(w, r, name, info.ModTime(), f)
}
