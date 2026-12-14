package mcpserver

import (
	"context"
	"testing"
	"time"

	"github.com/jayptl-me/handcium/internal/lease"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestRunReleasesLeaseOnTransportClose(t *testing.T) {
	lease.ResetForTest()
	t.Cleanup(lease.ResetForTest)

	mb := newMockBridge(t)
	s := newTestServer(t, mb)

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

	// Trigger a bridge call so Server.bridge arms lease.ArmExit.
	_ = callToolText(t, cs, "list_pages", nil)
	if !lease.Armed() {
		t.Fatal("expected bridge call to arm lease exit release")
	}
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
	if got := releases[0]["agent"]; got != lease.AgentID {
		t.Fatalf("release agent = %v, want %q", got, lease.AgentID)
	}
}

func TestRunReleasesLeaseOnContextCancel(t *testing.T) {
	lease.ResetForTest()
	t.Cleanup(lease.ResetForTest)

	mb := newMockBridge(t)
	s := newTestServer(t, mb)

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

	_ = callToolText(t, cs, "list_pages", nil)
	if !lease.Armed() {
		t.Fatal("expected bridge call to arm lease exit release")
	}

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
	if got := releases[0]["agent"]; got != lease.AgentID {
		t.Fatalf("release agent = %v, want %q", got, lease.AgentID)
	}
}
