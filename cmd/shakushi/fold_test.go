package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFoldConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	load := func(data string) (config, error) {
		if err := os.WriteFile(path, []byte(`{"compaction":`+data+`}`), 0600); err != nil {
			t.Fatal(err)
		}
		return loadConfig(path, nil)
	}
	if cfg, err := load("{}"); err != nil || cfg.Compaction.foldConfig != (foldConfig{0.6, 0.4, 2}) {
		t.Fatal(cfg.Compaction.foldConfig, err)
	}
	for _, data := range []string{`{"fold_target":-1}`, `{"fold_threshold":1.1}`, `{"fold_threshold":0.4}`, `{"keep_steps":-1}`, `{"keep_steps":1.5}`} {
		if _, err := load(data); err == nil {
			t.Error(data)
		}
	}
	for _, tc := range []struct {
		threshold, target float64
		keep, want        int
	}{
		{0.6, 0.4, 0, 0}, {0.45, 0.4, 0, 1}, {0.45, 0, 0, 3}, {0.45, 0, 1, 2},
	} {
		var messages []any
		for range 3 {
			messages = append(messages, toolStep(1, strings.Repeat("x", 1000))...)
		}
		b, _ := json.Marshal(messages)
		cfg, err := load(fmt.Sprintf(`{"context_size":%d,"fold_threshold":%g,"fold_target":%g,"keep_steps":%d}`, len(b), tc.threshold, tc.target, tc.keep))
		if err != nil {
			t.Fatal(err)
		}
		a := agent{contextSize: cfg.Compaction.ContextSize, folding: cfg.Compaction.foldConfig}
		if _, err := a.fold(messages); err != nil {
			t.Fatal(err)
		}
		after, _ := json.Marshal(messages)
		if got := strings.Count(string(after), foldedOutput); got != tc.want {
			t.Errorf("%+v: folded %d", tc, got)
		}
	}
}

func toolStep(n int, content string) []any {
	var calls []object
	var results []any
	for i := range n {
		id := fmt.Sprintf("call%d", i)
		calls = append(calls, object{"id": id, "type": "function", "function": object{"name": "demo", "arguments": `{"value":"` + content + `"}`}})
		results = append(results, object{"role": "tool", "tool_call_id": id, "content": content})
	}
	raw, _ := json.Marshal(object{"role": "assistant", "content": "keep", "extra": 1234567890123456789, "tool_calls": calls})
	return append([]any{json.RawMessage(raw)}, results...)
}

func TestFoldThreshold(t *testing.T) {
	messages := toolStep(1, strings.Repeat("x", 5000))
	for range 3 {
		messages = append(messages, toolStep(1, strings.Repeat("z", 180))...)
	}
	before, _ := json.Marshal(messages)
	a := agent{folding: defaultFolding(), contextSize: len(before)}
	if got, err := a.fold(messages); err != nil || got != len(before) {
		t.Fatal(got, err)
	}
	// At 60%, the oldest step alone takes us below 40%.
	a.contextSize = len(before) * 5 / 6
	size, err := a.fold(messages)
	after, _ := json.Marshal(messages)
	if err != nil || size != len(after) || strings.Count(string(after), foldedOutput) != 1 || strings.Contains(string(after), "xxxxx") {
		t.Fatal(size, err)
	}
}

func TestFoldRequest(t *testing.T) {
	history := []any{object{"role": "system", "content": "system"}, object{"role": "user", "content": "prompt"}}
	history = append(history, toolStep(2, strings.Repeat("x", 300))...)
	history = append(history, toolStep(1, "older")...)
	history = append(history, toolStep(2, "newer")...)
	original, _ := json.Marshal(history)
	var payload struct{ Messages, Tools json.RawMessage }
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Error(err)
		}
		fmt.Fprint(w, `{"usage":{"prompt_tokens":500},"choices":[{"message":{"role":"assistant","content":"done"}}]}`)
	}))
	defer srv.Close()
	a := agent{folding: defaultFolding(), history: history, contextSize: 100, steps: 1, url: srv.URL, defs: []object{{"type": "function"}}}
	if _, err := a.turn(context.Background(), "now"); err != nil {
		t.Fatal(err)
	}
	data := string(payload.Messages)
	if strings.Count(data, foldedOutput) != 2 || strings.Count(data, `"arguments":"{}"`) != 2 || strings.Contains(data, "xxxxx") {
		t.Fatal(data)
	}
	for _, s := range []string{"system", "prompt", "keep", "1234567890123456789", "older", "newer", "now"} {
		if !strings.Contains(data, s) {
			t.Fatal(s, data)
		}
	}
	if want := float64(len(payload.Messages)+len(payload.Tools)) / 500; a.bytesPerToken != want {
		t.Fatal(a.bytesPerToken, want)
	}
	unchanged, _ := json.Marshal(history)
	if string(original) != string(unchanged) {
		t.Error("changed original history")
	}
}

func TestFoldRollback(t *testing.T) {
	history := toolStep(1, strings.Repeat("a", 300))
	for range 2 {
		history = append(history, toolStep(1, "recent")...)
	}
	before, _ := json.Marshal(history)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "failed", 500)
	}))
	defer srv.Close()
	a := agent{folding: defaultFolding(), history: history, url: srv.URL, steps: 1, contextSize: 100}
	if _, err := a.turn(context.Background(), "now"); err == nil {
		t.Fatal("expected API error")
	}
	after, _ := json.Marshal(a.history)
	if string(before) != string(after) {
		t.Error("failed turn committed folded history")
	}
}
