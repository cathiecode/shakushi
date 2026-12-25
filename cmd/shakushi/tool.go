package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

type tool []string

func (t tool) run(ctx context.Context, sub, input string, timeout time.Duration, images *attachmentConfig) (*toolOutput, string, error) {
	if err := ctx.Err(); err != nil {
		return &toolOutput{}, "", err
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
	var out toolOutput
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
		return &toolOutput{}, "", ctx.Err()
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

func (a *agent) register(ctx context.Context, t tool) error {
	out, diag, err := t.run(ctx, "describe", "", 10*time.Second, nil)
	if diag != "" {
		fmt.Fprint(os.Stderr, diag)
	}
	if err != nil {
		return fmt.Errorf("%s describe: %w", t[0], err)
	}
	var d struct {
		Name       string
		Parameters struct{ Type string }
	}
	if json.Unmarshal(out.buf.Bytes(), &d) != nil || d.Name == "" || d.Parameters.Type != "object" {
		return fmt.Errorf("%s: invalid tool description", t[0])
	}
	if _, ok := a.tools[d.Name]; ok || (a.observations != nil && d.Name == checkChange) {
		return fmt.Errorf("duplicate tool: %s", d.Name)
	}
	a.tools[d.Name] = t
	a.defs = append(a.defs, object{"type": "function", "function": json.RawMessage(out.buf.Bytes())})
	return nil
}

// Tool errors are model-visible results. Harness errors abort the turn.
func (a *agent) call(ctx context.Context, name, args string) (toolResult, error) {
	if a.observations != nil && name == checkChange {
		return toolResult{text: a.observations.check(args)}, nil
	}
	t, ok := a.tools[name]
	if !ok {
		return toolResult{text: "Error: unknown tool " + name}, nil
	}
	var buf bytes.Buffer
	if json.Compact(&buf, []byte(args)) != nil || buf.Bytes()[0] != '{' {
		return toolResult{text: "Error: arguments must be a JSON object"}, nil
	}
	stdout, diag, err := t.run(ctx, "call", buf.String(), a.timeout, a.attachments)
	if diag != "" {
		fmt.Fprint(os.Stderr, diag)
	}
	out, key, reason := extractObservation(stdout.text())
	if o := a.observations; o != nil {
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
			o.logf("[observation] skipped reason=%s", reason)
		} else {
			out, err = o.observe(t, key, out, time.Now().UnixNano())
			if err != nil {
				return toolResult{}, err
			}
		}
	} else if a.verbose && reason != "no_header" {
		fmt.Fprintln(os.Stderr, "[observation] skipped reason=db_disabled")
	}
	if a.attachments == nil && stdout.sawAttachment {
		if out != "" && !strings.HasSuffix(out, "\n") {
			out += "\n"
		}
		out += "[Attachments disabled]"
	}
	if diag != "" {
		out += "\n[stderr]\n" + diag
	}
	if err != nil {
		return toolResult{text: fmt.Sprintf("Error: %v\n%s", err, out)}, nil
	}
	if len(stdout.images) > 0 {
		out += fmt.Sprintf("\n[%d JPEG attachment(s)]", len(stdout.images))
	}
	return toolResult{text: out, images: stdout.images}, nil
}
