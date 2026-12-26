package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadFile(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "root")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	write := func(name, data string) {
		if err := os.WriteFile(filepath.Join(root, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("text", "\ufeff猫\r\nabc\nlast")
	write("binary", "a\x00")
	write("bad", "\xff")
	write("long", strings.Repeat("a", 70000)+"\nok")
	write("../outside", "private")
	invoke := func(input string, args ...string) (string, error) {
		var out strings.Builder
		err := run(append([]string{"--root", root}, invokeTool("read", args)...), strings.NewReader(input), &out)
		return out.String(), err
	}
	for _, name := range []string{"read_source", "read_docs"} {
		data, err := invoke("", "--name", name, "--description", "説明", "describe")
		var d struct{ Name, Description string }
		if err != nil || json.Unmarshal([]byte(data), &d) != nil || d.Name != name || d.Description != "説明" {
			t.Fatal(data, err)
		}
	}
	for input, want := range map[string]string{
		`{"path":"text"}`:                      "1: 猫\n2: abc\n3: last\n",
		`{"path":"text","offset":2,"limit":1}`: "2: abc\n[More lines available. Next offset: 3]\n",
		`{"path":"text","offset":3,"limit":1}`: "3: last\n",
		`{"path":"text","offset":4}`:           "",
		`{"path":"long","offset":2}`:           "2: ok\n",
	} {
		if got, err := invoke(input, "call"); err != nil || got != want {
			t.Errorf("%s got %q, %v", input, got, err)
		}
	}
	if got, err := invoke(`{"path":"text"}`, "--max-bytes", "7", "call"); err != nil || got != "1: 猫\n[More lines available. Next offset: 2]\n" {
		t.Error(got, err)
	}
	abs, _ := json.Marshal(readRequest{filepath.Join(root, "text"), 1, 1})
	for _, input := range []string{string(abs), `{"path":"../outside"}`, `{"path":"."}`, `{"path":"binary"}`, `{"path":"bad"}`, `{"path":"long"}`, `{"path":"text","limit":0}`, `{"path":"text","offset":-1}`, `{"path":"text","root":".."}`, `{}`} {
		if got, err := invoke(input, "call"); err == nil || got != "" {
			t.Error(input, got, err)
		}
	}
	t.Run("escape", func(t *testing.T) {
		if err := os.Symlink(filepath.Join("..", "outside"), filepath.Join(root, "link")); err != nil {
			t.Skip(err)
		}
		if got, err := invoke(`{"path":"link"}`, "call"); err == nil || got != "" {
			t.Error(got, err)
		}
	})
}
