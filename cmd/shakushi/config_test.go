package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestConfigDir(t *testing.T) {
	t.Chdir(t.TempDir())
	dir := "agent files"
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "agent.json")
	data := `{
		"tools":[["${configDir}/bin/tool","--root","${configDir}/workspace","--dir=${configDir}"],["read_file","--root",".","${HOME}"]],
		"observation":{"db":"${configDir}/obs.db"},
		"system":"${configDir}",
		"compaction":{"summary_prompt":"${configDir}"}
	}`
	if err := os.WriteFile(path, []byte(data), 0600); err != nil {
		t.Fatal(err)
	}
	base, err := filepath.Abs(dir)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := loadConfig(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Tools[0][0] != base+"/bin/tool" || cfg.Tools[0][2] != base+"/workspace" || cfg.Tools[0][3] != "--dir="+base || cfg.Observation.DB != base+"/obs.db" {
		t.Fatal(cfg.Tools, cfg.Observation.DB)
	}
	if cfg.Tools[1][0] != "read_file" || cfg.Tools[1][2] != "." || cfg.Tools[1][3] != "${HOME}" || *cfg.System != "${configDir}" || cfg.Compaction.SummaryPrompt != "${configDir}" {
		t.Fatal("unexpected expansion")
	}
	cfg, err = loadConfig(path, []string{"cli --root ${configDir}"})
	if err != nil || cfg.Tools[0][2] != "${configDir}" || cfg.Observation.DB != base+"/obs.db" {
		t.Fatal(err, cfg.Tools)
	}
}

func TestLiteralSystem(t *testing.T) {
	t.Chdir(t.TempDir())
	path := filepath.Join(t.TempDir(), "config.json")
	for _, tc := range []struct {
		config, want string
		cli          []string
	}{
		{`{}`, "", nil},
		{`{"system":"設定\n本文"}`, "設定\n本文", nil},
		{`{"observation":{"db":"obs.db"}}`, defaultObservationPrompt, nil},
		{`{"observation":{"db":"obs.db"},"system":"設定\n本文"}`, "設定\n本文", nil},
		{`{"observation":{"db":"obs.db"},"system":""}`, "", nil},
		{`{"observation":{"db":"obs.db"},"system":"設定"}`, "system.md", []string{"--system", "system.md"}},
		{`{"observation":{"db":"obs.db"},"system":"設定"}`, "", []string{"--system", ""}},
	} {
		if err := os.WriteFile(path, []byte(tc.config), 0600); err != nil {
			t.Fatal(err)
		}
		want := tc.want
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var request struct {
				Messages []struct{ Role, Content string }
			}
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Error(err)
			}
			m := request.Messages
			if want == "" {
				if len(m) != 1 || m[0].Role != "user" {
					t.Error(m)
				}
			} else if len(m) != 2 || m[0].Role != "system" || m[0].Content != want {
				t.Error(m)
			}
			w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"ok"}}]}`))
		}))
		defer srv.Close()
		t.Setenv("OPENAI_BASE_URL", srv.URL)
		t.Setenv("OPENAI_MODEL", "test")
		t.Setenv("OPENAI_API_KEY", "")
		args := []string{"cli", "--config", path, "-c", "ask"}
		args = append(args, tc.cli...)
		if out, err := exec.Command(os.Args[0], args...).CombinedOutput(); err != nil {
			t.Fatal(err, string(out))
		}
	}
}

func TestModelFlag(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Model string }
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Model != "cli-model" {
			t.Errorf("model = %q, decode error = %v", body.Model, err)
		}
		w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"ok"}}]}`))
	}))
	defer srv.Close()
	t.Setenv("OPENAI_BASE_URL", srv.URL)
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("OPENAI_MODEL", "env")
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{"inference":{"model":"configured"}}`), 0600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(os.Args[0], "cli", "--model", "cli-model", "--config", path, "-c", "ask").CombinedOutput(); err != nil {
		t.Fatal(err, string(out))
	}
	if out, err := exec.Command(os.Args[0], "cli", "--config", path, "--model=", "-c", "ask").CombinedOutput(); err == nil || !strings.Contains(string(out), "set --model") {
		t.Fatal(err, string(out))
	}
}

func TestAPIConfig(t *testing.T) {
	for _, tc := range []struct {
		name, key, auth string
		same            bool
	}{
		{"explicit", `,"api_key":"configured"`, "Bearer configured", false},
		{"different endpoint", "", "", false},
		{"inherit", "", "Bearer env", true},
		{"disable", `,"api_key":""`, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body struct{ Model string }
				if json.NewDecoder(r.Body).Decode(&body) != nil || body.Model != "configured" || r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != tc.auth {
					t.Error("unexpected API request")
				}
				w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"ok"}}]}`))
			}))
			defer srv.Close()
			t.Setenv("OPENAI_MODEL", "env")
			t.Setenv("OPENAI_API_KEY", "env")
			t.Setenv("OPENAI_BASE_URL", "http://127.0.0.1:1")
			if tc.same {
				t.Setenv("OPENAI_BASE_URL", srv.URL+"/v1")
			}
			path := filepath.Join(t.TempDir(), "config.json")
			data := `{"inference":{"type":"openai-chat-completions","model":"configured","base_url":"` + srv.URL + `/v1/"` + tc.key + `}}`
			if err := os.WriteFile(path, []byte(data), 0600); err != nil {
				t.Fatal(err)
			}
			if out, err := exec.Command(os.Args[0], "cli", "--config", path, "-c", "ask").CombinedOutput(); err != nil {
				t.Fatal(err, string(out))
			}
		})
	}
}

func TestNestedSettings(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	load := func(data string) (config, error) {
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
		return loadConfig(path, nil)
	}
	cfg, err := load(`{}`)
	if cfg.Inference.Type != "openai-chat-completions" || len(cfg.Inference.AdditionalParams) != 0 {
		t.Fatal("unexpected inference defaults")
	}
	for _, key := range []string{"model", "tools", "messages", "stream"} {
		if _, err := load(`{"inference":{"additional_params":{"` + key + `":null}}}`); err == nil {
			t.Errorf("accepted reserved key %s", key)
		}
	}
	for _, invalid := range []string{`{"model":"old"}`, `{"api_key":"old"}`, `{"base_url":"old"}`, `{"inference":{"type":"unknown"}}`, `{"inference":{"additional_params":[]}}`} {
		if _, err := load(invalid); err == nil {
			t.Errorf("accepted %s", invalid)
		}
	}
	if err != nil || cfg.Compaction.ContextSize != 0 || cfg.Observation.DB != "" {
		t.Fatal("features should default to disabled", err)
	}
	cfg, err = load(`{"compaction":{"context_size":32768},"observation":{"db":"test.db"}}`)
	if err != nil || cfg.Compaction.ContextSize != 32768 || cfg.Compaction.SummaryThreshold != 0.8 || cfg.Observation != (observationConfig{"test.db", 604800, 1000}) {
		t.Fatal("nested defaults", err)
	}
	for _, invalid := range []string{`{"context_size":42}`, `{"observation_db":"old.db"}`, `{"summary_prompt":"old"}`, `{"observation":{"max_age":0}}`, `{"compaction":{"unknown":1}}`, `{"observation":{"observation_db":"old.db"}}`} {
		if _, err := load(invalid); err == nil {
			t.Errorf("accepted %s", invalid)
		}
	}
}
