package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"DevShopChatBoard/internal/fileio"
	"DevShopChatBoard/internal/pi"
)

func TestJobEventsAndStop(t *testing.T) {
	s := newShop(t)
	s.ok("", "init", "--repo", s.repo, "--prompt", "Run a live job")
	entered, finish := make(chan struct{}), make(chan struct{})
	a := newLocalAPI(Env{Dir: s.root, runPi: func(pi.Request, *os.File) (pi.Summary, error) {
		close(entered)
		<-finish
		return pi.Summary{FinalText: "Read the kickoff."}, nil
	}})
	server := httptest.NewServer(a.handler())
	defer server.Close()
	status := liveRequest(t, server, "POST", "/jobs", `{"action":"step"}`, 202)
	var j jobStatus
	if err := json.Unmarshal([]byte(status), &j); err != nil {
		t.Fatal(err)
	}
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		close(finish)
		t.Fatal("live job did not start")
	}
	liveRequest(t, server, "POST", "/jobs", `{"action":"step"}`, 409)
	liveRequest(t, server, "POST", "/jobs/"+j.ID+"/stop", "", 202)
	close(finish)
	mustContain(t, "live stream", liveRequest(t, server, "GET", "/jobs/"+j.ID+"/events", "", 200),
		"event: job", "Stopping the job", "event: finished", `"state":"stopped"`)
}

func TestSchedulerRotatesOneRolePerTick(t *testing.T) {
	s := newShop(t)
	s.ok("", "init", "--repo", s.repo, "--prompt", "Test the scheduler")
	s.turnOrder("[jr-dev, sr-dev]")
	s.ok("", "mail", "send", "--to", "jr-dev,sr-dev", "--body", "Review the test.")
	turns := make(chan string, 2)
	ctx, cancel := context.WithCancel(context.Background())
	a := newLocalAPI(Env{Dir: s.root, Context: ctx, runPi: func(req pi.Request, _ *os.File) (pi.Summary, error) {
		turns <- requestValue(req, "DEVSHOP_ROLE")
		return pi.Summary{FinalText: "Read the message."}, nil
	}})
	defer func() { cancel(); a.jobs.wait() }()
	server := httptest.NewServer(a.handler())
	defer server.Close()
	mustContain(t, "initial schedule", liveRequest(t, server, "GET", "/scheduler", "", 200), `"paused":true`)
	liveRequest(t, server, "PATCH", "/scheduler", `{"interval":"1s","paused":false}`, 200)
	for _, want := range []string{"jr-dev", "sr-dev"} {
		select {
		case got := <-turns:
			if got != want {
				t.Fatalf("scheduled %s, want %s", got, want)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("scheduler did not pick %s", want)
		}
	}
	mustContain(t, "pause", liveRequest(t, server, "PATCH", "/scheduler", `{"paused":true}`, 200), `"paused":true`)
	a.jobs.wait()
	mustContain(t, "scheduler records the last role", liveRequest(t, server, "GET", "/scheduler", "", 200), `"last_role":"sr-dev"`)
}

func TestWatchNotifiesAfterAtomicCardEdit(t *testing.T) {
	s := newShop(t)
	s.ok("", "init", "--repo", s.repo, "--prompt", "Watch changes")
	s.ok("", "card", "add", "Original title")
	server := httptest.NewServer(newAPI(Env{Dir: s.root}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", server.URL+apiPrefix+"/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	scan := bufio.NewScanner(resp.Body)
	if !scan.Scan() || scan.Text() != "event: ready" {
		t.Fatalf("watch stream did not become ready: %q, %v", scan.Text(), scan.Err())
	}
	card := filepath.Join(s.root, "sprints", "sprint-001", "cards", "DS-001.yaml")
	data, err := os.ReadFile(card)
	if err != nil {
		t.Fatal(err)
	}
	if err := fileio.WriteAtomic(card, []byte(strings.Replace(string(data), "Original title", "Edited title", 1))); err != nil {
		t.Fatal(err)
	}
	for scan.Scan() {
		if scan.Text() == "event: change" {
			mustContain(t, "edited card", liveRequest(t, server, "GET", "/cards/DS-001", "", 200), "Edited title")
			return
		}
	}
	t.Fatalf("watch did not notify after a card edit: %v", scan.Err())
}

func liveRequest(t *testing.T, server *httptest.Server, method, path, body string, expected int) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, server.URL+apiPrefix+path, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := server.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != expected {
		t.Fatalf("%s %s returned %d, want %d: %s (%v)", method, path, resp.StatusCode, expected, data, err)
	}
	return string(data)
}
