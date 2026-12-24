package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDirectory(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{".hidden", "a/b/c/file", "a/d", "a/temp.exe", "temp.exe", "z"} {
		file := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	invoke := func(input string, args ...string) (string, error) {
		var buf strings.Builder
		err := run(append([]string{"--root", root}, args...), strings.NewReader(input), &buf)
		return buf.String(), err
	}
	data, err := invoke("", "--name", "docs", "--description", "test", "--max-depth", "6", "describe")
	var def struct {
		Name, Description string
		Parameters        struct {
			Properties struct{ Depth struct{ Maximum int } }
		}
	}
	if err != nil || json.Unmarshal([]byte(data), &def) != nil || def.Name != "docs" || def.Description != "test" || def.Parameters.Properties.Depth.Maximum != 6 {
		t.Fatal(data, err)
	}
	for input, want := range map[string]string{
		`{}`:                              ".hidden\na/\ntemp.exe\nz\n",
		`{"depth":3,"exclude":["*.exe"]}`: ".hidden\na/\na/b/\na/b/c/\na/d\nz\n",
		`{"depth":3,"exclude":["b","*.exe"],"offset":2,"limit":2}`: "a/\na/d\n[More entries available. Next offset: 4]\n",
		`{"depth":3,"exclude":["b","*.exe"],"offset":4,"limit":1}`: "z\n",
		`{"path":"a","exclude":["*.EXE"]}`:                         "a/b/\na/d\na/temp.exe\n",
		`{"path":"a/b/c","exclude":["a"]}`:                         "a/b/c/file\n",
		`{"offset":99}`:                                            "",
	} {
		if got, err := invoke(input, "call"); err != nil || got != want {
			t.Errorf("%s got %q, %v", input, got, err)
		}
	}
	if got, err := invoke("{}", "--max-bytes", "8", "call"); err != nil || got != ".hidden\n[More entries available. Next offset: 2]\n" {
		t.Fatal(got, err)
	}
	for _, input := range []string{`null`, `{}{}`, `{"depth":4}`, `{"depth":0}`, `{"offset":0}`, `{"limit":-1}`, `{"path":".."}`, `{"path":"z"}`, `{"exclude":["["]}`, `{"other":1}`} {
		if _, err := invoke(input, "call"); err == nil {
			t.Error(input)
		}
	}
	t.Run("symlink", func(t *testing.T) {
		if err := os.Symlink(filepath.Join(root, "a"), filepath.Join(root, "link")); err != nil {
			t.Skip(err)
		}
		if got, err := invoke(`{"depth":3,"exclude":["a","*.exe",".hidden"]}`, "call"); err != nil || got != "link@\nz\n" {
			t.Fatal(got, err)
		}
		if _, err := invoke(`{"path":"link/b"}`, "call"); err == nil {
			t.Error("followed symlink")
		}
	})
}
