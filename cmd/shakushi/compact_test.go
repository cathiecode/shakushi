package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestSummaryCLI(t *testing.T) {
	for _, test := range []struct {
		steps    int
		override bool
		want     string
	}{
		{3, true, "normal summary normal "}, {3, false, "normal summary normal "}, {2, false, "normal normal "},
	} {
		var requests string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var body struct {
				Messages []struct{ Role, Content string }
				Tools    []object
				Effort   string `json:"reasoning_effort"`
				Seed     int64
				Options  json.RawMessage
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
				return
			}
			if body.Effort != "high" || body.Seed != 9007199254740993 || string(body.Options) != `{"flags":[false,null]}` {
				t.Error("additional parameters missing or altered")
			}
			m := body.Messages
			if len(body.Tools) == 0 {
				requests += "summary "
				want := "config"
				if test.override {
					want = "cli"
				}
				if len(m) != 2 || m[0].Content != want || !strings.Contains(m[1].Content, "demo") {
					t.Error(m)
				}
				fmt.Fprint(w, `{"usage":{"prompt_tokens":999999},"choices":[{"message":{"role":"assistant","content":"progress"}}]}`)
				return
			}
			requests += "normal "
			if len(m) == 2 {
				fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","tool_calls":[{"id":"abc","type":"function","function":{"name":"demo","arguments":"{\"x\":1}"}}]}}]}`)
				return
			}
			if test.steps == 3 && (len(m) != 3 || m[0].Content != "system" || m[1].Content != "ask" || m[2].Content != "[Conversation summary]\nprogress") {
				t.Error(m)
			}
			fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"done"}}]}`)
		}))
		cfg := object{
			"inference": object{"base_url": srv.URL, "model": "test", "api_key": "",
				"additional_params": object{"reasoning_effort": "high", "seed": int64(9007199254740993), "options": object{"flags": []any{false, nil}}}},
			"system": "system", "compaction": object{"context_size": 10, "keep_steps": 0, "summary_prompt": "config"},
			"max_steps": test.steps, "tools": [][]string{{os.Args[0], "helper", "a b"}},
		}
		data, _ := json.Marshal(cfg)
		path := filepath.Join(t.TempDir(), "agent.json")
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		args := []string{"cli", "--config", path, "-c", "ask"}
		if test.override {
			args = append(args, "--summary-prompt", "cli")
		}
		out, err := exec.Command(os.Args[0], args...).CombinedOutput()
		srv.Close()
		if err != nil || requests != test.want {
			t.Fatal(err, requests, string(out))
		}
	}
}

func TestSummaryFallback(t *testing.T) {
	for _, reply := range []string{"error", "", strings.Repeat("big", 500)} {
		var sequence string
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var b struct{ Tools []object }
			json.NewDecoder(r.Body).Decode(&b)
			if len(b.Tools) > 0 {
				sequence += "N"
				fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"ok"}}]}`)
				return
			}
			sequence += "S"
			if reply == "error" {
				http.Error(w, "failed", 400)
				return
			}
			fmt.Fprintf(w, `{"usage":{"prompt_tokens":123},"choices":[{"message":{"role":"assistant","content":%q}}]}`, reply)
		}))
		a := agent{url: srv.URL, contextSize: 20, bytesPerToken: 2, steps: 2, summaryThreshold: 0.8, folding: defaultFolding(), defs: []object{{}}, history: []any{object{"role": "user", "content": "original"}}}
		for range 4 {
			if _, err := a.turn(context.Background(), "ask"); err != nil {
				t.Fatal(err)
			}
		}
		srv.Close()
		if sequence != "SNNNSN" || a.bytesPerToken != 2 || len(a.history) != 9 {
			t.Fatal(sequence, a.bytesPerToken, len(a.history))
		}
	}
}

func TestSummarySource(t *testing.T) {
	for _, over := range []bool{true, false} {
		h := []any{object{"role": "user", "content": strings.Repeat("a", 5000)}}
		h = append(h, toolStep(1, strings.Repeat("x", 100))...)
		h = append(h, toolStep(2, "recent")...)
		h = append(h, object{"role": "user", "content": "current"})
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var body struct{ Messages []struct{ Content string } }
			json.NewDecoder(r.Body).Decode(&body)
			transcript := body.Messages[1].Content
			if strings.Contains(transcript, foldedOutput) != over || strings.Contains(transcript, "recent") || strings.Contains(transcript, "current") {
				t.Error("wrong summary source")
			}
			fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"notes"}}]}`)
		}))
		a := agent{url: srv.URL, steps: 2, folding: foldConfig{0.6, 0.4, 1}, summaryThreshold: 0.8}
		size, _ := a.inputSize(h)
		a.contextSize = size/2 + 20
		if over {
			a.contextSize = 100
		}
		step := 1
		result, _, err := a.compact(context.Background(), h, &step)
		srv.Close()
		if err != nil || step != 2 || len(result) != 5 || result[4].(object)["content"] != "recent" {
			t.Fatal(err, step, len(result))
		}
	}
}
