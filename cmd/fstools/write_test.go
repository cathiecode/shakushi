package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWriteFile(t *testing.T) {
	dir := t.TempDir()
	root := filepath.Join(dir, "root")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	invoke := func(input string, args ...string) (string, error) {
		var buf strings.Builder
		err := run(append([]string{"--root", root}, invokeTool("write", args)...), strings.NewReader(input), &buf)
		return buf.String(), err
	}
	for _, overwrite := range []bool{false, true} {
		args := []string{"--name", "save", "--description", "Save text."}
		if overwrite {
			args = append(args, "--overwrite")
		}
		data, err := invoke("", append(args, "describe")...)
		var d struct {
			Name, Description string
			Parameters        struct{ Required []string }
		}
		if err != nil || json.Unmarshal([]byte(data), &d) != nil || d.Name != "save" || !strings.Contains(d.Description, "Save text.") || strings.Contains(d.Description, "will be overwritten") != overwrite || len(d.Parameters.Required) != 2 {
			t.Fatal(data, err)
		}
	}
	got, err := invoke(`{"path":"a/b.txt","content":"猫\r\n"}`, "--max-bytes", "5", "call")
	if err != nil || got != "Wrote 5 bytes to a/b.txt\n" {
		t.Fatal(got, err)
	}
	check := func(want string) {
		data, err := os.ReadFile(filepath.Join(root, "a", "b.txt"))
		if err != nil || string(data) != want {
			t.Fatalf("got %q, %v", data, err)
		}
	}
	check("猫\r\n")
	if _, err := invoke(`{"path":"a/b.txt","content":"new"}`, "call"); err == nil {
		t.Fatal("overwrote without permission")
	}
	abs, _ := json.Marshal(map[string]string{"path": filepath.Join(dir, "outside"), "content": "x"})
	for _, input := range []string{string(abs), `{"path":"../outside","content":"x"}`, `{"path":"a/b.txt"}`, `{"path":"a/b.txt","content":null}`, `{"path":"a/b.txt","content":"猫猫"}`, `{"path":"a/b.txt","content":"","overwrite":true}`, `{"path":"a","content":"x"}`, `{"path":"a/b.txt","content":""}{}`, `{"content":"x"}`} {
		if _, err := invoke(input, "--overwrite", "--max-bytes", "5", "call"); err == nil {
			t.Error(input)
		}
	}
	check("猫\r\n")
	for _, content := range []string{"x", ""} {
		if _, err := invoke(`{"path":"a/b.txt","content":"`+content+`"}`, "--overwrite", "call"); err != nil {
			t.Fatal(err)
		}
		check(content)
	}
	if _, err := invoke(`{"path":"empty","content":""}`, "call"); err != nil {
		t.Fatal(err)
	}
	t.Run("escape", func(t *testing.T) {
		if err := os.Symlink(dir, filepath.Join(root, "link")); err != nil {
			t.Skip(err)
		}
		if _, err := invoke(`{"path":"link/outside","content":"x"}`, "--overwrite", "call"); err == nil {
			t.Error("escaped root")
		}
		if _, err := os.Stat(filepath.Join(dir, "outside")); !os.IsNotExist(err) {
			t.Fatal(err)
		}
	})
}
