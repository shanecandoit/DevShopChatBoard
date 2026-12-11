package pi

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"
)

// Summary describes the assistant's final response and tool activity.
type Summary struct {
	ToolCalls, ToolErrors, MalformedLines int
	FinalText                             string
	Elapsed                               time.Duration
	ProbePassed                           bool
	ended                                 bool
	modelError                            string
	stopReason                            string
}

type contentBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type message struct {
	Role    string          `json:"role"`
	Content json.RawMessage `json:"content"`
	Stop    string          `json:"stopReason"`
	Error   string          `json:"errorMessage"`
}

type event struct {
	Type     string    `json:"type"`
	Message  message   `json:"message"`
	Messages []message `json:"messages"`
	ToolName string    `json:"toolName"`
	IsError  bool      `json:"isError"`
	Result   struct {
		Content []contentBlock `json:"content"`
	} `json:"result"`
}

func summarize(log io.Reader, marker string) (Summary, error) {
	var s Summary
	r := bufio.NewReader(log)
	for {
		line, err := r.ReadBytes('\n')
		if len(bytes.TrimSpace(line)) != 0 {
			var e event
			if json.Unmarshal(line, &e) != nil || e.Type == "" {
				s.MalformedLines++
			} else {
				s.record(e, marker)
			}
		}
		if errors.Is(err, io.EOF) {
			return s, nil
		}
		if err != nil {
			return s, err
		}
	}
}

func (s *Summary) record(e event, marker string) {
	switch e.Type {
	case "tool_execution_end":
		s.ToolCalls++
		if e.IsError {
			s.ToolErrors++
		} else if marker != "" && e.ToolName == "read" {
			for _, block := range e.Result.Content {
				if strings.Contains(block.Text, marker) {
					s.ProbePassed = true
				}
			}
		}
	case "message_end":
		s.recordMessage(e.Message)
	case "agent_end":
		s.ended = true
		for i := len(e.Messages) - 1; i >= 0; i-- {
			if e.Messages[i].Role == "assistant" {
				s.recordMessage(e.Messages[i])
				break
			}
		}
	}
}

func (s *Summary) recordMessage(m message) {
	if m.Role != "assistant" {
		return
	}
	s.modelError = ""
	s.stopReason = m.Stop
	if m.Stop == "error" || m.Stop == "aborted" || m.Stop == "length" {
		s.modelError = strings.TrimSpace(m.Error)
		if s.modelError == "" {
			s.modelError = "assistant stopped with reason " + m.Stop
		}
	}
	var content []contentBlock
	if len(m.Content) > 0 && json.Unmarshal(m.Content, &content) != nil {
		s.MalformedLines++
	}
	var texts []string
	for _, block := range content {
		if block.Type == "text" && strings.TrimSpace(block.Text) != "" {
			texts = append(texts, block.Text)
		}
	}
	s.FinalText = strings.TrimSpace(strings.Join(texts, "\n"))
}
