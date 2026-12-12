package cli

import (
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestRESTWorkflowAndPublishedPages(t *testing.T) {
	s := newShop(t)
	server := httptest.NewServer(newAPI(Env{Dir: s.root}))
	defer server.Close()

	request := func(method, path, role, content string, status int) string {
		t.Helper()
		req, err := http.NewRequest(method, server.URL+path, strings.NewReader(content))
		if err != nil {
			t.Fatal(err)
		}
		if role != "" {
			req.Header.Set("X-DevShop-Role", role)
		}
		if content != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := server.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != status {
			t.Fatalf("%s %s as %s: got %d, want %d, body %s, err %v",
				method, path, role, resp.StatusCode, status, body, err)
		}
		return string(body)
	}

	const base = "/api/v1"
	const card = base + "/cards/DS-001"
	mustContain(t, "no sprint", request("GET", base+"/sprint", "", "", 404), "no devshop.yaml")
	mustContain(t, "init sprint", request("POST", base+"/sprints", "",
		`{"repo":`+strconv.Quote(filepath.ToSlash(s.repo))+`,"prompt":"Test the REST workflow"}`, 201), "sprint-001")
	mustContain(t, "created card", request("POST", base+"/cards", "",
		`{"title":"Add <script> label","assignee":"jr-dev","labels":["docs"],"priority":2}`, 201), "DS-001", `"priority":2`)
	mustContain(t, "bad field", request("POST", base+"/cards", "", `{"title":"Extra","unknown":"value"}`, 400), "unknown field")
	mustContain(t, "priority", request("PATCH", card, "", `{"priority":1}`, 200), "priority: 2 → 1")
	mustContain(t, "filtered cards", request("GET", base+"/cards?status=todo&assignee=jr-dev&label=docs", "", "", 200),
		"DS-001", `"priority":1`)
	mustContain(t, "mail send", request("POST", base+"/mail", "",
		`{"to":["jr-dev"],"thread":"1","subject":"Check the README","body":"Use the draft."}`, 201), `"thread":"DS-001"`)
	mustContain(t, "unread mail", request("GET", base+"/mail?unread=true&thread=1", "jr-dev", "", 200), "Check the README")
	request("POST", base+"/mail/2/read", "jr-dev", "", 200)
	if got := request("GET", base+"/mail?unread=true", "jr-dev", "", 200); strings.TrimSpace(got) != "[]" {
		t.Fatalf("expected no unread mail, got %s", got)
	}

	mustContain(t, "move permissions", request("POST", card+"/move", "sr-dev", `{"status":"in_progress"}`, 403), "assignee")
	request("POST", card+"/move", "jr-dev", `{"status":"in_progress"}`, 200)
	s.commit("workspace/cards/DS-001", "note.txt", "acceptance\n")
	mustContain(t, "branch diff", request("GET", card+"/diff", "", "", 200), "+acceptance")
	request("POST", card+"/move", "jr-dev", `{"status":"review"}`, 200)
	request("POST", card+"/review", "sr-dev", `{"decision":"approve","notes":"Reviewed the draft."}`, 200)
	request("POST", card+"/qa", "qa", `{"decision":"pass","notes":"The file is readable.","tests":["cat note.txt"]}`, 200)
	mustContain(t, "PR list", request("GET", base+"/prs", "", "", 200), "DS-001", "/patch")
	mustContain(t, "PR summary", request("GET", base+"/prs/DS-001", "", "", 200), "The file is readable", "Reviewed the draft")
	mustContain(t, "PR patch", request("GET", base+"/prs/DS-001/patch", "", "", 200), "+acceptance")

	request("POST", base+"/step", "jr-dev", "", 403)
	request("POST", base+"/publish", "", "", 200)
	boardPage := request("GET", "/", "", "", 200)
	mustContain(t, "board", boardPage, "Sprint board", "Add &lt;script&gt; label", "cards/DS-001.html", "P1")
	mustContain(t, "inbox", request("GET", "/inbox.html?thread=DS-001", "", "", 200), "Reading pane", "Check the README", "By role", "By card")
	mustContain(t, "card page", html.UnescapeString(request("GET", "/cards/DS-001.html", "", "", 200)),
		"History", "Reviewed the draft", "+acceptance")
	request("GET", "/planning.yaml", "", "", 404)
	request("POST", card+"/merge", "", "", 200)
	mustContain(t, "merged status", request("GET", base+"/status", "", "", 200), `"done":1`)
	request("POST", base+"/sprint/close", "", `{}`, 200)
	mustContain(t, "archived sprint", request("GET", base+"/sprints", "", "", 200), `"status":"closed"`)
}

func TestRESTRejectsForeignHostOriginAndContentType(t *testing.T) {
	handler := newAPI(Env{Dir: t.TempDir()})
	cases := []struct {
		url, origin, data, contentType string
		status                         int
	}{
		{"http://example.test/api/v1/publish", "", "", "", 403},
		{"http://localhost:8080/api/v1/publish", "http://example.test", "", "", 403},
		{"http://127.0.0.1/api/v1/publish", "", "field=value", "application/x-www-form-urlencoded", 415},
	}
	for _, tc := range cases {
		req := httptest.NewRequest("POST", tc.url, strings.NewReader(tc.data))
		req.Header.Set("Origin", tc.origin)
		req.Header.Set("Content-Type", tc.contentType)
		res := httptest.NewRecorder()
		handler.ServeHTTP(res, req)
		if got := res.Code; got != tc.status {
			t.Errorf("%s, origin %q: status %d, want %d", tc.url, tc.origin, got, tc.status)
		}
	}
}
