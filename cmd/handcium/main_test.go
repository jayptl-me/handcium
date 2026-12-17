package main

import (
	"context"
	"errors"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/jayptl-me/handcium/handcium/hands"
	"github.com/jayptl-me/handcium/internal/lease"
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

func TestRunServeCancelsOnSignalsAndReleasesOnce(t *testing.T) {
	for _, tc := range []struct {
		name string
		sig  os.Signal
	}{
		{name: "SIGINT", sig: os.Interrupt},
		{name: "SIGTERM", sig: syscall.SIGTERM},
	} {
		t.Run(tc.name, func(t *testing.T) {
			lease.ResetForTest()
			t.Cleanup(lease.ResetForTest)

			// Keep a safety listener so the signal cannot terminate the test runner
			// if signal.NotifyContext is not yet wired.
			safety := make(chan os.Signal, 1)
			signal.Notify(safety, tc.sig)
			defer signal.Stop(safety)

			origRun := runMCPServer
			t.Cleanup(func() { runMCPServer = origRun })

			var exitCalls atomic.Int32
			var ctxCanceled atomic.Bool
			started := make(chan struct{})
			runMCPServer = func(ctx context.Context) error {
				lease.ArmExit(func() { exitCalls.Add(1) })
				close(started)
				select {
				case <-ctx.Done():
					ctxCanceled.Store(true)
					lease.RunExit()
					return ctx.Err()
				case <-time.After(500 * time.Millisecond):
					return errors.New("serve context was not canceled on signal")
				}
			}

			type result struct {
				code   int
				stdout string
				stderr string
			}
			done := make(chan result, 1)
			go func() {
				var code int
				stdout, stderr := captureOutput(t, func() {
					code = run([]string{"handcium", "serve"})
				})
				done <- result{code: code, stdout: stdout, stderr: stderr}
			}()

			<-started
			proc, err := os.FindProcess(os.Getpid())
			if err != nil {
				t.Fatalf("FindProcess: %v", err)
			}
			if err := proc.Signal(tc.sig); err != nil {
				t.Fatalf("Signal(%v): %v", tc.sig, err)
			}

			res := <-done
			if !ctxCanceled.Load() {
				t.Fatalf("serve context was not canceled on %v (stderr=%q)", tc.sig, res.stderr)
			}
			if res.code != 0 {
				t.Fatalf("run(serve) exit code = %d, want 0 (stderr=%q)", res.code, res.stderr)
			}
			if res.stdout != "" {
				t.Fatalf("run(serve) wrote to stdout during shutdown: %q", res.stdout)
			}
			if res.stderr != "" {
				t.Fatalf("run(serve) wrote to stderr during clean signal shutdown: %q", res.stderr)
			}
			if got := exitCalls.Load(); got != 1 {
				t.Fatalf("lease exit callback ran %d times, want 1", got)
			}
		})
	}
}

func TestRunServeErrorStillReleasesOnce(t *testing.T) {
	lease.ResetForTest()
	t.Cleanup(lease.ResetForTest)

	origRun := runMCPServer
	t.Cleanup(func() { runMCPServer = origRun })

	var exitCalls atomic.Int32
	runMCPServer = func(ctx context.Context) error {
		lease.ArmExit(func() { exitCalls.Add(1) })
		return errors.New("transport failed")
	}

	var code int
	stdout, stderr := captureOutput(t, func() {
		code = run([]string{"handcium", "serve"})
	})
	if code != 1 {
		t.Fatalf("run(serve) exit code = %d, want 1", code)
	}
	if stdout != "" {
		t.Fatalf("run(serve) wrote to stdout on error: %q", stdout)
	}
	if !strings.Contains(stderr, "transport failed") {
		t.Fatalf("run(serve) stderr = %q, want transport failed", stderr)
	}
	if got := exitCalls.Load(); got != 1 {
		t.Fatalf("lease exit callback ran %d times, want 1", got)
	}
}

func TestRunHandsStartupValidation(t *testing.T) {
	dir := t.TempDir()
	// Populate state.json with a legacy hands record to verify startup never falls back to it.
	statePath := filepath.Join(dir, "state.json")
	if err := os.WriteFile(statePath, []byte(`{"hands":{"cwd":"`+dir+`","sessionId":"legacy"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HANDCIUM_STATE_PATH", statePath)
	t.Setenv("HANDCIUM_SESSION_ID", "")
	t.Setenv("HANDCIUM_CWD", "")

	called := false
	origServe := serveHands
	serveHands = func(_ context.Context, _ hands.ServerConfig) error {
		called = true
		return nil
	}
	t.Cleanup(func() { serveHands = origServe })

	// Missing both --session and --cwd exits with code 2.
	var code int
	_, stderr := captureOutput(t, func() {
		code = run([]string{"handcium", "hands"})
	})
	if code != 2 {
		t.Fatalf("run(hands) = %d, want 2 (stderr=%q)", code, stderr)
	}
	if called {
		t.Fatal("serveHands must not be called when session/cwd are missing")
	}

	// Missing --cwd exits with code 2.
	_, stderr = captureOutput(t, func() {
		code = run([]string{"handcium", "hands", "--session", "sess-a"})
	})
	if code != 2 || !strings.Contains(stderr, "--cwd") {
		t.Fatalf("run(hands --session only) = %d stderr=%q, want 2 mentioning --cwd", code, stderr)
	}

	// Nonexistent --cwd exits with code 2.
	_, stderr = captureOutput(t, func() {
		code = run([]string{"handcium", "hands", "--session", "sess-a", "--cwd", filepath.Join(dir, "does-not-exist")})
	})
	if code != 2 {
		t.Fatalf("run(hands nonexistent cwd) = %d stderr=%q, want 2", code, stderr)
	}

	// File path as --cwd exits with code 2.
	filePath := filepath.Join(dir, "not-a-dir.txt")
	if err := os.WriteFile(filePath, []byte("hi"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, stderr = captureOutput(t, func() {
		code = run([]string{"handcium", "hands", "--session", "sess-a", "--cwd", filePath})
	})
	if code != 2 || !strings.Contains(stderr, "not a directory") {
		t.Fatalf("run(hands file cwd) = %d stderr=%q, want 2 mentioning not a directory", code, stderr)
	}
}

func TestRunHandsFlagsAndEnvFallback(t *testing.T) {
	dir := t.TempDir()
	realDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		realDir = dir
	}

	var gotCfg hands.ServerConfig
	origServe := serveHands
	serveHands = func(_ context.Context, cfg hands.ServerConfig) error {
		gotCfg = cfg
		return nil
	}
	t.Cleanup(func() { serveHands = origServe })

	// CLI flags take precedence over env vars.
	t.Setenv("HANDCIUM_SESSION_ID", "env-sess")
	t.Setenv("HANDCIUM_CWD", t.TempDir())
	if code := run([]string{"handcium", "hands", "--session", "flag-sess", "--cwd", dir}); code != 0 {
		t.Fatalf("run(hands with flags) = %d, want 0", code)
	}
	if gotCfg.SessionID != "flag-sess" || gotCfg.CWD != realDir {
		t.Fatalf("gotCfg = %+v, want {SessionID:flag-sess CWD:%s}", gotCfg, realDir)
	}

	// Env fallback works when flags are omitted.
	t.Setenv("HANDCIUM_SESSION_ID", "env-sess")
	t.Setenv("HANDCIUM_CWD", dir)
	if code := run([]string{"handcium", "hands"}); code != 0 {
		t.Fatalf("run(hands with env) = %d, want 0", code)
	}
	if gotCfg.SessionID != "env-sess" || gotCfg.CWD != realDir {
		t.Fatalf("gotCfg = %+v, want {SessionID:env-sess CWD:%s}", gotCfg, realDir)
	}
}
