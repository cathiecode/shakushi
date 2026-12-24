package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestLiteralSystem(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	for _, tc := range []struct {
		config, want string
		cli          []string
	}{
		{`{}`, "", nil},
		{`{"system":"設定\n本文"}`, "設定\n本文", nil},
		{`{"observation_db":"obs.db"}`, defaultObservationPrompt, nil},
		{`{"observation_db":"obs.db","system":"設定\n本文"}`, "設定\n本文", nil},
		{`{"observation_db":"obs.db","system":""}`, "", nil},
		{`{"observation_db":"obs.db","system":"設定"}`, "system.md", []string{"--system", "system.md"}},
		{`{"observation_db":"obs.db","system":"設定"}`, "", []string{"--system", ""}},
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
			data := `{"model":"configured","base_url":"` + srv.URL + `/v1/"` + tc.key + `}`
			if err := os.WriteFile(path, []byte(data), 0600); err != nil {
				t.Fatal(err)
			}
			if out, err := exec.Command(os.Args[0], "cli", "--config", path, "-c", "ask").CombinedOutput(); err != nil {
				t.Fatal(err, string(out))
			}
		})
	}
}
