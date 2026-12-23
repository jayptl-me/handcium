package mcpserver

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The server prefix already carries the product name (mcp__handcium__cdp), so
// no tool repeats it: the seven scoped tools are stemless like the other 32.
// A rename keeps the surface at 39 names and registers no alias.
func TestToolNamesCarryNoStem(t *testing.T) {
	t.Setenv("HANDCIUM_ALL_TOOLS", "1")
	s := newScopedFixture(t, func(http.ResponseWriter, map[string]any) {})
	cs := connectTestClient(t, s)

	listed, err := cs.ListTools(context.Background(), &mcp.ListToolsParams{})
	if err != nil {
		t.Fatal(err)
	}
	if len(listed.Tools) != 39 {
		t.Errorf("tools/list count = %d, want 39: a rename adds no alias and removes no tool", len(listed.Tools))
	}
	seen := make(map[string]bool, len(listed.Tools))
	for _, tool := range listed.Tools {
		seen[tool.Name] = true
		if strings.HasPrefix(tool.Name, "dia_") {
			t.Errorf("tool %q still begins dia_; its name is stemless", tool.Name)
		}
		if strings.Contains(tool.Description, "dia_") {
			t.Errorf("tool %q description still names a stemmed tool: %q", tool.Name, tool.Description)
		}
	}
	for _, want := range []string{"cdp", "claim", "release", "close_session", "detach", "dom", "status"} {
		if !seen[want] {
			t.Errorf("tool %q is not registered", want)
		}
	}
}
