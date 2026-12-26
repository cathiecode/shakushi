package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEdit(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "file")
	var out strings.Builder
	if err := run([]string{"--root", root, "edit", "describe"}, nil, &out); err != nil || !json.Valid([]byte(out.String())) {
		t.Fatal(err, out.String())
	}
	for _, tc := range []struct {
		name, before, input, want string
		fail                      bool
	}{
		{"first", "a\nb\n", `1,"old":[],"new":["first"]`, "first\na\nb\n", false},
		{"append", "a\nb", `3,"old":[],"new":["","last"]`, "a\nb\n\nlast", false},
		{"empty", "", `1,"old":[],"new":["猫"]`, "猫", false},
		{"empty line", "", `1,"old":[],"new":[""]`, "\n", false},
		{"replace", "\ufeffa\r\na\r\nb\r\n", `2,"old":["a","b"],"new":["x","y"]`, "\ufeffa\r\nx\r\ny\r\n", false},
		{"delete", "a\nb\nc", `2,"old":["b"],"new":[]`, "a\nc", false},
		{"delete all", "a\n", `1,"old":["a"],"new":[]`, "", false},
		{"mismatch", "a\n b", `2,"old":["b"],"new":[]`, "", true},
		{"other line", "a\nb", `2,"old":["a"],"new":[]`, "", true},
		{"past end", "a\n", `3,"old":[],"new":["x"]`, "", true},
		{"missing", "a", `1,"old":["a"]`, "", true},
		{"null", "a", `1,"old":["a"],"new":[null]`, "", true},
		{"newline", "a", `1,"old":[],"new":["x\ny"]`, "", true},
		{"too large", "a", `1,"old":[],"new":["1234567890123456"]`, "", true},
		{"binary", "a\x00", `1,"old":[],"new":["a"]`, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(file, []byte(tc.before), 0600); err != nil {
				t.Fatal(err)
			}
			input := `{"path":"file","line":` + tc.input + "}"
			err := run([]string{"--root", root, "--max-bytes", "16", "edit", "call"}, strings.NewReader(input), &out)
			if (err != nil) != tc.fail {
				t.Fatalf("unexpected result: %v", err)
			}
			want := tc.want
			if tc.fail {
				want = tc.before
			}
			if got, err := os.ReadFile(file); err != nil || string(got) != want {
				t.Fatalf("got %q, want %q: %v", got, want, err)
			}
		})
	}
}
