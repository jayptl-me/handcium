package main

import (
	"io"
	"os"
	"strings"
	"testing"
)

func captureOutput(t *testing.T, fn func()) (stdout, stderr string) {
	t.Helper()
	origOut, origErr := os.Stdout, os.Stderr
	rOut, wOut, err := os.Pipe()
	if err != nil {
		t.Fatalf("stdout pipe: %v", err)
	}
	rErr, wErr, err := os.Pipe()
	if err != nil {
		t.Fatalf("stderr pipe: %v", err)
	}
	os.Stdout, os.Stderr = wOut, wErr
	defer func() {
		os.Stdout, os.Stderr = origOut, origErr
	}()

	outCh := make(chan string, 1)
	errCh := make(chan string, 1)
	go func() {
		b, _ := io.ReadAll(rOut)
		outCh <- string(b)
	}()
	go func() {
		b, _ := io.ReadAll(rErr)
		errCh <- string(b)
	}()

	func() {
		defer func() {
			_ = wOut.Close()
			_ = wErr.Close()
		}()
		fn()
	}()

	return <-outCh, <-errCh
}

// argv0 dispatch: the old dia-mcp/pagehands aliases must NOT silently serve
// MCP any more; only an explicit serve subcommand (or no args) does.
func TestRunDispatchGuards(t *testing.T) {
	if run([]string{"dia-mcp"}) != 2 {
		t.Fatalf("argv0 dia-mcp with no subcommand must fall to usage (2), got serve")
	}
	if run([]string{"pagehands"}) != 2 {
		t.Fatalf("argv0 pagehands with no subcommand must fall to usage (2), got serve")
	}
	if run([]string{"handcium", "nonsense"}) != 2 {
		t.Fatalf("unknown subcommand must be usage (2)")
	}
}

func TestRunEmptyArgvAndUsage(t *testing.T) {
	// Bug reproduction: empty and nil argv must print usage and return 2 instead of panicking.
	for _, argv := range [][]string{nil, {}} {
		var code int
		_, stderr := captureOutput(t, func() {
			code = run(argv)
		})
		if code != 2 {
			t.Fatalf("run(%#v) = %d, want 2", argv, code)
		}
		if !strings.Contains(stderr, "usage:") || !strings.Contains(stderr, "models") {
			t.Fatalf("run(%#v) stderr = %q, want usage containing models", argv, stderr)
		}
	}

	// Bug reproduction: usage output must include the registered "models" subcommand.
	var code int
	_, stderr := captureOutput(t, func() {
		code = run([]string{"/usr/local/bin/handcium.exe", "unknown"})
	})
	if code != 2 {
		t.Fatalf("run(unknown) = %d, want 2", code)
	}
	if !strings.Contains(stderr, "usage: handcium [") {
		t.Fatalf("stderr = %q, want trimmed prog name", stderr)
	}
	for cmd := range subcommands {
		if !strings.Contains(stderr, cmd) {
			t.Fatalf("usage %q missing registered subcommand %q", stderr, cmd)
		}
	}
}

func TestRunSubcommandRouting(t *testing.T) {
	// Valid "models" subcommand routes to runModels (which prints its own usage on empty args).
	var code int
	_, stderr := captureOutput(t, func() {
		code = run([]string{"handcium", "models"})
	})
	if code != 2 {
		t.Fatalf("run(models) = %d, want 2", code)
	}
	if !strings.Contains(stderr, "usage: handcium models refresh [--json]") {
		t.Fatalf("run(models) stderr = %q, want models refresh usage", stderr)
	}
}
