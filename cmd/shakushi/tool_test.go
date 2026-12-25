package main

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

// Exercise the agent without an executable, a database file or a terminal.
type sampleTool struct {
	body   string
	images []string
}

func (t *sampleTool) Describe(context.Context) (json.RawMessage, error) {
	return json.RawMessage(`{"name":"sample","parameters":{"type":"object"},"extra":"preserved"}`), nil
}

func (t *sampleTool) Call(_ context.Context, args json.RawMessage) (ToolOutput, error) {
	if string(args) != "{}" {
		return ToolOutput{}, errors.New("expected compact arguments")
	}
	return ToolOutput{Text: t.body, ObservationKey: []byte("sample:item"), Suffix: "\nadditional info", Images: t.images}, nil
}

type sampleStore struct {
	values map[string]string
	err    error
}

func (s *sampleStore) Swap(key []byte, body string, now int64) (PreviousObservation, error) {
	if s.err != nil {
		return PreviousObservation{}, s.err
	}
	if len(key) != 32 || now <= 0 {
		return PreviousObservation{}, errors.New("missing hash or timestamp")
	}
	prev, ok := s.values[string(key)]
	s.values[string(key)] = body
	return PreviousObservation{Body: prev, Found: ok}, nil
}

func TestInjectedToolStoreAndTrace(t *testing.T) {
	ctx := t.Context()
	var logs strings.Builder
	a := agent{trace: &logs}
	store := &sampleStore{values: map[string]string{}}
	if err := a.enableObservations(store); err != nil {
		t.Fatal(err)
	}
	tool := &sampleTool{body: "first\n", images: []string{jpegPrefix + "AAAA"}}
	if err := a.register(ctx, tool); err != nil {
		t.Fatal(err)
	}
	if err := a.register(ctx, tool); err == nil {
		t.Fatal("duplicate registration")
	}
	if err := a.register(ctx, a.observations); err == nil {
		t.Fatal("duplicate check_change")
	}
	if len(a.defs) != 2 || !strings.Contains(string(a.defs[1]["function"].(json.RawMessage)), "preserved") {
		t.Fatal(a.defs)
	}
	first, err := a.call(ctx, "sample", "{ }")
	if err != nil || len(first.images) != 0 || !strings.Contains(first.text, "[Attachments disabled]") {
		t.Fatal(first, err)
	}
	a.attachments = &attachmentConfig{4, 4}
	tool.body = "second\n"
	second, err := a.call(ctx, "sample", "{}")
	if err != nil || len(second.images) != 1 || !strings.Contains(second.text, "Change ID: 1") {
		t.Fatal(second, err)
	}
	diff, err := a.call(ctx, "check_change", `{"id":1}`)
	if err != nil || diff.text != "-first\n+second\n" || len(store.values) != 1 {
		t.Fatal(diff, err)
	}
	if !strings.Contains(logs.String(), "changed id=1") || strings.Contains(logs.String(), "second") {
		t.Fatal(logs.String())
	}
	store.err = errors.New("store unavailable")
	if _, err := a.call(ctx, "sample", "{}"); !errors.Is(err, store.err) {
		t.Fatal(err)
	}
}
