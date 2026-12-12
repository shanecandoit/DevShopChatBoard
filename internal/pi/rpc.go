package pi

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"time"
)

// Control is a user instruction for a running RPC turn.
type Control struct {
	Message string
	Stop    bool
}

// ErrStopped means an operator stopped this turn.
var ErrStopped = errors.New("Pi turn stopped")

type rpcCommand struct {
	Type    string `json:"type"`
	ID      string `json:"id,omitempty"`
	Message string `json:"message,omitempty"`
}

type rpcNotice struct {
	ended bool
	reply string
	err   error
}

// RunRPC runs a single, stateless prompt and saves the raw Pi event stream.
// The stream callback runs on the reader goroutine and should return promptly.
func RunRPC(req Request, log *os.File, control <-chan Control, emit func(json.RawMessage)) (Summary, error) {
	start := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), req.Timeout)
	defer cancel()
	cmd, err := command(ctx, req.Command, arguments(req, "rpc")...)
	if err != nil {
		return Summary{}, err
	}
	cmd.Dir = req.Dir
	cmd.Env = append(cmd.Environ(), req.Env...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return Summary{}, err
	}
	defer stdin.Close()
	stdout, pipe := io.Pipe()
	cmd.Stdout = pipe
	var stderr limitedText
	cmd.Stderr = &stderr
	cmd.WaitDelay = 3 * time.Second
	notices := make(chan rpcNotice, 4)
	readDone := make(chan error, 1)
	go func() {
		defer stdout.Close()
		readDone <- readRPC(stdout, log, notices, emit)
	}()
	process := make(chan error, 1)
	go func() {
		runErr := runProcess(cmd)
		_ = pipe.Close()
		process <- runErr
	}()

	encoder := json.NewEncoder(stdin)
	promptErr := encoder.Encode(rpcCommand{Type: "prompt", ID: "prompt", Message: req.Prompt})
	var stopped, ended, waited bool
	var stopTimer *time.Timer
	defer func() {
		if stopTimer != nil {
			stopTimer.Stop()
		}
	}()
	var runErr error
	waiting := promptErr == nil
	steers := 0
	for waiting {
		select {
		case notice := <-notices:
			if notice.reply == "prompt" && notice.err != nil {
				promptErr, waiting = notice.err, false
			}
			if notice.ended {
				ended = true
				waiting = stopped
			}
			if stopped && notice.reply == "abort" {
				waiting = false
			}
		case action, ok := <-control:
			if !ok {
				control = nil
				continue
			}
			if action.Stop {
				stopped, control = true, nil
				stopTimer = time.AfterFunc(3*time.Second, cancel)
				if err := encoder.Encode(rpcCommand{Type: "clear_queue", ID: "clear"}); err == nil {
					_ = encoder.Encode(rpcCommand{Type: "abort", ID: "abort"})
				}
			} else {
				steers++
				if err := encoder.Encode(rpcCommand{Type: "steer", ID: "steer-" + strconv.Itoa(steers), Message: action.Message}); err != nil {
					promptErr, waiting = err, false
				}
			}
		case runErr = <-process:
			waited, waiting = true, false
		case <-ctx.Done():
			waiting = false
		}
	}
	timedOut := ctx.Err() == context.DeadlineExceeded
	_ = stdin.Close()
	if !waited {
		select {
		case runErr = <-process:
		case <-time.After(time.Second):
			cancel()
			runErr = <-process
			if ended {
				// Pi finished the turn before its RPC process was closed.
				runErr = nil
			}
		}
	}
	logErr := <-readDone
	summary, err := readSummary(log, "", time.Since(start))
	switch {
	case stopped:
		return summary, ErrStopped
	case timedOut:
		return summary, fmt.Errorf("pi timed out after %s", req.Timeout)
	case logErr != nil || err != nil:
		return summary, errors.Join(logErr, err)
	case promptErr != nil:
		return summary, fmt.Errorf("pi RPC prompt: %w", promptErr)
	}
	return summary, checkSummary(summary, runErr, stderr, false)
}

func readRPC(in io.Reader, log io.Writer, notices chan<- rpcNotice, emit func(json.RawMessage)) error {
	reader := bufio.NewReader(in)
	for {
		line, err := reader.ReadBytes('\n')
		if len(line) > 0 {
			if _, writeErr := log.Write(line); writeErr != nil {
				return writeErr
			}
			var msg struct {
				Type    string `json:"type"`
				Command string `json:"command"`
				Success bool   `json:"success"`
				Error   string `json:"error"`
				Data    struct {
					Disposition string `json:"disposition"`
				} `json:"data"`
			}
			if json.Unmarshal(line, &msg) == nil {
				if emit != nil {
					emit(json.RawMessage(bytes.TrimSpace(line)))
				}
				var notice rpcNotice
				switch {
				case msg.Type == "agent_settled":
					notice.ended = true
				case msg.Type == "response" && (msg.Command == "prompt" || msg.Command == "abort"):
					notice.reply = msg.Command
					if !msg.Success {
						notice.err = fmt.Errorf("%s was rejected by Pi: %s", msg.Command, msg.Error)
					} else if msg.Command == "prompt" && msg.Data.Disposition == "handled" {
						notice.err = errors.New("an extension handled the prompt without starting a turn")
					}
				}
				if notice.ended || notice.reply != "" {
					select {
					case notices <- notice:
					default:
					}
				}
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}
