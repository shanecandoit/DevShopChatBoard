package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

func (a api) registerLive(mux *http.ServeMux) {
	mux.HandleFunc("GET "+apiPrefix+"/jobs", a.listJobs)
	mux.HandleFunc("POST "+apiPrefix+"/jobs", a.startJob)
	mux.HandleFunc("GET "+apiPrefix+"/jobs/{id}", a.jobInfo)
	mux.HandleFunc("GET "+apiPrefix+"/jobs/{id}/events", a.jobEvents)
	mux.HandleFunc("POST "+apiPrefix+"/jobs/{id}/steer", a.steerJob)
	mux.HandleFunc("POST "+apiPrefix+"/jobs/{id}/stop", a.stopJob)
	mux.HandleFunc("GET "+apiPrefix+"/scheduler", a.getSchedule)
	mux.HandleFunc("PATCH "+apiPrefix+"/scheduler", a.updateSchedule)
	mux.HandleFunc("GET "+apiPrefix+"/events", a.watchEvents)
}

func (a api) listJobs(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, a.jobs.list())
}

func (a api) startJob(w http.ResponseWriter, r *http.Request) {
	if !jobOperator(w, r) {
		return
	}
	var spec jobSpec
	if !readJSON(w, r, &spec, false) {
		return
	}
	command, args, err := spec.command()
	if err != nil {
		apiFailure(w, http.StatusBadRequest, err)
		return
	}
	if err := a.inSprint(r, func(*project) error { return nil }); err != nil {
		apiFailure(w, http.StatusBadRequest, err)
		return
	}
	j, err := a.jobs.start(a.env.Context, spec, func(j *job) error { return a.runJob(j, command, args) })
	if err != nil {
		apiFailure(w, http.StatusConflict, err)
		return
	}
	job := j.current()
	w.Header().Set("Location", apiPrefix+"/jobs/"+job.ID)
	writeJSON(w, http.StatusAccepted, job)
}

func jobOperator(w http.ResponseWriter, r *http.Request) bool {
	if err := requireOperator(r.Header.Get("X-DevShop-Role")); err != nil {
		apiFailure(w, http.StatusForbidden, err)
		return false
	}
	return true
}

func (a api) findJob(w http.ResponseWriter, r *http.Request) *job {
	j := a.jobs.get(r.PathValue("id"))
	if j == nil {
		apiFailure(w, http.StatusNotFound, errors.New("no such job"))
	}
	return j
}

func (a api) jobInfo(w http.ResponseWriter, r *http.Request) {
	if j := a.findJob(w, r); j != nil {
		writeJSON(w, http.StatusOK, j.current())
	}
}

func (a api) stopJob(w http.ResponseWriter, r *http.Request) {
	if !jobOperator(w, r) || !readJSON(w, r, &struct{}{}, true) {
		return
	}
	if j := a.findJob(w, r); j != nil {
		if !j.stop() {
			apiFailure(w, http.StatusConflict, errors.New("the job is already stopped or finished"))
			return
		}
		writeJSON(w, http.StatusAccepted, j.current())
	}
}

func (a api) steerJob(w http.ResponseWriter, r *http.Request) {
	if !jobOperator(w, r) {
		return
	}
	var in struct {
		Message string `json:"message"`
	}
	if !readJSON(w, r, &in, false) {
		return
	}
	in.Message = strings.TrimSpace(in.Message)
	if in.Message == "" || len(in.Message) > 4096 {
		apiFailure(w, http.StatusBadRequest, errors.New("steering messages must contain 1 to 4096 bytes"))
		return
	}
	if j := a.findJob(w, r); j != nil {
		if !j.steer(in.Message) {
			apiFailure(w, http.StatusConflict, errors.New("Pi is between turns or the steering queue is full"))
			return
		}
		writeJSON(w, http.StatusAccepted, j.current())
	}
}

func (a api) jobEvents(w http.ResponseWriter, r *http.Request) {
	j := a.findJob(w, r)
	if j == nil {
		return
	}
	openEventStream(w)
	id, _ := strconv.Atoi(r.Header.Get("Last-Event-ID"))
	id = max(id, 0)
	heartbeat := time.NewTicker(15 * time.Second)
	defer heartbeat.Stop()
	for {
		events, notify, finished := j.since(id)
		for _, event := range events {
			if err := writeEvent(w, "job", event.ID, event); err != nil {
				return
			}
			id = event.ID
		}
		if finished {
			_ = writeEvent(w, "finished", 0, j.current())
			return
		}
		select {
		case <-r.Context().Done():
			return
		case <-a.env.Context.Done():
			return
		case <-notify:
		case <-heartbeat.C:
			if err := eventHeartbeat(w); err != nil {
				return
			}
		}
	}
}

func (a api) getSchedule(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, a.scheduler.get())
}

func (a api) updateSchedule(w http.ResponseWriter, r *http.Request) {
	if !jobOperator(w, r) {
		return
	}
	var in struct {
		Paused   *bool  `json:"paused"`
		Interval string `json:"interval"`
	}
	if !readJSON(w, r, &in, false) {
		return
	}
	var interval time.Duration
	if in.Interval != "" {
		var err error
		interval, err = time.ParseDuration(in.Interval)
		if err != nil || interval < time.Second {
			apiFailure(w, http.StatusBadRequest, errors.New("use an interval of at least 1s"))
			return
		}
	}
	writeJSON(w, http.StatusOK, a.scheduler.update(in.Paused, interval))
}

func openEventStream(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("X-Accel-Buffering", "no")
}

func writeEvent(w http.ResponseWriter, name string, id int, value any) error {
	controller := http.NewResponseController(w)
	_ = controller.SetWriteDeadline(time.Now().Add(5 * time.Second))
	data, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if id > 0 {
		if _, err := fmt.Fprintf(w, "id: %d\n", id); err != nil {
			return err
		}
	}
	if _, err := fmt.Fprintf(w, "event: %s\ndata: %s\n\n", name, data); err != nil {
		return err
	}
	return controller.Flush()
}

func eventHeartbeat(w http.ResponseWriter) error {
	controller := http.NewResponseController(w)
	_ = controller.SetWriteDeadline(time.Now().Add(5 * time.Second))
	if _, err := fmt.Fprint(w, ": heartbeat\n\n"); err != nil {
		return err
	}
	return controller.Flush()
}
