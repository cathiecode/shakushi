// Command toolpipe passes a model-supplied string to a fixed program's stdin.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

func main() {
	if err := run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() >= 0 {
			os.Exit(exit.ExitCode())
		}
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string, in io.Reader, out, diag io.Writer) error {
	flags := flag.NewFlagSet("toolpipe", flag.ContinueOnError)
	flags.SetOutput(diag)
	const usage = "usage: toolpipe [options] -- program [args...] describe|call"
	flags.Usage = func() { fmt.Fprintln(diag, usage); flags.PrintDefaults() }
	name := flags.String("name", "toolpipe", "tool name")
	desc := flags.String("description", "", "tool description")
	cwd := flags.String("cwd", "", "working directory for the program")
	if err := flags.Parse(args); err != nil {
		return err
	}
	rest := flags.Args()
	sep := len(args) - len(rest) - 1
	if sep < 0 || args[sep] != "--" || len(rest) < 2 || rest[0] == "" {
		return errors.New(usage)
	}
	if !regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`).MatchString(*name) {
		return errors.New("invalid tool name")
	}
	// The harness appends the subcommand after all fixed program arguments.
	switch rest[len(rest)-1] {
	case "describe":
		if *desc == "" {
			*desc = fmt.Sprintf("Send input to %s on standard input and return its output.", filepath.Base(rest[0]))
		}
		return json.NewEncoder(out).Encode(map[string]any{
			"name": *name, "description": *desc,
			"parameters": map[string]any{
				"type": "object", "required": []string{"input"}, "additionalProperties": false,
				"properties": map[string]any{"input": map[string]string{"type": "string", "description": "Exact stdin text; include any required final newline."}},
			},
		})
	case "call":
		var req struct {
			Input *string `json:"input"`
		}
		dec := json.NewDecoder(in)
		dec.DisallowUnknownFields()
		if err := dec.Decode(&req); err != nil {
			return err
		}
		if req.Input == nil || dec.Decode(new(any)) != io.EOF {
			return errors.New("expected one JSON object with a string input")
		}
		cmd := exec.Command(rest[0], rest[1:len(rest)-1]...)
		cmd.Dir = *cwd
		cmd.Stdin = strings.NewReader(*req.Input)
		cmd.Stdout = out
		cmd.Stderr = diag
		return cmd.Run()
	default:
		return errors.New(usage)
	}
}
