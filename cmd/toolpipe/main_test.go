package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == "cli" {
		os.Args = os.Args[1:]
		main()
		os.Exit(0)
	}
	if len(os.Args) > 1 && os.Args[1] == "helper" {
		if strings.Join(os.Args[2:], ",") != "two words,--,call,describe" {
			os.Exit(8)
		}
		f, err := os.OpenFile("calls", os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		if err != nil {
			os.Exit(9)
		}
		fmt.Fprintln(f, "called")
		f.Close()
		io.Copy(os.Stdout, os.Stdin)
		fmt.Fprint(os.Stderr, "diagnostic")
		os.Exit(7)
	}
	os.Exit(m.Run())
}

func TestToolpipe(t *testing.T) {
	dir := t.TempDir()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"--name", "demo", "--description", "test", "--cwd", dir, "--", exe, "helper", "two words", "--", "call", "describe"}
	var out, diag strings.Builder
	invoke := func(sub, input string) error {
		out.Reset()
		diag.Reset()
		return run(append(args, sub), strings.NewReader(input), &out, &diag)
	}
	if err := invoke("describe", ""); err != nil {
		t.Fatal(err)
	}
	var def struct {
		Name, Description string
		Parameters        struct{ Required []string }
	}
	if json.Unmarshal([]byte(out.String()), &def) != nil || def.Name != "demo" || def.Description != "test" || strings.Join(def.Parameters.Required, ",") != "input" {
		t.Fatal(out.String())
	}
	for _, bad := range []string{`{}`, `{"input":null}`, `{"input":1}`, `{"input":"","args":[]}`, `{"input":""}{}`} {
		if err := invoke("call", bad); err == nil {
			t.Fatal(bad)
		}
	}
	for _, input := range []string{"", "猫\r\n$HOME; echo hi", strings.Repeat("x", 100000)} {
		data, _ := json.Marshal(map[string]string{"input": input})
		err := invoke("call", string(data))
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 7 || out.String() != input || diag.String() != "diagnostic" {
			t.Fatalf("%v, output size %d, stderr %q", err, out.Len(), diag.String())
		}
	}
	if data, err := os.ReadFile(filepath.Join(dir, "calls")); err != nil || string(data) != strings.Repeat("called\n", 3) {
		t.Fatal(string(data), err)
	}
}
