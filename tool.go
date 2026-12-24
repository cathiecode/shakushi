package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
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

func (t tool) run(ctx context.Context, sub, input string, timeout time.Duration) (*capped, string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, t[0], append(t[1:len(t):len(t)], sub)...)
	cmd.WaitDelay = time.Second
	cmd.Env = []string{}
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if !strings.EqualFold(key, "OPENAI_API_KEY") {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	if sub == "call" {
		cmd.Stdin = strings.NewReader(input + "\n")
	}
	var out, diag capped
	cmd.Stdout = &out
	cmd.Stderr = &diag
	err := cmd.Run()
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	if sub == "describe" && out.truncated {
		err = errors.New("description exceeds 64 KiB")
	}
	return &out, diag.text(), err
}

func (a *agent) register(ctx context.Context, t tool) error {
	out, diag, err := t.run(ctx, "describe", "", 10*time.Second)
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

func (a *agent) call(ctx context.Context, name, args string) string {
	if a.observations != nil && name == checkChange {
		return a.observations.check(args)
	}
	t, ok := a.tools[name]
	if !ok {
		return "Error: unknown tool " + name
	}
	var buf bytes.Buffer
	if json.Compact(&buf, []byte(args)) != nil || buf.Bytes()[0] != '{' {
		return "Error: arguments must be a JSON object"
	}
	stdout, diag, err := t.run(ctx, "call", buf.String(), a.timeout)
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
			out = o.observe(t, key, out, time.Now().UnixNano())
		}
	} else if a.verbose && reason != "no_header" {
		fmt.Fprintln(os.Stderr, "[observation] skipped reason=db_disabled")
	}
	if diag != "" {
		fmt.Fprint(os.Stderr, diag)
		out += "\n[stderr]\n" + diag
	}
	if err != nil {
		return fmt.Sprintf("Error: %v\n%s", err, out)
	}
	return out
}
