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
	"time"
)

func TestAttachmentConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.json")
	for _, tc := range []struct {
		input   string
		want    *attachmentConfig
		invalid bool
	}{
		{`{}`, nil, false},
		{`{"experimental":{"attachments":{}}}`, &attachmentConfig{1 << 20, 4 << 20}, false},
		{`{"experimental":{"attachments":{"max_bytes":8,"max_total_bytes":10}}}`, &attachmentConfig{8, 10}, false},
		{`{"experimental":{"attachments":{"max_bytes":8,"max_total_bytes":7}}}`, nil, true},
	} {
		if err := os.WriteFile(path, []byte(tc.input), 0600); err != nil {
			t.Fatal(err)
		}
		cfg, err := loadConfig(path, nil)
		got := cfg.Experimental.Attachments
		if (err != nil) != tc.invalid || err == nil && ((got == nil) != (tc.want == nil) || got != nil && *got != *tc.want) {
			t.Errorf("%s: got %v, %v", tc.input, got, err)
		}
	}
}

func TestAttachmentLines(t *testing.T) {
	const line = attachmentHeader + " " + jpegPrefix + "AAAA"
	for _, tc := range []struct {
		input   string
		invalid bool
	}{
		{line + "\r\ncaption\n" + line, false},
		{line + "\ncaption\n" + line + "A", true},
		{attachmentHeader + " data:image/png;base64,AAAA\ncaption\n", true},
	} {
		w := execOutput{remaining: 8}
		for i := range len(tc.input) {
			w.Write([]byte{tc.input[i]})
		}
		w.finishLine(false)
		if w.text() != "caption\n" || (w.problem != "") != tc.invalid || !tc.invalid && len(w.images) != 2 {
			t.Errorf("text=%q problem=%s images=%d", w.text(), w.problem, len(w.images))
		}
	}
}

func TestAttachmentTurn(t *testing.T) {
	ctx := context.Background()
	photo := &execTool{command: toolCommand{os.Args[0], "image-helper"}, timeout: 5 * time.Second}
	a := agent{tools: map[string]Tool{"photo": photo}, steps: 2}
	if out := a.mustCall(t, "photo", "{}"); out.text != "caption\n[Attachments disabled]" || len(out.images) != 0 {
		t.Fatal("disabled attachment leaked or displaced text")
	}
	a.attachments = &attachmentConfig{4, 4}
	photo.attachments = a.attachments
	if out := a.mustCall(t, "photo", "{}"); !strings.HasPrefix(out.text, "Error: attachment byte limit exceeded") || len(out.images) != 0 || len(out.text) > 100 {
		t.Fatal("over-limit attachment leaked")
	}
	a.attachments = &attachmentConfig{limit + 4, 2 * (limit + 4)}
	photo.attachments = a.attachments
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Role    string
				Content json.RawMessage
			}
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			return
		}
		m := body.Messages
		if len(m) == 1 {
			fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","tool_calls":[{"id":"a","function":{"name":"photo","arguments":"{}"}},{"id":"b","function":{"name":"photo","arguments":"{}"}}]}}]}`)
			return
		}
		if len(m) != 5 || m[2].Role != "tool" || m[3].Role != "tool" || m[4].Role != "user" {
			t.Error("unexpected message order")
			return
		}
		var parts []struct {
			Text  string
			Image struct{ URL string } `json:"image_url"`
		}
		if json.Unmarshal(m[4].Content, &parts) != nil || len(parts) != 4 {
			t.Error("missing image parts")
			return
		}
		for i, id := range []string{"a", "b"} {
			if !strings.Contains(parts[2*i].Text, "call "+id+" ") || parts[2*i+1].Image.URL != jpegPrefix+strings.Repeat("A", limit+4) || len(m[2+i].Content) > 100 {
				t.Error("incorrect image association")
			}
		}
		fmt.Fprint(w, `{"choices":[{"message":{"role":"assistant","content":"done"}}]}`)
	}))
	defer srv.Close()
	a.url = srv.URL
	if answer, err := a.turn(ctx, "look"); err != nil || answer != "done" {
		t.Fatal(err)
	}
	data, err := json.Marshal(a.history)
	if err != nil || len(a.history) != 5 || strings.Contains(string(data), jpegPrefix) {
		t.Fatal("image leaked into transcript")
	}
	copyHistory := append([]any(nil), a.history...)
	trimImages(copyHistory, limit+4)
	wire, _ := imageMessages(copyHistory)
	if len(wire) != 6 || len(wire[4].(object)["content"].([]object)) != 2 || len(a.history[2].(object)["content"].(toolResult).images) != 1 {
		t.Fatal("incorrect eviction or history mutated")
	}
}
