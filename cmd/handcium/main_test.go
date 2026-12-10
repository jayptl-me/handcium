package main

import "testing"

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
