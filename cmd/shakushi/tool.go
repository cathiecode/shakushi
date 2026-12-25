package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Tool describes one function and accepts a compact JSON object. Return
// recoverable failures as model-visible text. A Go error aborts the turn.
type Tool interface {
	Describe(context.Context) (json.RawMessage, error)
	Call(context.Context, json.RawMessage) (ToolOutput, error)
}

var errToolDescription = errors.New("invalid tool description")

// ObservationKey is optional and must include the tool's namespace.
// Only Text participates in comparison. Suffix and JPEG data URLs are
// delivered to the model but never written to the observation store.
type ToolOutput struct {
	Text           string
	ObservationKey []byte
	Suffix         string
	Images         []string
}

func (a *agent) register(ctx context.Context, t Tool) error {
	raw, err := t.Describe(ctx)
	if err != nil {
		return err
	}
	var d struct {
		Name       string
		Parameters struct{ Type string }
	}
	if json.Unmarshal(raw, &d) != nil || d.Name == "" || d.Parameters.Type != "object" {
		return errToolDescription
	}
	if _, ok := a.tools[d.Name]; ok {
		return fmt.Errorf("duplicate tool: %s", d.Name)
	}
	if a.tools == nil {
		a.tools = make(map[string]Tool)
	}
	a.tools[d.Name] = t
	a.defs = append(a.defs, object{"type": "function", "function": raw})
	return nil
}

func (a *agent) call(ctx context.Context, name, args string) (toolResult, error) {
	t, ok := a.tools[name]
	if !ok {
		return toolResult{text: "Error: unknown tool " + name}, nil
	}
	var buf bytes.Buffer
	if json.Compact(&buf, []byte(args)) != nil || buf.Bytes()[0] != '{' {
		return toolResult{text: "Error: arguments must be a JSON object"}, nil
	}

	out, err := t.Call(ctx, buf.Bytes())
	if err != nil {
		return toolResult{}, err
	}
	if ctx.Err() != nil {
		return toolResult{}, ctx.Err()
	}
	if err := a.attachments.apply(&out); err != nil {
		return toolResult{text: "Error: " + err.Error()}, nil
	}
	text := out.Text
	if a.observations != nil && len(out.ObservationKey) > 0 {
		text, err = a.observations.observe(out.ObservationKey, text, time.Now().UnixNano())
		if err != nil {
			return toolResult{}, err
		}
	}
	text += out.Suffix
	if len(out.Images) > 0 {
		text += fmt.Sprintf("\n[%d JPEG attachment(s)]", len(out.Images))
	}
	return toolResult{text: text, images: out.Images}, nil
}
