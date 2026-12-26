package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDirectory(t *testing.T) {
	root := t.TempDir()
	const meta = "\t3\t2025-01-02T03:04:05Z\n"
	stamp := time.Date(2025, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, name := range []string{".hidden", "a/b/c/file", "a/d", "a/temp.exe", "temp.exe", "z"} {
		file := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte("abc"), 0600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(file, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	invoke := func(input string, args ...string) (string, error) {
		var buf strings.Builder
		err := run(append([]string{"--root", root}, invokeTool("list", args)...), strings.NewReader(input), &buf)
		return buf.String(), err
	}
	data, err := invoke("", "--name", "docs", "--description", "test", "--max-depth", "6", "describe")
	var def struct {
		Name, Description string
		Parameters        struct {
			Properties struct{ Depth struct{ Maximum int } }
		}
	}
	if err != nil || json.Unmarshal([]byte(data), &def) != nil || def.Name != "docs" || !strings.HasPrefix(def.Description, "test ") || def.Parameters.Properties.Depth.Maximum != 6 {
		t.Fatal(data, err)
	}
	for input, want := range map[string]string{
		`{}`:                              ".hidden" + meta + "a/\ntemp.exe" + meta + "z" + meta,
		`{"depth":3,"exclude":["*.exe"]}`: ".hidden" + meta + "a/\na/b/\na/b/c/\na/d" + meta + "z" + meta,
		`{"depth":3,"exclude":["b","*.exe"],"offset":2,"limit":2}`: "a/\na/d" + meta + "[More entries available. Next offset: 4]\n",
		`{"depth":3,"exclude":["b","*.exe"],"offset":4,"limit":1}`: "z" + meta,
		`{"path":"a","exclude":["*.EXE"]}`:                         "a/b/\na/d" + meta + "a/temp.exe" + meta,
		`{"path":"a/b/c","exclude":["a"]}`:                         "a/b/c/file" + meta,
		`{"offset":99}`:                                            "",
	} {
		if got, err := invoke(input, "call"); err != nil || got != want {
			t.Errorf("%s got %q, %v", input, got, err)
		}
	}
	if got, err := invoke("{}", "--max-bytes", "31", "call"); err != nil || got != ".hidden"+meta+"[More entries available. Next offset: 2]\n" {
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
		if got, err := invoke(`{"depth":3,"exclude":["a","*.exe",".hidden"]}`, "call"); err != nil || got != "link@\nz"+meta {
			t.Fatal(got, err)
		}
		if _, err := invoke(`{"path":"link/b"}`, "call"); err == nil {
			t.Error("followed symlink")
		}
	})
}
