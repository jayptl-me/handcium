package mcpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// workingTools are the tools a default tools/list must keep, with every
// parameter name clients send. Hidden refusal tools are listed separately.
var workingTools = map[string][]string{
	"list_pages":            {},
	"new_page":              {"url", "timeout"},
	"close_page":            {"pageId"},
	"select_page":           {"pageId", "bringToFront"},
	"navigate_page":         {"pageId", "type", "url", "ignoreCache", "handleBeforeUnload"},
	"take_snapshot":         {"pageId", "verbose", "query", "maxChars", "changesOnly", "filePath"},
	"click":                 {"pageId", "uid", "dblClick", "includeSnapshot"},
	"fill":                  {"pageId", "uid", "value", "includeSnapshot"},
	"fill_form":             {"pageId", "elements", "includeSnapshot"},
	"hover":                 {"pageId", "uid", "includeSnapshot"},
	"press_key":             {"pageId", "key", "includeSnapshot"},
	"type_text":             {"pageId", "text", "submitKey", "includeSnapshot"},
	"evaluate_script":       {"pageId", "function", "args", "filePath"},
	"take_screenshot":       {"pageId", "format", "quality", "uid", "fullPage", "filePath"},
	"wait_for":              {"pageId", "text", "timeout"},
	"status":                {},
	"detach":                {},
	"claim":                 {"tab_id", "url"},
	"release":               {"include_recovered"},
	"close_session":         {},
	"cdp":                   {"method", "params"},
	"drag":                  {"pageId", "fromUid", "toUid", "includeSnapshot"},
	"upload_file":           {"pageId", "uid", "filePath"},
	"handle_dialog":         {"pageId", "action", "promptText"},
	"emulate":               {"pageId", "networkConditions", "cpuThrottlingRate", "geolocation", "userAgent", "colorScheme", "forcedColors", "prefersContrast", "prefersReducedMotion", "viewport", "extraHttpHeaders"},
	"resize_page":           {"pageId", "width", "height"},
	"get_css_styles":        {"pageId", "uid"},
	"list_network_requests": {"pageId", "pageSize", "pageIdx", "types"},
	"get_network_request":   {"pageId", "reqid"},
	"list_console_messages": {"pageId", "pageSize", "pageIdx", "types"},
	"get_console_message":   {"pageId", "msgid"},
}

var hiddenTools = map[string][]string{
	"lighthouse_audit":            {"pageId", "mode", "reload", "autoStop", "insightName", "filePath"},
	"performance_start_trace":     {"pageId", "mode", "reload", "autoStop", "insightName", "filePath"},
	"performance_stop_trace":      {"pageId", "mode", "reload", "autoStop", "insightName", "filePath"},
	"performance_analyze_insight": {"pageId", "mode", "reload", "autoStop", "insightName", "filePath"},
	"screencast_start":            {"pageId", "mode", "reload", "autoStop", "insightName", "filePath"},
	"screencast_stop":             {"pageId", "mode", "reload", "autoStop", "insightName", "filePath"},
	"take_heapsnapshot":           {"pageId", "mode", "reload", "autoStop", "insightName", "filePath"},
	"dom":                         {"action", "tab_id", "args", "timeout"},
}

func listToolsForTest(t *testing.T) []*mcp.Tool {
	t.Helper()
	s := newScopedFixture(t, func(http.ResponseWriter, map[string]any) {})
	cs := connectTestClient(t, s)
	listed, err := cs.ListTools(context.Background(), &mcp.ListToolsParams{})
	if err != nil {
		t.Fatal(err)
	}
	return listed.Tools
}

func toolSchemaNames(t *testing.T, tool *mcp.Tool) (props []string, required []string) {
	t.Helper()
	raw, err := json.Marshal(tool.InputSchema)
	if err != nil {
		t.Fatal(err)
	}
	var schema struct {
		Properties map[string]json.RawMessage `json:"properties"`
		Required   []string                   `json:"required"`
	}
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatal(err)
	}
	for name := range schema.Properties {
		props = append(props, name)
	}
	sort.Strings(props)
	sort.Strings(schema.Required)
	return props, schema.Required
}

func TestToolsListCostAndSurface(t *testing.T) {
	tools := listToolsForTest(t)
	raw, err := json.Marshal(tools)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("tools/list compact chars = %d for %d tools", len(raw), len(tools))
	per := make([]struct {
		name string
		n    int
	}, 0, len(tools))
	total := 0
	for _, tool := range tools {
		b, _ := json.Marshal(tool)
		per = append(per, struct {
			name string
			n    int
		}{tool.Name, len(b)})
		total += len(b)
	}
	sort.Slice(per, func(i, j int) bool { return per[i].n > per[j].n })
	for _, p := range per {
		t.Logf("  %5d %s", p.n, p.name)
	}
	if len(raw) > 9000 {
		t.Errorf("tools/list compact JSON is %d chars, want <= 9000", len(raw))
	}
	byName := map[string]*mcp.Tool{}
	for _, tool := range tools {
		byName[tool.Name] = tool
	}
	wantRequired := map[string][]string{
		"new_page":    {"url"},
		"close_page":  {"pageId"},
		"select_page": {"pageId"},
		"cdp":         {"method"},
	}
	for name, wantProps := range workingTools {
		wantProps = append([]string(nil), wantProps...)
		sort.Strings(wantProps)
		tool, ok := byName[name]
		if !ok {
			t.Errorf("working tool %q missing from tools/list", name)
			continue
		}
		gotProps, gotRequired := toolSchemaNames(t, tool)
		if strings.Join(gotProps, ",") != strings.Join(wantProps, ",") {
			t.Errorf("%s params = %v, want %v", name, gotProps, wantProps)
		}
		wantReq := append([]string(nil), wantRequired[name]...)
		sort.Strings(wantReq)
		if strings.Join(gotRequired, ",") != strings.Join(wantReq, ",") {
			t.Errorf("%s required = %v, want %v", name, gotRequired, wantReq)
		}
		if tool.Description == "" {
			t.Errorf("%s has empty description", name)
		}
	}
	if len(byName) != len(workingTools) {
		t.Errorf("default tools/list count = %d, want %d", len(byName), len(workingTools))
	}
	for name := range hiddenTools {
		if _, ok := byName[name]; ok {
			t.Errorf("refusal-only tool %q should be hidden by default", name)
		}
	}
}

func TestAllToolsOptIn(t *testing.T) {
	t.Setenv("HANDCIUM_ALL_TOOLS", "1")
	tools := listToolsForTest(t)
	byName := map[string]*mcp.Tool{}
	for _, tool := range tools {
		byName[tool.Name] = tool
	}
	if len(tools) != len(workingTools)+len(hiddenTools) {
		t.Errorf("HANDCIUM_ALL_TOOLS=1 count = %d, want %d", len(tools), len(workingTools)+len(hiddenTools))
	}
	for name, wantProps := range hiddenTools {
		wantProps = append([]string(nil), wantProps...)
		sort.Strings(wantProps)
		tool, ok := byName[name]
		if !ok {
			t.Errorf("opt-in tool %q missing", name)
			continue
		}
		gotProps, gotRequired := toolSchemaNames(t, tool)
		if strings.Join(gotProps, ",") != strings.Join(wantProps, ",") {
			t.Errorf("%s params = %v, want %v", name, gotProps, wantProps)
		}
		var wantReq []string
		if name == "dom" {
			wantReq = []string{"action", "tab_id"}
		}
		if strings.Join(gotRequired, ",") != strings.Join(wantReq, ",") {
			t.Errorf("%s required = %v, want %v", name, gotRequired, wantReq)
		}
	}
}

func TestDecodeArgsAcceptsNull(t *testing.T) {
	cases := []struct {
		name string
		raw  string
	}{
		{"navigate_page", `{"pageId":null,"type":null,"url":null,"ignoreCache":null,"handleBeforeUnload":null}`},
		{"click", `{"pageId":null,"uid":null,"dblClick":null,"includeSnapshot":null}`},
		{"fill", `{"pageId":null,"uid":null,"value":null,"includeSnapshot":null}`},
		{"take_screenshot", `{"pageId":null,"format":null,"quality":null,"uid":null,"fullPage":null,"filePath":null}`},
		{"evaluate_script", `{"pageId":null,"function":null,"args":null,"filePath":null}`},
	}
	for _, tc := range cases {
		req := &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Arguments: json.RawMessage(tc.raw)}}
		var err error
		switch tc.name {
		case "navigate_page":
			_, err = decodeArgs[navigateIn](req)
		case "click":
			_, err = decodeArgs[clickIn](req)
		case "fill":
			_, err = decodeArgs[fillIn](req)
		case "take_screenshot":
			_, err = decodeArgs[screenshotIn](req)
		case "evaluate_script":
			_, err = decodeArgs[evaluateIn](req)
		}
		if err != nil {
			t.Errorf("%s with explicit nulls failed: %v", tc.name, err)
		}
	}
}

func TestMistypedOptionIsRefused(t *testing.T) {
	req := &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Arguments: json.RawMessage(`{"uuid":"1_2"}`)}}
	if _, err := decodeArgs[clickIn](req); err == nil || !strings.Contains(err.Error(), "uuid") {
		t.Fatalf("err = %v, want the unknown name", err)
	}
	req.Params.Arguments = json.RawMessage(`{"elements":[{"uid":"1_2","vale":"x"}]}`)
	if _, err := decodeArgs[fillFormIn](req); err == nil {
		t.Fatal("a mistyped name inside a list was ignored")
	}
}
