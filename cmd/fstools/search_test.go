package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestSearch(t *testing.T) {
	root := t.TempDir()
	for name, data := range map[string]string{
		".hidden/a.go": "no\r\nCat. cat.\r\ncat1\n",
		".gitignore":   "*.go",
		"b.go":         "cat.\ncat2",
		"c.txt":        "cat.",
		"skip/a.go":    "cat.",
		"nul.go":       "cat.\n\x00",
		"bad.go":       "cat.\n\xff",
		"large.go":     strings.Repeat("cat.", 100),
	} {
		file := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	call := func(input string, flags ...string) string {
		t.Helper()
		var buf bytes.Buffer
		args := append([]string{"--root", root, "--max-file-bytes", "64"}, flags...)
		if err := run(append(args, "search", "call"), strings.NewReader(input), &buf); err != nil {
			t.Fatal(err)
		}
		return buf.String()
	}
	const filter = `{"query":"cat.","ignoreCase":true,"include":["*.go"],"exclude":["skip"]`
	first := call(filter + `,"limit":1}`)
	if first != ".hidden/a.go:2: Cat. cat.\n[More matches available. Next offset: 2]\n" {
		t.Fatal(first)
	}
	if got := call(filter+`}`, "--max-bytes", "26"); got != first {
		t.Fatal(got)
	}
	if got := call(filter + `,"offset":2}`); got != "b.go:1: cat.\n[Skipped files: 3]\n" {
		t.Fatal(got)
	}
	if got := call(`{"query":"^cat[0-9]$","regex":true,"path":".hidden"}`); got != ".hidden/a.go:3: cat1\n" {
		t.Fatal(got)
	}
	key := func(input string) string {
		header, _, _ := strings.Cut(call(input, "--observe"), "\n")
		if !strings.Contains(header, "Shakushi-Observation-Key: search:") {
			t.Fatal(header)
		}
		return header
	}
	if key(filter+`}`) != key(filter+`,"offset":1}`) || key(filter+`}`) == key(filter+`,"offset":2}`) {
		t.Fatal("wrong page key")
	}
	for _, input := range []string{`{}`, `{"query":"x","path":".."}`, `{"query":"[","regex":true}`, `{"query":"x","include":["["]}`, `{"query":"x","offset":0}`, `{"query":"x"} {}`} {
		if run([]string{"--root", root, "search", "call"}, strings.NewReader(input), &bytes.Buffer{}) == nil {
			t.Error(input)
		}
	}
}

func TestClip(t *testing.T) {
	for i := 0; i <= 20; i++ {
		prefix := strings.Repeat("あ", i)
		line := []byte(prefix + "🐈" + strings.Repeat("い", 20-i))
		for n := 10; n <= len(line); n++ {
			got := clip(line, len(prefix), len(prefix)+4, n)
			if len(got) > n || !utf8.Valid(got) || !bytes.Contains(got, []byte("🐈")) {
				t.Fatalf("i=%d n=%d got=%q", i, n, got)
			}
		}
	}
	if got := string(clip([]byte("0123456789abcdefghij"), 6, 19, 10)); got != "...6789..." {
		t.Fatal(got)
	}
}
