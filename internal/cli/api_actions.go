package cli

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"DevShopChatBoard/internal/board"
	"DevShopChatBoard/internal/config"
	"DevShopChatBoard/internal/sprint"
)

type actionResult struct {
	Output   string `json:"output,omitempty"`
	Warnings string `json:"warnings,omitempty"`
	Error    string `json:"error,omitempty"`
}

func (a api) action(w http.ResponseWriter, r *http.Request, command string, args ...string) {
	env := a.requestEnv(r)
	var out, warnings bytes.Buffer
	env.Stdout, env.Stderr = &out, &warnings
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	stop := context.AfterFunc(a.env.Context, cancel)
	defer stop()
	if a.env.Context.Err() != nil {
		cancel()
	}
	env.Context = ctx
	err := dispatch(env, command, args)
	result := actionResult{Output: strings.TrimSpace(out.String()), Warnings: strings.TrimSpace(warnings.String())}
	status := http.StatusOK
	if err != nil {
		status = errorStatus(http.StatusConflict, err)
		result.Error = err.Error()
	}
	writeJSON(w, status, result)
}

func (a api) startSprint(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Repo   string `json:"repo"`
		Prompt string `json:"prompt"`
	}
	if !readJSON(w, r, &in, false) {
		return
	}
	env := a.requestEnv(r)
	if role := strings.TrimSpace(env.Getenv("DEVSHOP_ROLE")); role != "" && role != config.User {
		apiFailure(w, http.StatusForbidden, permissionError{"only the user can start a sprint"})
		return
	}
	in.Repo = strings.TrimSpace(in.Repo)
	if in.Repo == "" || strings.TrimSpace(in.Prompt) == "" {
		apiFailure(w, http.StatusBadRequest, errors.New("repo and prompt are required"))
		return
	}
	if err := cmdInit(env, []string{"--repo", in.Repo, "--prompt", in.Prompt}); err != nil {
		apiFailure(w, http.StatusConflict, err)
		return
	}
	s, err := sprint.Current(env.Dir)
	if err != nil {
		apiFailure(w, http.StatusInternalServerError, err)
		return
	}
	w.Header().Set("Location", apiPrefix+"/sprint")
	writeJSON(w, http.StatusCreated, s)
}

func (a api) registerActions(mux *http.ServeMux) {
	post := func(path string, handler http.HandlerFunc) { mux.HandleFunc("POST "+apiPrefix+path, handler) }
	post("/sprint/close", a.closeSprint)
	post("/cards/{id}/move", a.moveCard)
	post("/cards/{id}/split", a.splitCard)
	post("/cards/{id}/review", a.review)
	post("/cards/{id}/qa", a.qa)
	post("/cards/{id}/merge", a.merge)
	post("/plan", a.noparam("plan"))
	post("/step", a.noparam("step"))
	post("/publish", a.noparam("publish"))
	post("/run", a.run)
	post("/turn", a.turn)
	post("/doctor", a.doctor)
	mux.HandleFunc("PATCH "+apiPrefix+"/cards/{id}", a.priority)
}

func (a api) noparam(command string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if readJSON(w, r, &struct{}{}, true) {
			a.action(w, r, command)
		}
	}
}

func (a api) closeSprint(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Force bool `json:"force"`
	}
	if readJSON(w, r, &in, true) {
		a.action(w, r, "close", "--force="+strconv.FormatBool(in.Force))
	}
}

func (a api) moveCard(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Status string `json:"status"`
		Note   string `json:"note"`
		Force  bool   `json:"force"`
	}
	if !readJSON(w, r, &in, false) {
		return
	}
	if _, err := board.ParseStatus(in.Status); err != nil {
		apiFailure(w, http.StatusBadRequest, err)
		return
	}
	a.action(w, r, "card", "move", "--note", in.Note, "--force="+strconv.FormatBool(in.Force),
		"--", r.PathValue("id"), in.Status)
}

func (a api) splitCard(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Children []string `json:"children"`
	}
	if readJSON(w, r, &in, false) {
		a.action(w, r, "card", append([]string{"split", "--", r.PathValue("id")}, in.Children...)...)
	}
}

func (a api) review(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Decision string `json:"decision"`
		Notes    string `json:"notes"`
	}
	if readJSON(w, r, &in, false) {
		a.action(w, r, "review", "--", r.PathValue("id"), in.Decision, in.Notes)
	}
}

func (a api) qa(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Decision string   `json:"decision"`
		Notes    string   `json:"notes"`
		Tests    []string `json:"tests"`
	}
	if !readJSON(w, r, &in, false) {
		return
	}
	var args []string
	for _, test := range in.Tests {
		args = append(args, "--test", test)
	}
	a.action(w, r, "qa", append(args, "--", r.PathValue("id"), in.Decision, in.Notes)...)
}

func (a api) merge(w http.ResponseWriter, r *http.Request) {
	if readJSON(w, r, &struct{}{}, true) {
		a.action(w, r, "merge", "--", r.PathValue("id"))
	}
}

func (a api) priority(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Priority int `json:"priority"`
	}
	if readJSON(w, r, &in, false) {
		if in.Priority < 1 || in.Priority > 5 {
			apiFailure(w, http.StatusBadRequest, errors.New("priority must be between 1 and 5"))
			return
		}
		a.action(w, r, "priority", "--", r.PathValue("id"), strconv.Itoa(in.Priority))
	}
}

func (a api) run(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Rounds int `json:"rounds"`
	}
	if readJSON(w, r, &in, true) {
		a.action(w, r, "run", "--rounds", strconv.Itoa(in.Rounds))
	}
}

func (a api) turn(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Role string `json:"role"`
		Card string `json:"card"`
	}
	if readJSON(w, r, &in, false) {
		a.action(w, r, "turn", "--", in.Role, in.Card)
	}
}

func (a api) doctor(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Switch  bool   `json:"switch"`
		Timeout string `json:"timeout"`
	}
	if !readJSON(w, r, &in, true) {
		return
	}
	args := []string{"--switch=" + strconv.FormatBool(in.Switch)}
	if in.Timeout != "" {
		args = append(args, "--timeout", in.Timeout)
	}
	a.action(w, r, "doctor", args...)
}
