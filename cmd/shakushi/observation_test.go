package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestObservationHeader(t *testing.T) {
	for _, tc := range []struct{ in, body, key string }{
		{"hello", "hello", ""},
		{"hi\r\n" + observationHeader + " sample\r\n\nbody", "hi\r\n\nbody", "sample"},
		{"hello\n" + observationHeader + " key", "hello\n", "key"},
		{observationHeader + " x\n" + observationHeader + " y\nz", "z", ""},
		{" " + observationHeader + " data", " " + observationHeader + " data", ""},
	} {
		if body, key, _ := extractObservation(tc.in); body != tc.body || key != tc.key {
			t.Fatal(body, key)
		}
	}
}

func TestObservationLifecycle(t *testing.T) {
	a := &agent{}
	cfg := observationConfig{filepath.Join(t.TempDir(), "obs.db"), 10, 2}
	a.enableObservations(cfg)
	toolA := tool{"demo", "--root", "a"}
	observe := func(key, body string, s int64, want string) {
		t.Helper()
		got := a.observations.observe(toolA, key, body, s*int64(time.Second))
		if !strings.Contains(got, want) || !strings.HasSuffix(got, body) {
			t.Fatal(got)
		}
	}
	observe("x", "a\nc\n", 1, "new")
	a.enableObservations(cfg)
	observe("x", "a\nb\nc\n", 2, "Change ID: 1")
	observe("x", "a\nb\nc\n", 3, "unchanged")
	observe("x", "a\nc\n", 4, "Change ID: 2")
	for id, want := range []string{" a\n+b\n c\n", " a\n-b\n c\n"} {
		if got := a.call(context.Background(), checkChange, fmt.Sprintf(`{"id":%d}`, id+1)).text; got != want {
			t.Fatalf("got %q", got)
		}
	}
	observe("y", "", 5, "new")
	observe("x", "a\nc\n", 6, "unchanged")
	observe("z", "", 7, "new")
	observe("y", "", 8, "new")
	observe("y", "", 18, "new")
	if got := a.observations.observe(tool{"demo", "--root", "b"}, "y", "other", 19*int64(time.Second)); !strings.Contains(got, "new") {
		t.Fatal(got)
	}
	for _, args := range []string{`{}`, `{"id":0}`, `{"id":"1"}`, `{"id":99}`, `{"id":1,"extra":1}`} {
		if got := a.observations.check(args); !strings.HasPrefix(got, "Error:") {
			t.Fatal(got)
		}
	}
}

func TestObservationTool(t *testing.T) {
	dir := t.TempDir()
	exe, _ := os.Executable()
	a := &agent{tools: map[string]tool{"demo": {exe, "observation-helper"}}, timeout: 5 * time.Second}
	a.enableObservations(observationConfig{filepath.Join(dir, "obs.db"), 60, 100})
	var log strings.Builder
	a.observations.trace = &log
	for _, tc := range []struct{ mode, want string }{
		{"a", "new"}, {"bad", "Error:"}, {"large", "truncated"}, {"a", "unchanged"}, {"b", "Change ID: 1"},
	} {
		t.Setenv("SHAKUSHI_TEST_MODE", tc.mode)
		got := a.call(context.Background(), "demo", "{}").text
		if !strings.Contains(got, tc.want) || strings.Contains(got, observationHeader) {
			t.Fatal(tc.mode, got[:min(len(got), 100)])
		}
	}
	if got := a.observations.check(`{"id":1}`); got != "-a\n+b\n" {
		t.Fatal(got)
	}
	for _, want := range []string{"new bytes=2", "skipped reason=tool_error", "skipped reason=truncated", "unchanged bytes=2", "changed id=1 bytes=2->2", "[change] id=1 returned bytes=6"} {
		if !strings.Contains(log.String(), want) {
			t.Errorf("missing %q in %s", want, log.String())
		}
	}
}

func TestObservationLogging(t *testing.T) {
	a := &agent{}
	cfg := observationConfig{filepath.Join(t.TempDir(), "obs.db"), 10, 2}
	a.enableObservations(cfg)
	if a.observations.trace != nil {
		t.Fatal("unexpected logging without verbose")
	}
	a.verbose = true
	a.enableObservations(cfg)
	o := a.observations
	if o.trace != os.Stderr {
		t.Fatal("verbose log must use stderr")
	}
	var log strings.Builder
	o.trace = &log
	run := func(body string, at int64) string {
		return o.observe(tool{"private-command", "private-arg"}, "private-key", body, at*int64(time.Second))
	}
	if got := run("private-body", 0); got != "[Observation: new]\nprivate-body" {
		t.Fatal(got)
	}
	run("private-next", 1)
	o.check(`{"id":1}`)
	o.check(`{"id":2}`)
	o.check(`{"private-invalid":1}`)
	run("private-next", 11)
	if strings.Contains(log.String(), "private") {
		t.Fatal("sensitive values logged")
	}
	for _, want := range []string{"expired=true", "id=2 unknown_or_expired", "invalid_arguments"} {
		if !strings.Contains(log.String(), want) {
			t.Errorf("missing %q", want)
		}
	}
}

func observationHelper() {
	fmt.Println(observationHeader, "same")
	mode := os.Getenv("SHAKUSHI_TEST_MODE")
	if mode == "large" {
		fmt.Print(strings.Repeat("x", limit))
	}
	fmt.Println(mode)
	if mode == "bad" {
		os.Exit(1)
	}
}
