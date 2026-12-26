package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"strings"
	"testing"
)

func fileTool(t *testing.T, root, op, input string, ok bool, options ...string) string {
	t.Helper()
	var buf bytes.Buffer
	args := append([]string{"--root", root}, options...)
	action := "call"
	if input == "" {
		action = "describe"
	}
	err := run(append(args, op, action), strings.NewReader(input), &buf)
	if (err == nil) != ok {
		t.Fatalf("%s %s %v: err=%v output=%s", op, input, options, err, buf.String())
	}
	return buf.String()
}

func TestTransfer(t *testing.T) {
	for _, op := range []string{"copy", "move"} {
		t.Run(op, func(t *testing.T) {
			root := t.TempDir()
			src := filepath.Join(root, "src")
			dst := filepath.Join(root, "d", "dst")
			if err := os.Mkdir(filepath.Dir(dst), 0700); err != nil {
				t.Fatal(err)
			}
			data := []byte{0, 255, 1, 0, 9}
			write := func(name string, data []byte) {
				t.Helper()
				if err := os.WriteFile(name, data, 0751); err != nil {
					t.Fatal(err)
				}
			}
			check := func(name string, want []byte) {
				t.Helper()
				got, err := os.ReadFile(name)
				if err != nil || !bytes.Equal(got, want) {
					t.Fatal(name, got, err)
				}
			}
			write(src, data)
			info, err := os.Stat(src)
			if err != nil {
				t.Fatal(err)
			}
			const input = `{"source":"src","destination":"d/dst"}`
			fileTool(t, root, op, input, true)
			check(dst, data)
			after, err := os.Stat(dst)
			if err != nil || info.Mode().Perm() != after.Mode().Perm() {
				t.Fatal(after, err)
			}
			if op == "move" {
				if _, err := os.Stat(src); !os.IsNotExist(err) {
					t.Fatal(err)
				}
				write(src, data)
			} else {
				check(src, data)
			}
			write(dst, []byte("old"))
			fileTool(t, root, op, input, false)
			check(dst, []byte("old"))
			check(src, data)
			fileTool(t, root, op, input, true, "--overwrite")
			check(dst, data)
			fileTool(t, root, "delete", `{"path":"d/dst"}`, true)
			if _, err := os.Stat(dst); !os.IsNotExist(err) {
				t.Fatal(err)
			}
			fileTool(t, root, "delete", `{"path":"d/dst"}`, false)
		})
	}
}

func TestFilePolicies(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "src")
	if err := os.WriteFile(src, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "dir"), 0700); err != nil {
		t.Fatal(err)
	}
	bad := []string{".", "dir", "src/", "../outside", "dir/../src", ""}
	if os.Symlink(src, filepath.Join(root, "link")) == nil {
		bad = append(bad, "link")
	}
	if os.Symlink(root, filepath.Join(root, "alias")) == nil {
		bad = append(bad, "alias/src")
	}
	for _, path := range bad {
		fileTool(t, root, "delete", fmt.Sprintf(`{"path":%q}`, path), false)
	}
	hardlink := os.Link(src, filepath.Join(root, "hard")) == nil
	for _, op := range []string{"copy", "move", "delete"} {
		var tool struct {
			Name, Description string
			Parameters        struct{ Required []string }
		}
		if err := json.Unmarshal([]byte(fileTool(t, root, op, "", true)), &tool); err != nil || tool.Name != op+"_file" {
			t.Fatal(err, tool)
		}
		fileTool(t, root, op, `{"path":"src","overwrite":true}`, false)
		fileTool(t, root, op, `{} {}`, false)
		fileTool(t, root, op, "", false, "--observe")
		if op == "delete" {
			fileTool(t, root, op, "", false, "--overwrite")
			continue
		}
		if len(tool.Parameters.Required) != 2 || !strings.Contains(fileTool(t, root, op, "", true, "--overwrite"), "overwritten") {
			t.Fatal(tool)
		}
		for _, name := range bad {
			fileTool(t, root, op, fmt.Sprintf(`{"source":%q,"destination":"new"}`, name), false, "--overwrite")
			fileTool(t, root, op, fmt.Sprintf(`{"source":"src","destination":%q}`, name), false, "--overwrite")
		}
		for _, input := range []string{`{"source":"src","destination":"src"}`, `{"source":"src","destination":"missing/foo"}`, `{"source":"src","destination":"new","overwrite":true}`} {
			fileTool(t, root, op, input, false, "--overwrite")
		}
		if hardlink {
			fileTool(t, root, op, `{"source":"src","destination":"hard"}`, false, "--overwrite")
		}
	}
	if data, err := os.ReadFile(src); err != nil || string(data) != "keep" {
		t.Fatal(err, data)
	}
	if _, err := os.Stat(filepath.Join(root, "missing")); !os.IsNotExist(err) {
		t.Fatal(err)
	}
}

func TestMoveReservation(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := moveFile(root, "missing", "dst", false); err == nil {
		t.Fatal("missing source")
	}
	if _, err := root.Stat("dst"); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if err := root.WriteFile("dst", []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := moveFile(root, "missing", "dst", false); !os.IsExist(err) {
		t.Fatal(err)
	}
}
