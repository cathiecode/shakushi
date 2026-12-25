//go:build unix

package main

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestToolTimeout(t *testing.T) {
	for _, tc := range []struct{ name, script, want string }{
		{"graceful", `trap 'echo terminated; exit 0' TERM; sleep .1; while :; do sleep .1; done`, "terminated\n"},
		{"ignored", `trap '' TERM; exec sleep 5`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			start := time.Now()
			out, _, err := (toolCommand{"/bin/sh", "-c", tc.script}).run(t.Context(), "call", "{}", 500*time.Millisecond, nil)
			if !errors.Is(err, context.DeadlineExceeded) || out.text() != tc.want {
				t.Fatalf("output=%q error=%v", out.text(), err)
			}
			if tc.name == "ignored" {
				if elapsed := time.Since(start); elapsed < 1400*time.Millisecond || elapsed > 4*time.Second {
					t.Fatalf("unexpected kill delay: %s", elapsed)
				}
			}
		})
	}
}
