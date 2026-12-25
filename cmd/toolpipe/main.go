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
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"syscall"
)

func main() {
	if err := run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return
		}
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			if status, ok := exit.Sys().(syscall.WaitStatus); ok && status.Signaled() {
				os.Exit(128 + int(status.Signal()))
			}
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
		return runChild(cmd)
	default:
		return errors.New(usage)
	}
}

func runChild(cmd *exec.Cmd) error {
	// Catch rather than ignore SIGINT: the child must retain its own
	// interrupt behavior when the terminal signals both processes.
	interrupt := make(chan os.Signal, 1)
	signal.Notify(interrupt, os.Interrupt)
	defer signal.Stop(interrupt)
	if runtime.GOOS == "windows" {
		return cmd.Run()
	}

	term := make(chan os.Signal, 1)
	signal.Notify(term, syscall.SIGTERM)
	defer signal.Stop(term)
	if err := cmd.Start(); err != nil {
		return err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	for {
		select {
		case sig := <-term:
			if err := cmd.Process.Signal(sig); err != nil && !errors.Is(err, os.ErrProcessDone) {
				fmt.Fprintf(cmd.Stderr, "forward SIGTERM: %v\n", err)
			}
		case err := <-done:
			return err
		}
	}
}
