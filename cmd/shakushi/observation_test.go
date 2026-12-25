package main

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	bolt "go.etcd.io/bbolt"
)

func mustEnable(t *testing.T, a *agent, cfg observationConfig) {
	t.Helper()
	if err := a.enableObservations(cfg); err != nil {
		t.Fatal(err)
	}
}

func mustObserve(t *testing.T, o *observations, cmd tool, key, body string, at int64) string {
	t.Helper()
	out, err := o.observe(cmd, key, body, at)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestObservationStartupFailure(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.json")
	if err := os.WriteFile(filepath.Join(dir, "invalid.db"), []byte("invalid"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, db := range []string{"missing/obs.db", "invalid.db"} {
		config := fmt.Sprintf(`{"observation":{"db":"${configDir}/%s"},"tools":[["missing-tool"]]}`, db)
		if err := os.WriteFile(path, []byte(config), 0600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("OPENAI_MODEL", "test")
		cmd := exec.Command(os.Args[0], "cli", "--config", path, "-c", "ask")
		out, err := cmd.CombinedOutput()
		if err == nil || cmd.ProcessState.ExitCode() != 1 || !strings.Contains(string(out), "open observation DB") {
			t.Fatalf("%s: %v %s", db, err, out)
		}
	}
}

func TestObservationLockTimeout(t *testing.T) {
	cfg := observationConfig{filepath.Join(t.TempDir(), "obs.db"), 60, 100}
	db, err := cfg.openDB()
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	a := &agent{}
	start := time.Now()
	err = a.enableObservations(cfg)
	if !errors.Is(err, bolt.ErrTimeout) || time.Since(start) < 2*time.Second || a.observations != nil {
		t.Fatalf("lock failure after %s: %v", time.Since(start), err)
	}
}

func TestObservationUpdateFailure(t *testing.T) {
	cfg := observationConfig{filepath.Join(t.TempDir(), "obs.db"), 60, 100}
	a := &agent{}
	mustEnable(t, a, cfg)
	db, err := cfg.openDB()
	if err != nil {
		t.Fatal(err)
	}
	err = db.Update(func(tx *bolt.Tx) error {
		b, err := tx.CreateBucket([]byte("shakushi.observations.v1"))
		if err != nil {
			return err
		}
		return b.Put([]byte("broken"), []byte{1})
	})
	if err := errors.Join(err, db.Close()); err != nil {
		t.Fatal(err)
	}
	out, err := a.observations.observe(tool{"demo"}, "key", "body", 0)
	if err == nil || !strings.Contains(err.Error(), "invalid observation record") || out != "" {
		t.Fatalf("output=%q error=%v", out, err)
	}
}

func TestObservationFailureAbortsTurn(t *testing.T) {
	cfg := observationConfig{filepath.Join(t.TempDir(), "obs.db"), 60, 100}
	a := &agent{tools: map[string]tool{"demo": {os.Args[0], "observation-helper"}}, timeout: 5 * time.Second, steps: 2}
	mustEnable(t, a, cfg)
	t.Setenv("SHAKUSHI_TEST_MODE", "a")
	// Simulate a database that becomes unavailable while the API is running.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := os.WriteFile(cfg.DB, []byte("invalid"), 0600); err != nil {
			t.Error(err)
		}
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","tool_calls":[{"id":"a","function":{"name":"demo","arguments":"{}"}}]}}]}`)
	}))
	defer srv.Close()
	a.url = srv.URL
	if code := a.execute("ask"); code != 1 || len(a.history) != 0 {
		t.Fatalf("exit=%d history=%d", code, len(a.history))
	}
	if err := os.Remove(cfg.DB); err != nil {
		t.Fatal(err)
	}
	if got := a.mustCall(t, "demo", "{}").text; !strings.Contains(got, "new") {
		t.Fatal(got)
	}
}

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
	mustEnable(t, a, cfg)
	toolA := tool{"demo", "--root", "a"}
	observe := func(key, body string, s int64, want string) {
		t.Helper()
		got := mustObserve(t, a.observations, toolA, key, body, s*int64(time.Second))
		if !strings.Contains(got, want) || !strings.HasSuffix(got, body) {
			t.Fatal(got)
		}
	}
	observe("x", "a\nc\n", 1, "new")
	mustEnable(t, a, cfg)
	observe("x", "a\nb\nc\n", 2, "Change ID: 1")
	observe("x", "a\nb\nc\n", 3, "unchanged")
	observe("x", "a\nc\n", 4, "Change ID: 2")
	for id, want := range []string{" a\n+b\n c\n", " a\n-b\n c\n"} {
		if got := a.mustCall(t, checkChange, fmt.Sprintf(`{"id":%d}`, id+1)).text; got != want {
			t.Fatalf("got %q", got)
		}
	}
	observe("y", "", 5, "new")
	observe("x", "a\nc\n", 6, "unchanged")
	observe("z", "", 7, "new")
	observe("y", "", 8, "new")
	observe("y", "", 18, "new")
	if got := mustObserve(t, a.observations, tool{"demo", "--root", "b"}, "y", "other", 19*int64(time.Second)); !strings.Contains(got, "new") {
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
	mustEnable(t, a, observationConfig{filepath.Join(dir, "obs.db"), 60, 100})
	var log strings.Builder
	a.observations.trace = &log
	for _, tc := range []struct{ mode, want string }{
		{"a", "new"}, {"bad", "Error:"}, {"large", "truncated"}, {"a", "unchanged"}, {"b", "Change ID: 1"},
	} {
		t.Setenv("SHAKUSHI_TEST_MODE", tc.mode)
		got := a.mustCall(t, "demo", "{}").text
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
	mustEnable(t, a, cfg)
	if a.observations.trace != nil {
		t.Fatal("unexpected logging without verbose")
	}
	a.verbose = true
	mustEnable(t, a, cfg)
	o := a.observations
	if o.trace != os.Stderr {
		t.Fatal("verbose log must use stderr")
	}
	var log strings.Builder
	o.trace = &log
	run := func(body string, at int64) string {
		return mustObserve(t, o, tool{"private-command", "private-arg"}, "private-key", body, at*int64(time.Second))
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
