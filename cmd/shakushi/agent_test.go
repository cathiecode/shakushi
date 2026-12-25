package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func (a *agent) mustCall(t *testing.T, name, args string) toolResult {
	t.Helper()
	out, err := a.call(t.Context(), name, args)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestMain(m *testing.M) {
	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "interrupt-helper":
			conn, err := net.DialTimeout("tcp", os.Args[2], 5*time.Second)
			if err != nil {
				os.Exit(1)
			}
			defer conn.Close()
			conn.SetDeadline(time.Now().Add(10 * time.Second))
			fmt.Print("uncommitted")
			_, _ = io.Copy(conn, conn)
			return
		case "image-helper":
			fmt.Println(attachmentHeader, jpegPrefix+strings.Repeat("A", limit+4))
			fmt.Print("caption")
			return
		case "observation-helper":
			observationHelper()
			return
		case "cli":
			os.Args = os.Args[1:]
			os.Exit(run())
		case "helper":
			if os.Getenv("OPENAI_API_KEY") != "" || len(os.Args) != 4 || os.Args[2] != "a b" {
				os.Exit(4)
			}
			switch os.Args[3] {
			case "describe":
				fmt.Print(`{"name":"demo","parameters":{"type":"object"}}`)
			case "call":
				input, _ := io.ReadAll(os.Stdin)
				if string(input) != "{\"x\":1}\n" {
					os.Exit(5)
				}
				fmt.Fprint(os.Stderr, "diagnostic")
				fmt.Print("result")
				os.Exit(1)
			}
			return
		}
	}
	os.Exit(m.Run())
}

func TestInterruptAbandonsToolResult(t *testing.T) {
	ln, err := net.ListenTCP("tcp4", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() {
		cmd := toolCommand{os.Args[0], "interrupt-helper", ln.Addr().String()}
		out, diag, err := cmd.run(ctx, "call", "{}", 10*time.Second, nil)
		if out.text() != "" || diag != "" {
			t.Error("interrupted output was returned")
		}
		done <- err
	}()
	ln.SetDeadline(time.Now().Add(5 * time.Second))
	conn, err := ln.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	cancel()
	select {
	case err := <-done:
		if err != context.Canceled {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("interrupt waited for the tool")
	}
	// A signal directed only at the harness must not kill the tool.
	conn.SetDeadline(time.Now().Add(2 * time.Second))
	if _, err := conn.Write([]byte("ok")); err != nil {
		t.Fatal(err)
	}
	var reply [2]byte
	if _, err := io.ReadFull(conn, reply[:]); err != nil || string(reply[:]) != "ok" {
		t.Fatalf("tool stopped after interrupt: %v", err)
	}
}

func TestCLIValidation(t *testing.T) {
	for _, tc := range []struct{ arg, want string }{
		{"--max-steps=0", "--max-steps must be at least 1"},
		{"--tool-timeout=-1", "--tool-timeout must be at least 1 second"},
		{"--tool-timeout=9223372037", "--tool-timeout must not exceed 9223372036 seconds"},
	} {
		cmd := exec.Command(os.Args[0], "cli", tc.arg)
		out, err := cmd.CombinedOutput()
		if err == nil || cmd.ProcessState.ExitCode() != 2 || !strings.Contains(string(out), tc.want) {
			t.Errorf("%s: got %q (%v)", tc.arg, out, err)
		}
	}
}

func TestPromptFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "review task.md")
	const prompt = "レビューして\n詳細も記載"
	if err := os.WriteFile(path, []byte(prompt), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OPENAI_MODEL", "test")
	t.Setenv("OPENAI_API_KEY", "")
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{path, path}, "at most one prompt file"},
		{[]string{"-c", "ask", path}, "cannot combine -c"},
		{[]string{path + ".missing"}, "cannot read prompt file"},
	} {
		cmd := exec.Command(os.Args[0], append([]string{"cli"}, tc.args...)...)
		out, err := cmd.CombinedOutput()
		if err == nil || cmd.ProcessState.ExitCode() != 2 || !strings.Contains(string(out), tc.want) {
			t.Errorf("%v: got %q (%v)", tc.args, out, err)
		}
	}
	for _, input := range []string{"", "diff\n"} {
		want := prompt
		if input != "" {
			want += "\n\n" + input
		}
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			var body struct {
				Messages []struct{ Role, Content string }
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Messages) != 1 || body.Messages[0].Role != "user" || body.Messages[0].Content != want {
				t.Errorf("messages: %v (%v)", body.Messages, err)
			}
			fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"done"}}]}`)
		}))
		t.Setenv("OPENAI_BASE_URL", srv.URL)
		cmd := exec.Command(os.Args[0], "cli", path)
		cmd.Stdin = strings.NewReader(input)
		out, err := cmd.CombinedOutput()
		srv.Close()
		if err != nil || string(out) != "done\n" {
			t.Fatal(string(out), err)
		}
	}
}

func TestTimestamp(t *testing.T) {
	dir := t.TempDir()
	config := filepath.Join(dir, "config.json")
	path := filepath.Join(dir, "PROMPT.md")
	if err := os.WriteFile(config, []byte(`{"timestamp":true,"system":"system"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("file"), 0600); err != nil {
		t.Fatal(err)
	}
	start := time.Now().Truncate(time.Second)
	var first string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct{ Role, Content string }
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		m := body.Messages
		if len(m) < 2 || m[0].Content != "system" || m[1].Role != "user" {
			t.Errorf("unexpected messages: %v", m)
			return
		}
		if len(m) == 2 {
			first = m[1].Content
			line, prompt, _ := strings.Cut(first, "\n")
			stamp, err := time.Parse("["+time.RFC3339+"]", line)
			if err != nil || stamp.Before(start) || stamp.After(time.Now()) || line != "["+stamp.Local().Format(time.RFC3339)+"]" || prompt != "file\n\nstdin\n" {
				t.Errorf("unexpected prompt %q", first)
			}
			fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","tool_calls":[{"id":"a","function":{"name":"unknown","arguments":"{}"}}]}}]}`)
			return
		}
		if len(m) != 4 || m[1].Content != first || m[3].Content != "Error: unknown tool unknown" {
			t.Errorf("unexpected follow-up: %v", m)
		}
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"done"}}]}`)
	}))
	defer srv.Close()
	t.Setenv("OPENAI_BASE_URL", srv.URL)
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("OPENAI_MODEL", "test")
	cmd := exec.Command(os.Args[0], "cli", "--config", config, path)
	cmd.Stdin = strings.NewReader("stdin\n")
	if out, err := cmd.CombinedOutput(); err != nil || string(out) != "done\n" {
		t.Fatal(string(out), err)
	}
}

func TestTimestampFlag(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(`{"timestamp":true}`), 0600); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct{ Messages []struct{ Content string } }
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Messages) != 1 {
			t.Errorf("unexpected request: %v %v", body, err)
			return
		}
		json.NewEncoder(w).Encode(object{"choices": []object{{"message": object{"role": "assistant", "content": body.Messages[0].Content}}}})
	}))
	defer srv.Close()
	t.Setenv("OPENAI_BASE_URL", srv.URL)
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("OPENAI_MODEL", "test")
	out, err := exec.Command(os.Args[0], "cli", "--timestamp", "-c", "ask").CombinedOutput()
	line, rest, _ := strings.Cut(string(out), "\n")
	if _, parseErr := time.Parse("["+time.RFC3339+"]", line); err != nil || parseErr != nil || rest != "ask\n" {
		t.Fatalf("--timestamp: %q (%v)", out, err)
	}
	out, err = exec.Command(os.Args[0], "cli", "--config", path, "--timestamp=false", "-c", "ask").CombinedOutput()
	if err != nil || string(out) != "ask\n" {
		t.Fatalf("--timestamp=false: %q (%v)", out, err)
	}
}

func TestCLI(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Role, Content string
				ID            string `json:"tool_call_id"`
			}
			Tools []object
		}
		if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer test" || json.NewDecoder(r.Body).Decode(&body) != nil || len(body.Tools) != 1 {
			t.Error("bad request")
			w.WriteHeader(400)
			return
		}
		switch len(body.Messages) {
		case 1:
			if body.Messages[0].Content != "ask\n\ndata" {
				t.Error(body.Messages)
			}
			fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","tool_calls":[{"id":"abc","type":"function","function":{"name":"demo","arguments":"{\n \"x\": 1}"}}]}}]}`)
		case 3:
			msg := body.Messages[2]
			if msg.Role != "tool" || msg.ID != "abc" || !strings.Contains(msg.Content, "result\n[stderr]\ndiagnostic") || !strings.HasPrefix(msg.Content, "Error:") {
				t.Error(msg)
			}
			fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"done"}}]}`)
		default:
			t.Error(body.Messages)
		}
	}))
	defer srv.Close()
	t.Setenv("OPENAI_BASE_URL", srv.URL+"/v1/")
	t.Setenv("OPENAI_API_KEY", "test")
	t.Setenv("OPENAI_MODEL", "test")
	exe, _ := os.Executable()
	cmd := exec.Command(exe, "cli", "--tool", `"`+exe+`" helper "a b"`, "-c", "ask")
	cmd.Stdin = strings.NewReader("data")
	var diag strings.Builder
	cmd.Stderr = &diag
	out, err := cmd.Output()
	if err != nil || string(out) != "done\n" || diag.String() != "diagnostic" {
		t.Fatal(err, string(out), diag.String())
	}
}

func TestLimits(t *testing.T) {
	var b capped
	io.Copy(&b, strings.NewReader(strings.Repeat("a", limit+10)))
	if !b.truncated || b.buf.Len() != limit {
		t.Fatal("output cap")
	}
	a := agent{steps: 1, tools: map[string]Tool{"demo": nil}}
	if !strings.HasPrefix(a.mustCall(t, "demo", "[]").text, "Error:") {
		t.Fatal("bad arguments")
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","tool_calls":[{"id":"a","function":{"name":"unknown","arguments":"{}"}}]}}]}`)
	}))
	defer srv.Close()
	a.url = srv.URL
	if _, err := a.turn(context.Background(), "ask"); err != errSteps || len(a.history) != 0 {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := (toolCommand{os.Args[0]}).run(ctx, "call", "{}", time.Second, nil); err != context.Canceled {
		t.Fatal(err)
	}
}
