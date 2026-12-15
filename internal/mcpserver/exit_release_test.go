package mcpserver

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jayptl-me/handcium/internal/lease"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func setupClaimableBridge(t *testing.T) (*mockBridge, *Server) {
	t.Helper()
	mb := newMockBridge(t)
	mb.cmdHandlers["claim"] = func(cmd map[string]any) map[string]any {
		return map[string]any{
			"ok": true,
			"result": map[string]any{
				"tabId":         101,
				"windowId":      cmd["windowId"],
				"ours":          true,
				"ownerVerified": true,
				"url":           "https://example.com/",
			},
		}
	}
	return mb, newTestServer(t, mb)
}

func TestRunReleasesLeaseOnTransportClose(t *testing.T) {
	lease.ResetForTest()
	t.Cleanup(lease.ResetForTest)

	var exitCalls atomic.Int32
	if !lease.ArmExit(func() { exitCalls.Add(1) }) {
		t.Fatal("expected ArmExit to succeed")
	}

	mb, s := setupClaimableBridge(t)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	runDone := make(chan error, 1)
	go func() {
		runDone <- runWithTransport(ctx, s, serverTransport)
	}()

	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	cs, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}

	// Claim a tab so the server arms per-client releaseOnExit.
	_ = callToolText(t, cs, "dia_claim", map[string]any{"url": "https://example.com/"})
	if got := len(mb.cmdsOfType("release")); got != 0 {
		t.Fatalf("unexpected early release requests: %d", got)
	}

	// Simulate stdio EOF by closing the client transport.
	if err := cs.Close(); err != nil {
		t.Fatalf("client close: %v", err)
	}

	select {
	case err := <-runDone:
		if err != nil {
			t.Fatalf("runWithTransport returned error on clean EOF: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for runWithTransport to return on transport close")
	}

	releases := mb.cmdsOfType("release")
	if len(releases) != 1 {
		t.Fatalf("release request count = %d, want 1", len(releases))
	}
	if got := releases[0]["agent"]; got != s.owner {
		t.Fatalf("release agent = %v, want %q", got, s.owner)
	}
	if got := exitCalls.Load(); got != 1 {
		t.Fatalf("lease.RunExit callback count = %d, want 1", got)
	}
}

func TestRunReleasesLeaseOnContextCancel(t *testing.T) {
	lease.ResetForTest()
	t.Cleanup(lease.ResetForTest)

	var exitCalls atomic.Int32
	if !lease.ArmExit(func() { exitCalls.Add(1) }) {
		t.Fatal("expected ArmExit to succeed")
	}

	mb, s := setupClaimableBridge(t)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	runDone := make(chan error, 1)
	go func() {
		runDone <- runWithTransport(ctx, s, serverTransport)
	}()

	client := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil)
	cs, err := client.Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatalf("client connect: %v", err)
	}
	t.Cleanup(func() { _ = cs.Close() })

	_ = callToolText(t, cs, "dia_claim", map[string]any{"url": "https://example.com/"})

	cancel()

	select {
	case <-runDone:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for runWithTransport to return on context cancel")
	}

	releases := mb.cmdsOfType("release")
	if len(releases) != 1 {
		t.Fatalf("release request count = %d, want 1", len(releases))
	}
	if got := releases[0]["agent"]; got != s.owner {
		t.Fatalf("release agent = %v, want %q", got, s.owner)
	}
	if got := exitCalls.Load(); got != 1 {
		t.Fatalf("lease.RunExit callback count = %d, want 1", got)
	}
}
