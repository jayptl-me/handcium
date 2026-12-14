package tabdriver

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jayptl-me/handcium/internal/lease"
)

// Ported from dia-agent/tests/test_tabdriver_suspend_retry.py and the
// health_state rows of test_probe_sites.py.

const timeoutText = "timeout waiting for extension"

// Env override must win over any on-disk token, and no env name may be
// needed for the walk-up to find a repo-root .bridge-token (the rename
// must never reintroduce a hardcoded dia-mcp path).
func TestDefaultTokenPath(t *testing.T) {
	t.Setenv("DIA_TOKEN_FILE", "")
	t.Setenv("HANDCIUM_TOKEN_FILE", "")
	t.Setenv("DIA_BRIDGE_TOKEN_PATH", "")

	custom := filepath.Join(t.TempDir(), "custom-token")
	t.Setenv("DIA_TOKEN_FILE", custom)
	if got := defaultTokenPath(); got != custom {
		t.Fatalf("DIA_TOKEN_FILE: got %q want %q", got, custom)
	}
	t.Setenv("DIA_TOKEN_FILE", "")
	t.Setenv("HANDCIUM_TOKEN_FILE", custom)
	if got := defaultTokenPath(); got != custom {
		t.Fatalf("HANDCIUM_TOKEN_FILE: got %q want %q", got, custom)
	}
	t.Setenv("HANDCIUM_TOKEN_FILE", "")
	t.Setenv("DIA_BRIDGE_TOKEN_PATH", custom)
	if got := defaultTokenPath(); got != custom {
		t.Fatalf("DIA_BRIDGE_TOKEN_PATH: got %q want %q", got, custom)
	}
	t.Setenv("DIA_BRIDGE_TOKEN_PATH", "")

	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, ".bridge-token"), []byte("x\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	assistant := filepath.Join(root, "a", "b")
	if err := os.MkdirAll(assistant, 0o755); err != nil {
		t.Fatal(err)
	}
	if got, ok := walkUpToken(assistant); !ok || got != filepath.Join(root, ".bridge-token") {
		t.Fatalf("walkUpToken: got %q ok=%v", got, ok)
	}
	lone := t.TempDir()
	if _, ok := walkUpToken(lone); ok {
		t.Fatalf("walkUpToken(%q) found a token where none exists", lone)
	}
	if !strings.HasSuffix(defaultTokenPath(), ".bridge-token") {
		t.Fatalf("defaultTokenPath must end in .bridge-token, got %q", defaultTokenPath())
	}
}

func notStarted() map[string]any {
	return map[string]any{"ok": false, "error": timeoutText, "started": false, "withdrawn": true}
}

func mayHaveRun() map[string]any {
	return map[string]any{"ok": false, "error": timeoutText, "started": true, "withdrawn": false}
}

func withSend(t *testing.T, answers []map[string]any) *int {
	t.Helper()
	calls := new(int)
	old := sendFunc
	sendFunc = func(body []byte, timeout time.Duration) (map[string]any, error) {
		i := *calls
		*calls += 1
		if i >= len(answers) {
			i = len(answers) - 1
		}
		return answers[i], nil
	}
	oldHealth := healthFunc
	healthFunc = func() any { return map[string]any{"pollers": 0} }
	t.Cleanup(func() { sendFunc = old; healthFunc = oldHealth })
	return calls
}

func TestNeverStartedIsResentOnce(t *testing.T) {
	calls := withSend(t, []map[string]any{
		notStarted(),
		{"ok": true, "result": map[string]any{"value": 7}},
	})
	result, err := Call("eval", map[string]any{"expression": "1"})
	if err != nil {
		t.Fatalf("call: %v", err)
	}
	if *calls != 2 {
		t.Fatalf("send calls = %d want 2 (never-started resent once)", *calls)
	}
	if m, isMap := result.(map[string]any); !isMap || m["value"] != 7 {
		t.Fatalf("result = %v", result)
	}
}

func TestMayHaveRunIsNeverResent(t *testing.T) {
	calls := withSend(t, []map[string]any{mayHaveRun()})
	_, err := Call("click", nil)
	if *calls != 1 {
		t.Fatalf("send calls = %d want exactly 1 (a second click is a second click)", *calls)
	}
	bu, isBU := err.(*BridgeUnavailable)
	if !isBU {
		t.Fatalf("error = %T %v want BridgeUnavailable", err, err)
	}
	if !strings.Contains(bu.Msg, timeoutText) {
		t.Fatalf("message lacks raw timeout: %q", bu.Msg)
	}
}

func TestPlainFailureIsNotRetried(t *testing.T) {
	calls := withSend(t, []map[string]any{
		{"ok": false, "error": "boom"},
		{"ok": true, "result": map[string]any{}},
	})
	_, err := Call("eval", nil)
	if err == nil || *calls != 1 {
		t.Fatalf("err=%v calls=%d want 1 call and an error", err, *calls)
	}
}

func TestAsleepNote(t *testing.T) {
	old := healthFunc
	t.Cleanup(func() { healthFunc = old })

	healthFunc = func() any {
		return map[string]any{"pollers": 0, "last_poll_seconds_ago": 266}
	}
	note := AsleepNote()
	if !strings.Contains(note, "background worker is asleep") || !strings.Contains(note, "last poll 266s ago") {
		t.Fatalf("asleep note = %q", note)
	}

	healthFunc = func() any { return map[string]any{"pollers": 2} }
	if note := AsleepNote(); note != "" {
		t.Fatalf("awake note = %q want empty", note)
	}

	// Unreadable is never dressed up as a nap.
	for _, junk := range []any{
		map[string]any{"pollers": "n/a"},
		map[string]any{"pollers": "0"},
		map[string]any{},
		Unreadable,
	} {
		healthFunc = func() any { return junk }
		note := AsleepNote()
		if !strings.Contains(note, "not in a readable form") || strings.Contains(note, "asleep") {
			t.Fatalf("junk %v note = %q want squatter sentence, never asleep", junk, note)
		}
	}

	healthFunc = func() any { return NoAnswer }
	if note := AsleepNote(); note != "" {
		t.Fatalf("no-answer note = %q want empty", note)
	}
}

func TestHealthStateRows(t *testing.T) {
	cases := []struct {
		label string
		in    any
		want  string
	}{
		{"pollers 0 asleep", map[string]any{"pollers": 0}, "asleep"},
		{"pollers 2 awake", map[string]any{"pollers": 2}, "awake"},
		{"junk string unreadable", map[string]any{"pollers": "n/a"}, "unreadable"},
		{"numeric string unreadable", map[string]any{"pollers": "0"}, "unreadable"},
		{"non-dict unreadable", []any{"ok"}, "unreadable"},
		{"nil no answer", nil, "no answer"},
		{"marker no answer", NoAnswer, "no answer"},
		{"marker unreadable", Unreadable, "unreadable"},
		{"bool pollers unreadable", map[string]any{"pollers": true}, "unreadable"},
	}
	for _, tc := range cases {
		if got := HealthState(tc.in); got != tc.want {
			t.Fatalf("%s: HealthState = %q want %q", tc.label, got, tc.want)
		}
	}
	if got := NotAwakeNote("unreadable"); !strings.Contains(got, "readable form") {
		t.Fatalf("notAwake unreadable = %q", got)
	}
	if got := NotAwakeNote("asleep"); !strings.Contains(got, "nothing is polling") {
		t.Fatalf("notAwake asleep = %q", got)
	}
	if got := NotAwakeNote("no answer"); got != "the bridge is not answering" {
		t.Fatalf("notAwake no answer = %q", got)
	}
}

func TestBridgeURLLoopbackOnly(t *testing.T) {
	t.Setenv("DIA_BRIDGE", "https://example.com")
	if _, err := BridgeURL(); err == nil || !strings.Contains(err.Error(), "loopback") {
		t.Fatalf("https bridge err = %v", err)
	}
	t.Setenv("DIA_BRIDGE", "http://192.168.1.9:9777")
	if _, err := BridgeURL(); err == nil {
		t.Fatal("non-loopback http must be refused: the token would leak")
	}
	t.Setenv("DIA_BRIDGE", "http://localhost:9777/")
	got, err := BridgeURL()
	if err != nil || got != "http://localhost:9777" {
		t.Fatalf("localhost bridge = %q %v", got, err)
	}
	t.Setenv("DIA_BRIDGE", "")
	got, err = BridgeURL()
	if err != nil || got != "http://127.0.0.1:9777" {
		t.Fatalf("default bridge = %q %v", got, err)
	}
}

func TestHealthAgainstRealServer(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"ok":true,"pollers":0}`)
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	t.Setenv("DIA_BRIDGE", server.URL)

	old := healthFunc
	healthFunc = fetchHealth
	defer func() { healthFunc = old }()
	h := Health()
	if HealthState(h) != "asleep" {
		t.Fatalf("real health state = %q (%v)", HealthState(h), h)
	}
	if _, isMap := h.(map[string]any); !isMap {
		t.Fatalf("health type = %T", h)
	}
}

func TestHealthJunkBodiesAreUnreadable(t *testing.T) {
	bodies := map[string]string{
		"html 404":     "<html>404</html>",
		"empty":        "",
		"json array":   `[1,2]`,
		"invalid json": `{nope`,
	}
	for name, body := range bodies {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, body)
		}))
		t.Setenv("DIA_BRIDGE", server.URL)
		if got := fetchHealth(); got != Unreadable {
			t.Fatalf("%s: fetchHealth = %v want Unreadable", name, got)
		}
		server.Close()
	}
	// A non-200 answer with a body is still something answered.
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, `{"ok":true,"pollers":3}`)
	}))
	defer server.Close()
	t.Setenv("DIA_BRIDGE", server.URL)
	if got := fetchHealth(); got != Unreadable {
		t.Fatalf("404 health = %v want Unreadable", got)
	}
}

func TestCountShapes(t *testing.T) {
	if v, ok := Count(3); !ok || v != 3 {
		t.Fatalf("int count %v %v", v, ok)
	}
	if v, ok := Count(json.Number("4")); !ok || v != 4 {
		t.Fatalf("number count %v %v", v, ok)
	}
	for _, junk := range []any{"0", true, nil, 1.5, map[string]any{}} {
		if v, ok := Count(junk); ok {
			t.Fatalf("junk %v counted as %v", junk, v)
		}
	}
}

func captureSend(t *testing.T, fn func(env map[string]any, timeout time.Duration) (map[string]any, error)) *[]map[string]any {
	t.Helper()
	var sent []map[string]any
	old := sendFunc
	sendFunc = func(body []byte, timeout time.Duration) (map[string]any, error) {
		var env map[string]any
		if err := json.Unmarshal(body, &env); err != nil {
			t.Fatalf("unmarshal sent body: %v", err)
		}
		sent = append(sent, env)
		return fn(env, timeout)
	}
	oldHealth := healthFunc
	healthFunc = func() any { return map[string]any{"pollers": 1} }
	t.Cleanup(func() { sendFunc = old; healthFunc = oldHealth })
	return &sent
}

func TestPostStampsAgentWithoutMutatingCallerMap(t *testing.T) {
	sent := captureSend(t, func(env map[string]any, timeout time.Duration) (map[string]any, error) {
		return map[string]any{"ok": true}, nil
	})

	callerCmd := map[string]any{"type": "eval", "expression": "1+1"}
	if _, err := Post(callerCmd, 5*time.Second); err != nil {
		t.Fatalf("Post: %v", err)
	}
	if _, mutated := callerCmd["agent"]; mutated {
		t.Fatalf("Post mutated caller map: %v", callerCmd)
	}
	if len(*sent) != 1 {
		t.Fatalf("sent count = %d want 1", len(*sent))
	}
	cmd, ok := (*sent)[0]["cmd"].(map[string]any)
	if !ok {
		t.Fatalf("wire cmd = %T", (*sent)[0]["cmd"])
	}
	if got, _ := cmd["agent"].(string); got != lease.AgentID || got == "" {
		t.Fatalf("wire cmd.agent = %q want %q", got, lease.AgentID)
	}

	// Pre-set agent in caller map must be overwritten on the wire without mutating caller map.
	spoofCmd := map[string]any{"type": "release", "agent": "other-agent"}
	if _, err := Post(spoofCmd, 5*time.Second); err != nil {
		t.Fatalf("Post spoof: %v", err)
	}
	if spoofCmd["agent"] != "other-agent" {
		t.Fatalf("Post mutated caller spoofCmd: %v", spoofCmd)
	}
	wireSpoof := (*sent)[1]["cmd"].(map[string]any)
	if got, _ := wireSpoof["agent"].(string); got != lease.AgentID {
		t.Fatalf("wire spoof cmd.agent = %q want %q", got, lease.AgentID)
	}
}

func TestErrorTypeStrings(t *testing.T) {
	bu := &BridgeUnavailable{Msg: "bridge down"}
	if bu.Error() != "bridge down" {
		t.Fatalf("BridgeUnavailable.Error() = %q", bu.Error())
	}
	tc := &TabClosed{Msg: "no such tab: 9"}
	if tc.Error() != "no such tab: 9" {
		t.Fatalf("TabClosed.Error() = %q", tc.Error())
	}
}

func TestToken(t *testing.T) {
	old := TokenPath
	t.Cleanup(func() { TokenPath = old })

	tokFile := filepath.Join(t.TempDir(), ".bridge-token")
	if err := os.WriteFile(tokFile, []byte("  secret-token-123 \n"), 0o600); err != nil {
		t.Fatal(err)
	}
	TokenPath = tokFile
	got, err := Token()
	if err != nil {
		t.Fatalf("Token(): %v", err)
	}
	if got != "secret-token-123" {
		t.Fatalf("Token() = %q want %q", got, "secret-token-123")
	}

	TokenPath = filepath.Join(t.TempDir(), "does-not-exist")
	if _, err := Token(); err == nil {
		t.Fatal("Token() on missing file: want error, got nil")
	}
}

func setupSendEnv(t *testing.T, serverURL, token string) {
	t.Helper()
	t.Setenv("DIA_BRIDGE", serverURL)
	oldTokenPath := TokenPath
	tokFile := filepath.Join(t.TempDir(), ".bridge-token")
	if err := os.WriteFile(tokFile, []byte(token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	TokenPath = tokFile
	t.Cleanup(func() { TokenPath = oldTokenPath })
}

func TestSendFuncHTTPStatusHandling(t *testing.T) {
	t.Run("200 OK sends headers and decodes JSON", func(t *testing.T) {
		var gotMethod, gotPath, gotCT, gotTok string
		var gotBody []byte
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotMethod = r.Method
			gotPath = r.URL.Path
			gotCT = r.Header.Get("content-type")
			gotTok = r.Header.Get("x-bridge-token")
			gotBody, _ = io.ReadAll(r.Body)
			w.Header().Set("content-type", "application/json")
			fmt.Fprint(w, `{"ok":true,"result":{"value":42}}`)
		}))
		defer srv.Close()
		setupSendEnv(t, srv.URL, "tok-abc")

		out, err := sendFunc([]byte(`{"cmd":{"type":"ping"}}`), 2*time.Second)
		if err != nil {
			t.Fatalf("sendFunc 200: %v", err)
		}
		if gotMethod != http.MethodPost || gotPath != "/request" {
			t.Fatalf("request = %s %s", gotMethod, gotPath)
		}
		if gotCT != "application/json" || gotTok != "tok-abc" {
			t.Fatalf("headers ct=%q tok=%q", gotCT, gotTok)
		}
		if string(gotBody) != `{"cmd":{"type":"ping"}}` {
			t.Fatalf("body = %q", string(gotBody))
		}
		if ok, _ := out["ok"].(bool); !ok {
			t.Fatalf("out = %v want ok=true", out)
		}
	})

	t.Run("403 structured bridge JSON preserves error and forces ok false", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			fmt.Fprint(w, `{"ok":false,"error":"forbidden: missing or bad x-bridge-token"}`)
		}))
		defer srv.Close()
		setupSendEnv(t, srv.URL, "bad-tok")

		out, err := sendFunc([]byte(`{}`), 2*time.Second)
		if err != nil {
			t.Fatalf("sendFunc 403 JSON: unexpected err %v", err)
		}
		if ok, exists := out["ok"].(bool); !exists || ok {
			t.Fatalf("403 out[ok] = %v (exists=%v) want false", ok, exists)
		}
		if msg, _ := out["error"].(string); !strings.Contains(msg, "forbidden") {
			t.Fatalf("403 out[error] = %q want forbidden text", msg)
		}
	})

	t.Run("409 structured bridge JSON forces ok false even if payload says ok true", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusConflict)
			fmt.Fprint(w, `{"ok":true,"error":"reload refused: 1 command in flight"}`)
		}))
		defer srv.Close()
		setupSendEnv(t, srv.URL, "tok")

		out, err := sendFunc([]byte(`{}`), 2*time.Second)
		if err != nil {
			t.Fatalf("sendFunc 409 JSON: unexpected err %v", err)
		}
		if ok, exists := out["ok"].(bool); !exists || ok {
			t.Fatalf("409 out[ok] = %v (exists=%v) want false", ok, exists)
		}
		if msg, _ := out["error"].(string); !strings.Contains(msg, "reload refused") {
			t.Fatalf("409 out[error] = %q want reload refused text", msg)
		}
	})

	t.Run("empty 401 returns BridgeUnavailable with status code", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
		}))
		defer srv.Close()
		setupSendEnv(t, srv.URL, "tok")

		_, err := sendFunc([]byte(`{}`), 2*time.Second)
		var bu *BridgeUnavailable
		if !errors.As(err, &bu) || !strings.Contains(bu.Msg, "401") {
			t.Fatalf("401 empty err = %T (%v) want *BridgeUnavailable mentioning 401", err, err)
		}
	})

	t.Run("empty 500 returns BridgeUnavailable with status code", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}))
		defer srv.Close()
		setupSendEnv(t, srv.URL, "tok")

		_, err := sendFunc([]byte(`{}`), 2*time.Second)
		var bu *BridgeUnavailable
		if !errors.As(err, &bu) || !strings.Contains(bu.Msg, "500") {
			t.Fatalf("500 empty err = %T (%v) want *BridgeUnavailable mentioning 500", err, err)
		}
	})

	t.Run("HTML 500 returns BridgeUnavailable with status code", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
			fmt.Fprint(w, `<html><body>500 Internal Server Error</body></html>`)
		}))
		defer srv.Close()
		setupSendEnv(t, srv.URL, "tok")

		_, err := sendFunc([]byte(`{}`), 2*time.Second)
		var bu *BridgeUnavailable
		if !errors.As(err, &bu) || !strings.Contains(bu.Msg, "500") {
			t.Fatalf("500 HTML err = %T (%v) want *BridgeUnavailable mentioning 500", err, err)
		}
	})

	t.Run("non-2xx JSON without non-empty error string returns BridgeUnavailable", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusBadGateway)
			fmt.Fprint(w, `{"ok":true}`)
		}))
		defer srv.Close()
		setupSendEnv(t, srv.URL, "tok")

		_, err := sendFunc([]byte(`{}`), 2*time.Second)
		var bu *BridgeUnavailable
		if !errors.As(err, &bu) || !strings.Contains(bu.Msg, "502") {
			t.Fatalf("502 JSON without error err = %T (%v) want *BridgeUnavailable mentioning 502", err, err)
		}
	})

	t.Run("connection failure returns BridgeUnavailable", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		url := srv.URL
		srv.Close()
		setupSendEnv(t, url, "tok")

		_, err := sendFunc([]byte(`{}`), 2*time.Second)
		var bu *BridgeUnavailable
		if !errors.As(err, &bu) {
			t.Fatalf("connection failure err = %T (%v) want *BridgeUnavailable", err, err)
		}
	})
}

func TestTabClosePropagatesBridgeErrors(t *testing.T) {
	tab := &Tab{ID: 42}

	t.Run("ok response returns nil and stamps agent", func(t *testing.T) {
		sent := captureSend(t, func(env map[string]any, timeout time.Duration) (map[string]any, error) {
			return map[string]any{"ok": true}, nil
		})
		if err := tab.Close(); err != nil {
			t.Fatalf("Close ok: %v", err)
		}
		cmd := (*sent)[0]["cmd"].(map[string]any)
		if cmd["type"] != "close_tab" || cmd["tabId"] != float64(42) || cmd["agent"] != lease.AgentID {
			t.Fatalf("close_tab cmd = %v", cmd)
		}
	})

	t.Run("bridge error payload is returned", func(t *testing.T) {
		captureSend(t, func(env map[string]any, timeout time.Duration) (map[string]any, error) {
			return map[string]any{"ok": false, "error": "tab not owned"}, nil
		})
		err := tab.Close()
		if err == nil || !strings.Contains(err.Error(), "tab not owned") {
			t.Fatalf("Close bridge error = %v want tab not owned", err)
		}
	})

	t.Run("no such tab maps to TabClosed", func(t *testing.T) {
		captureSend(t, func(env map[string]any, timeout time.Duration) (map[string]any, error) {
			return map[string]any{"ok": false, "error": "no such tab: 42"}, nil
		})
		err := tab.Close()
		var tc *TabClosed
		if !errors.As(err, &tc) {
			t.Fatalf("Close no such tab err = %T (%v) want *TabClosed", err, err)
		}
	})

	t.Run("timeout maps to BridgeUnavailable", func(t *testing.T) {
		captureSend(t, func(env map[string]any, timeout time.Duration) (map[string]any, error) {
			return map[string]any{"ok": false, "error": timeoutText}, nil
		})
		err := tab.Close()
		var bu *BridgeUnavailable
		if !errors.As(err, &bu) {
			t.Fatalf("Close timeout err = %T (%v) want *BridgeUnavailable", err, err)
		}
	})
}

func TestClaimValidationAndAgentStamp(t *testing.T) {
	t.Run("valid integral float64 tabId and windowId", func(t *testing.T) {
		sent := captureSend(t, func(env map[string]any, timeout time.Duration) (map[string]any, error) {
			return map[string]any{
				"ok":     true,
				"result": map[string]any{"tabId": float64(77), "windowId": float64(5)},
			}, nil
		})
		tab, err := Claim("https://example.com", true)
		if err != nil {
			t.Fatalf("Claim: %v", err)
		}
		if tab.ID != 77 || tab.WindowID == nil || *tab.WindowID != 5 {
			t.Fatalf("Claim tab = %+v", tab)
		}
		cmd := (*sent)[0]["cmd"].(map[string]any)
		if cmd["type"] != "claim" || cmd["url"] != "https://example.com" || cmd["active"] != true || cmd["agent"] != lease.AgentID {
			t.Fatalf("claim cmd = %v", cmd)
		}
	})

	for _, bad := range []struct {
		name  string
		tabID any
	}{
		{"fractional float64", 12.5},
		{"NaN", math.NaN()},
		{"+Inf", math.Inf(1)},
		{"-Inf", math.Inf(-1)},
		{"string", "77"},
		{"nil", nil},
	} {
		t.Run("rejects "+bad.name, func(t *testing.T) {
			captureSend(t, func(env map[string]any, timeout time.Duration) (map[string]any, error) {
				return map[string]any{
					"ok":     true,
					"result": map[string]any{"tabId": bad.tabID},
				}, nil
			})
			tab, err := Claim("https://example.com", false)
			if err == nil || tab != nil {
				t.Fatalf("Claim(%s) = (%+v, %v) want error", bad.name, tab, err)
			}
		})
	}

	t.Run("rejects non-map result", func(t *testing.T) {
		captureSend(t, func(env map[string]any, timeout time.Duration) (map[string]any, error) {
			return map[string]any{"ok": true, "result": "not-a-map"}, nil
		})
		if _, err := Claim("https://example.com", false); err == nil {
			t.Fatal("Claim non-map result: want error")
		}
	})
}

func TestTabMethods(t *testing.T) {
	t.Run("JS returns value and handles non-map and errors", func(t *testing.T) {
		sent := captureSend(t, func(env map[string]any, timeout time.Duration) (map[string]any, error) {
			return map[string]any{"ok": true, "result": map[string]any{"value": "hello"}}, nil
		})
		tab := &Tab{ID: 11}
		v, err := tab.JS("document.title")
		if err != nil || v != "hello" {
			t.Fatalf("JS = (%v, %v) want (hello, nil)", v, err)
		}
		cmd := (*sent)[0]["cmd"].(map[string]any)
		if cmd["type"] != "eval" || cmd["tabId"] != float64(11) || cmd["expression"] != "document.title" || cmd["agent"] != lease.AgentID {
			t.Fatalf("JS cmd = %v", cmd)
		}

		captureSend(t, func(env map[string]any, timeout time.Duration) (map[string]any, error) {
			return map[string]any{"ok": true, "result": "raw"}, nil
		})
		v, err = tab.JS("1")
		if err != nil || v != nil {
			t.Fatalf("JS non-map = (%v, %v) want (nil, nil)", v, err)
		}

		captureSend(t, func(env map[string]any, timeout time.Duration) (map[string]any, error) {
			return map[string]any{"ok": false, "error": "no such tab: 11"}, nil
		})
		_, err = tab.JS("1")
		var tc *TabClosed
		if !errors.As(err, &tc) {
			t.Fatalf("JS closed err = %T (%v) want *TabClosed", err, err)
		}
	})

	t.Run("Reload sends tab_go with extended timeout", func(t *testing.T) {
		var gotTimeout time.Duration
		sent := captureSend(t, func(env map[string]any, timeout time.Duration) (map[string]any, error) {
			gotTimeout = timeout
			return map[string]any{"ok": true, "result": map[string]any{"loaded": true}}, nil
		})
		tab := &Tab{ID: 12}
		res, err := tab.Reload(15)
		if err != nil {
			t.Fatalf("Reload: %v", err)
		}
		if m, ok := res.(map[string]any); !ok || m["loaded"] != true {
			t.Fatalf("Reload res = %v", res)
		}
		wantTimeout := TabWait + 15*time.Second + 10*time.Second
		if gotTimeout != wantTimeout {
			t.Fatalf("Reload timeout = %v want %v", gotTimeout, wantTimeout)
		}
		cmd := (*sent)[0]["cmd"].(map[string]any)
		if cmd["type"] != "tab_go" || cmd["action"] != "reload" || cmd["wait"] != float64(15) || cmd["agent"] != lease.AgentID {
			t.Fatalf("Reload cmd = %v", cmd)
		}
	})

	t.Run("CDP defaults nil params and extracts result", func(t *testing.T) {
		sent := captureSend(t, func(env map[string]any, timeout time.Duration) (map[string]any, error) {
			return map[string]any{"ok": true, "result": map[string]any{"result": map[string]any{"frameId": "f1"}}}, nil
		})
		tab := &Tab{ID: 13}
		res, err := tab.CDP("Page.getFrameTree", nil)
		if err != nil {
			t.Fatalf("CDP: %v", err)
		}
		if m, ok := res.(map[string]any); !ok || m["frameId"] != "f1" {
			t.Fatalf("CDP res = %v", res)
		}
		cmd := (*sent)[0]["cmd"].(map[string]any)
		if cmd["type"] != "cdp" || cmd["method"] != "Page.getFrameTree" || cmd["agent"] != lease.AgentID {
			t.Fatalf("CDP cmd = %v", cmd)
		}
		if params, ok := cmd["params"].(map[string]any); !ok || len(params) != 0 {
			t.Fatalf("CDP nil params = %#v want empty map", cmd["params"])
		}

		captureSend(t, func(env map[string]any, timeout time.Duration) (map[string]any, error) {
			return map[string]any{"ok": true, "result": nil}, nil
		})
		if res, err := tab.CDP("Runtime.enable", map[string]any{"a": 1}); err != nil || res != nil {
			t.Fatalf("CDP nil result = (%v, %v) want (nil, nil)", res, err)
		}
	})

	t.Run("Network filters requests and handles errors", func(t *testing.T) {
		sent := captureSend(t, func(env map[string]any, timeout time.Duration) (map[string]any, error) {
			return map[string]any{
				"ok": true,
				"result": map[string]any{
					"requests": []any{
						map[string]any{"url": "https://api.example.com/v1"},
						"ignore-non-map",
						map[string]any{"url": "https://api.example.com/v2"},
					},
				},
			}, nil
		})
		tab := &Tab{ID: 14}
		reqs, err := tab.Network("api.example.com", 10)
		if err != nil {
			t.Fatalf("Network: %v", err)
		}
		if len(reqs) != 2 || reqs[0]["url"] != "https://api.example.com/v1" || reqs[1]["url"] != "https://api.example.com/v2" {
			t.Fatalf("Network reqs = %v", reqs)
		}
		cmd := (*sent)[0]["cmd"].(map[string]any)
		if cmd["type"] != "network" || cmd["filter"] != "api.example.com" || cmd["limit"] != float64(10) || cmd["agent"] != lease.AgentID {
			t.Fatalf("Network cmd = %v", cmd)
		}

		captureSend(t, func(env map[string]any, timeout time.Duration) (map[string]any, error) {
			return map[string]any{"ok": false, "error": "network failed"}, nil
		})
		if _, err := tab.Network("", 5); err == nil {
			t.Fatal("Network error: want non-nil")
		}
	})

	t.Run("Release stamps agent with and without windowId", func(t *testing.T) {
		sent := captureSend(t, func(env map[string]any, timeout time.Duration) (map[string]any, error) {
			return map[string]any{"ok": true}, nil
		})
		win := 99
		(&Tab{ID: 15}).Release()
		(&Tab{ID: 16, WindowID: &win}).Release()

		if len(*sent) != 2 {
			t.Fatalf("Release sent = %d want 2", len(*sent))
		}
		cmd0 := (*sent)[0]["cmd"].(map[string]any)
		if cmd0["type"] != "release" || cmd0["agent"] != lease.AgentID {
			t.Fatalf("Release without window cmd = %v", cmd0)
		}
		if _, hasWin := cmd0["windowId"]; hasWin {
			t.Fatalf("Release without window unexpectedly set windowId: %v", cmd0)
		}
		cmd1 := (*sent)[1]["cmd"].(map[string]any)
		if cmd1["type"] != "release" || cmd1["agent"] != lease.AgentID || cmd1["windowId"] != float64(99) {
			t.Fatalf("Release with window cmd = %v", cmd1)
		}
	})
}
