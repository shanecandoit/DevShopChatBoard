package pi

import (
	"strings"
	"testing"
)

func TestSummarizeToolFailureAndRecovery(t *testing.T) {
	log := `{"type":"message_end","message":{"role":"user","content":"Use the read tool"}}
not a JSON event
{"type":"tool_execution_end","toolName":"read","isError":true,"result":{"content":[{"type":"text","text":"path is required"}]}}
{"type":"tool_execution_end","toolName":"read","isError":false,"result":{"content":[{"type":"text","text":"test marker"}]}}
{"type":"agent_end","messages":[{"role":"user","content":"Use the read tool"},{"role":"assistant","content":[{"type":"thinking","thinking":"verify response"},{"type":"text","text":"Finished"}],"stopReason":"stop"}]}`
	s, err := summarize(strings.NewReader(log), "test marker")
	if err != nil {
		t.Fatal(err)
	}
	if !s.ended || !s.ProbePassed || s.ToolCalls != 2 || s.ToolErrors != 1 || s.MalformedLines != 1 || s.FinalText != "Finished" {
		t.Fatalf("unexpected summary: %+v", s)
	}
}

func TestSummarizeThinkingOnlyAndModelError(t *testing.T) {
	for _, tc := range []struct {
		content   string
		wantError string
	}{
		{`"content":[],"stopReason":"stop"`, ""},
		{`"content":[{"type":"thinking","thinking":"No final answer"}],"stopReason":"stop"`, ""},
		{`"content":[],"stopReason":"error","errorMessage":"model unavailable"`, "model unavailable"},
	} {
		log := `{"type":"agent_end","messages":[{"role":"assistant",` + tc.content + `}]}`
		s, err := summarize(strings.NewReader(log), "")
		if err != nil || !s.ended || s.FinalText != "" || s.modelError != tc.wantError {
			t.Fatalf("unexpected summary for %s: %+v, %v", tc.content, s, err)
		}
	}
}
