package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
	"time"
	"unicode"
)

const limit = 64 << 10

type capped struct {
	buf       bytes.Buffer
	truncated bool
}

func (b *capped) Write(p []byte) (int, error) {
	n := len(p)
	if remaining := limit - b.buf.Len(); n > remaining {
		b.truncated = true
		p = p[:remaining]
	}
	b.buf.Write(p)
	return n, nil
}
func (b *capped) text() string {
	s := strings.ToValidUTF8(b.buf.String(), "�")
	if b.truncated {
		s += "\n[Output truncated at 65536 bytes]"
	}
	return s
}

func split(s string) ([]string, error) {
	var args []string
	var word strings.Builder
	var quote rune
	started := false
	flush := func() {
		if started {
			args = append(args, word.String())
			word.Reset()
			started = false
		}
	}
	for _, r := range s {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			} else {
				word.WriteRune(r)
			}
		case r == '"' || r == '\'':
			quote = r
			started = true
		case unicode.IsSpace(r):
			flush()
		default:
			word.WriteRune(r)
			started = true
		}
	}
	flush()
	if quote != 0 || len(args) == 0 || args[0] == "" {
		return nil, errors.New("invalid --tool command or unmatched quote")
	}
	return args, nil
}

type toolCommand []string

func (t toolCommand) run(ctx context.Context, sub, input string, timeout time.Duration, images *attachmentConfig) (*execOutput, string, error) {
	if err := ctx.Err(); err != nil {
		return &execOutput{}, "", err
	}
	// A turn interrupt abandons the result. Only the tool's own deadline
	// signals the process; the terminal delivers Ctrl+C independently.
	deadline, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
	cmd := exec.CommandContext(deadline, t[0], append(t[1:len(t):len(t)], sub)...)
	if runtime.GOOS != "windows" {
		cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	}
	cmd.WaitDelay = time.Second
	cmd.Env = []string{}
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if !strings.EqualFold(key, "OPENAI_API_KEY") {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	var out execOutput
	var diag capped
	cmd.Stdout = &out.capped
	if sub == "call" {
		cmd.Stdin = strings.NewReader(input + "\n")
		cmd.Stdout = &out
		if images != nil {
			out.remaining = images.MaxBytes
		}
	}
	cmd.Stderr = &diag
	if err := cmd.Start(); err != nil {
		cancel()
		return &out, "", err
	}
	done := make(chan error, 1)
	go func() {
		defer cancel()
		err := cmd.Wait()
		if deadline.Err() != nil {
			err = deadline.Err()
		}
		done <- err
	}()
	var err error
	select {
	case <-ctx.Done():
		// The output buffers still belong to os/exec until Wait returns.
		return &execOutput{}, "", ctx.Err()
	case err = <-done:
	}
	if out.line.Len() > 0 {
		out.finishLine(false)
	}
	if images != nil && err == nil && out.problem != "" {
		err = errors.New(out.problem)
	}
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	if sub == "describe" && out.truncated {
		err = errors.New("description exceeds 64 KiB")
	}
	return &out, diag.text(), err
}

const observationHeader = "@17beac95-1546-4a08-9497-d4aac0f14db1-Shakushi-Observation-Key:"

// Accept one header at the start of any line. Ambiguous keys never update the DB.
func extractObservation(text string) (string, string, string) {
	if !strings.Contains(text, observationHeader) {
		return text, "", "no_header"
	}
	var body strings.Builder
	var key string
	count := 0
	for line := range strings.SplitAfterSeq(text, "\n") {
		if value, ok := strings.CutPrefix(line, observationHeader); ok {
			count++
			key = strings.TrimSpace(value)
		} else {
			body.WriteString(line)
		}
	}
	switch {
	case count == 0:
		return text, "", "no_header"
	case count > 1:
		return body.String(), "", "multiple_headers"
	case key == "":
		return body.String(), "", "empty_key"
	}
	return body.String(), key, ""
}

// execTool owns the external process protocol. Other tools need no CLI,
// stdout headers, working directory or subprocess cancellation policy.
type execTool struct {
	command     toolCommand
	timeout     time.Duration
	attachments *attachmentConfig
	diagnostics io.Writer
	trace       io.Writer
	observing   bool
}

func (t execTool) Describe(ctx context.Context) (json.RawMessage, error) {
	out, diag, err := t.command.run(ctx, "describe", "", 10*time.Second, nil)
	if diag != "" && t.diagnostics != nil {
		fmt.Fprint(t.diagnostics, diag)
	}
	if err != nil {
		return nil, fmt.Errorf("%s describe: %w", t.command[0], err)
	}
	return out.buf.Bytes(), nil
}

// Keep the on-disk key compatible with observations made before Tool existed.
func (t toolCommand) observationScope(key string) ([]byte, error) {
	cwd, err := os.Getwd()
	if err != nil {
		return nil, err
	}
	return json.Marshal([]any{cwd, t, key})
}

func (t execTool) Call(ctx context.Context, args json.RawMessage) (ToolOutput, error) {
	stdout, diag, err := t.command.run(ctx, "call", string(args), t.timeout, t.attachments)
	if diag != "" && t.diagnostics != nil {
		fmt.Fprint(t.diagnostics, diag)
	}
	out, key, reason := extractObservation(stdout.text())
	result := ToolOutput{Text: out}
	if t.observing {
		switch {
		case ctx.Err() != nil:
			reason = "canceled"
		case errors.Is(err, context.DeadlineExceeded):
			reason = "timeout"
		case err != nil:
			reason = "tool_error"
		case stdout.truncated:
			reason = "truncated"
		}

		if reason != "" {
			tracef(t.trace, "[observation] skipped reason=%s", reason)
		} else {
			scope, scopeErr := t.command.observationScope(key)
			if scopeErr == nil {
				result.ObservationKey = scope
			} else if t.diagnostics != nil {
				fmt.Fprintln(t.diagnostics, "[observation] skipped reason=cwd_error:", scopeErr)
			}
		}
	} else if reason != "no_header" {
		tracef(t.trace, "[observation] skipped reason=db_disabled")
	}
	if t.attachments == nil && stdout.sawAttachment {
		if out != "" && !strings.HasSuffix(out, "\n") {
			result.Suffix += "\n"
		}
		result.Suffix += "[Attachments disabled]"
	}
	if diag != "" {
		result.Suffix += "\n[stderr]\n" + diag
	}
	if err != nil {
		result.Text = fmt.Sprintf("Error: %v\n%s", err, out)
	} else {
		result.Images = stdout.images
	}
	return result, nil
}
