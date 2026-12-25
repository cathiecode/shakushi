//go:build unix

package main

import (
	"bufio"
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestSignalHandling(t *testing.T) {
	for _, tc := range []struct {
		name, script string
		want         int
	}{
		{"handled", `trap 'exit 37' TERM`, 37},
		{"success", `trap 'exit 0' TERM`, 0},
		{"default", "", 143},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			script := tc.script + "\n" + `trap 'exit 42' INT
echo ready
for i in 1 2 3 4 5 6 7 8 9 10; do sleep 0.1; done; exit 99`
			cmd := exec.CommandContext(ctx, os.Args[0], "cli", "--", "/bin/sh", "-c", script, "call")
			cmd.Stdin = strings.NewReader(`{"input":""}`)
			cmd.Stderr = os.Stderr
			stdout, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer cmd.Process.Kill()
			if line, err := bufio.NewReader(stdout).ReadString('\n'); err != nil || line != "ready\n" {
				t.Fatalf("start: %q %v", line, err)
			}
			if err := cmd.Process.Signal(os.Interrupt); err != nil {
				t.Fatal(err)
			}
			time.Sleep(150 * time.Millisecond)
			if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
				t.Fatal(err)
			}
			err = cmd.Wait()
			var exit *exec.ExitError
			if err != nil && !errors.As(err, &exit) {
				t.Fatal(err)
			}
			if got := cmd.ProcessState.ExitCode(); got != tc.want {
				t.Fatalf("want %d, got %d (%v)", tc.want, got, err)
			}
		})
	}
}
