package bridgecommand

import (
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
)

func TestBuildCommand(t *testing.T) {
	allowed := map[string]bool{
		"status": true, "click": true, "eval": true,
		"dom_send": true, "dom_type": true, "wait_for": true, "dom_read": true,
	}
	cases := []struct {
		name    string
		tool    string
		args    map[string]any
		want    map[string]any
		wantErr bool
	}{
		{"a plain call", "status", map[string]any{}, map[string]any{"type": "status"}, false},
		{"arguments survive", "click", map[string]any{"selector": "#x"},
			map[string]any{"type": "click", "selector": "#x"}, false},
		{"a smuggled type builds nothing", "status",
			map[string]any{"type": "dom_send", "tabId": 3}, nil, true},
		{"eval cannot be smuggled through status", "status",
			map[string]any{"type": "eval", "expression": "1"}, nil, true},
		{"a duplicate of the real type is harmless", "status",
			map[string]any{"type": "status"}, map[string]any{"type": "status"}, false},
		{"an unlisted tool builds nothing", "nope", map[string]any{}, nil, true},
		{"timeout stays an argument the bridge never sees as type", "status",
			map[string]any{"timeout": 5}, map[string]any{"type": "status"}, false},
		{"wait_for keeps its timeout", "wait_for",
			map[string]any{"text": "Saved", "timeout": 30},
			map[string]any{"type": "wait_for", "text": "Saved", "timeout": 30}, false},
		{"other tools drop the caller's timeout", "dom_read",
			map[string]any{"tabId": 1, "timeout": 30},
			map[string]any{"type": "dom_read", "tabId": 1}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := BuildCommand(tc.tool, tc.args, allowed)
			if tc.wantErr {
				if got != nil {
					t.Fatalf("got %v, want nil", got)
				}
				if err == "" {
					t.Fatal("an unlisted/smuggled call must say why")
				}
				return
			}
			if err != "" {
				t.Fatalf("unexpected refusal: %s", err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

func TestBuildCommandDoesNotMutateArgs(t *testing.T) {
	args := map[string]any{"type": "status", "timeout": 5}
	if _, err := BuildCommand("status", args, map[string]bool{"status": true}); err != "" {
		t.Fatal(err)
	}
	if args["type"] != "status" || args["timeout"] != 5 {
		t.Fatalf("args mutated: %v", args)
	}
}

func TestURLRefusal(t *testing.T) {
	for _, url := range []string{
		"http://10.0.0.5:9777",
		"https://127.0.0.1:9777",
		"http://bridge.example.com:9777",
		"http://127.0.0.1.evil.example:9777",
	} {
		said := URLRefusal(url)
		if said == "" {
			t.Errorf("%s must be refused", url)
			continue
		}
		if !strings.Contains(said, url) {
			t.Errorf("sentence must name %s: %s", url, said)
		}
		if !strings.Contains(strings.ToLower(said), "nothing was sent") {
			t.Errorf("sentence must say nothing was sent: %s", said)
		}
	}
	for _, url := range []string{
		"http://127.0.0.1:9777",
		"http://[::1]:9777",
		"http://::1",
		"http://localhost:9777",
	} {
		if said := URLRefusal(url); said != "" {
			t.Errorf("%s is this machine, got refusal %q", url, said)
		}
	}
}

func TestHostOf(t *testing.T) {
	cases := map[string]string{
		"http://127.0.0.1:9777":           "127.0.0.1",
		"http://[::1]:9777":               "::1",
		"http://::1":                      "::1",
		"http://LOCALHOST:9777/path":      "localhost",
		"http://user@[::1]:9777":          "::1",
		"http://127.0.0.1.evil.example:9": "127.0.0.1.evil.example",
		"/no-authority":                   "",
	}
	for url, want := range cases {
		if got := HostOf(url); got != want {
			t.Errorf("HostOf(%q) = %q, want %q", url, got, want)
		}
	}
}

func TestTokenRefusalAddedOnce(t *testing.T) {
	once := TokenRefusal("forbidden: missing or bad x-bridge-token")
	if again := TokenRefusal(once); again != once {
		t.Fatalf("token_refusal must be idempotent:\n%q\n%q", once, again)
	}
	if got := TokenRefusal(""); got != TokenRepair {
		t.Fatalf("empty refusal = %q, want the repair alone", got)
	}
	if !strings.HasPrefix(once, "forbidden: missing or bad x-bridge-token. ") {
		t.Fatalf("missing terminator before repair: %q", once)
	}
}

func TestCarriesReloadAndRefusal(t *testing.T) {
	bare := map[string]any{"type": "reload_extension"}
	if !CarriesReload(bare) {
		t.Fatal("a bare reload must be detected")
	}
	batched := map[string]any{"type": "batch", "cmds": []any{
		map[string]any{"type": "click"},
		map[string]any{"type": "batch", "cmds": []any{bare}},
	}}
	if !CarriesReload(batched) {
		t.Fatal("a nested batch reload must be detected")
	}
	if CarriesReload(map[string]any{"type": "click"}) {
		t.Fatal("a click is not a reload")
	}
	if got := ReloadRefusal(bare, 2, false); got == "" ||
		!strings.Contains(got, "still running 2 command(s)") {
		t.Fatalf("inflight reload must be refused, got %q", got)
	}
	if got := ReloadRefusal(bare, 0, false); got != "" {
		t.Fatalf("idle reload must pass, got %q", got)
	}
	if got := ReloadRefusal(bare, 2, true); got != "" {
		t.Fatalf("forced reload must pass, got %q", got)
	}
}

func TestPollDiagnosis(t *testing.T) {
	health := map[string]any{
		"refused_polls":            float64(3),
		"last_refused_seconds_ago": float64(5),
		"refused_since_poll":       true,
		"pollers":                  float64(0),
	}
	said := PollDiagnosis(health)
	if !strings.Contains(said, "token the bridge refuses (3 poll(s), last 5s ago)") {
		t.Fatalf("got %q", said)
	}
	if got := PollDiagnosis(map[string]any{}); got != "" {
		t.Fatalf("empty health must stay silent, got %q", got)
	}
	// A good poll after the refusal means the token is right now.
	health["pollers"] = float64(1)
	health["last_poll_seconds_ago"] = float64(2)
	if got := PollDiagnosis(health); got != "" {
		t.Fatalf("recent good poll must stay silent, got %q", got)
	}
}

func TestLeases(t *testing.T) {
	leases := TouchLease(nil, "agent-a", 100)
	TouchLease(leases, "agent-b", 200)
	TouchLease(leases, "", 9999) // no agent, no lease
	if _, ok := leases[""]; ok {
		t.Fatal("an empty agent must not become a lease")
	}
	// 9m59s survives the 600 s TTL; 10m01s is swept, oldest first.
	gone := ExpiredLeases(leases, 100+601)
	if len(gone) != 1 || gone[0] != "agent-a" {
		t.Fatalf("got %v, want [agent-a]", gone)
	}
	gone = ExpiredLeases(leases, 200+601)
	if len(gone) != 2 || gone[0] != "agent-a" || gone[1] != "agent-b" {
		t.Fatalf("got %v, want oldest first", gone)
	}
	if gone := ExpiredLeases(leases, 100+600); len(gone) != 0 {
		t.Fatalf("exactly on the boundary must survive, got %v", gone)
	}
}

func TestClientIgnoresProxyAndCarriesToken(t *testing.T) {
	var seenToken, seenType string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenToken = r.Header.Get(TokenHeader)
		seenType = r.Header.Get("Content-Type")
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer srv.Close()

	// A dead proxy in the environment must not divert the call.
	t.Setenv("http_proxy", "http://127.0.0.1:1")
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1")

	req, err := NewRequestWithToken("POST", srv.URL+"/request",
		strings.NewReader(`{"cmd":{"type":"status"}}`), "test-token")
	if err != nil {
		t.Fatal(err)
	}
	resp, err := Client().Do(req)
	if err != nil {
		t.Fatalf("call through dead proxy env must still land: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status %d", resp.StatusCode)
	}
	if seenToken != "test-token" {
		t.Fatalf("token header = %q", seenToken)
	}
	if seenType != "application/json" {
		t.Fatalf("content-type = %q", seenType)
	}
	if tr, ok := Client().Transport.(*http.Transport); !ok || tr.Proxy != nil {
		t.Fatal("client transport must have Proxy nil")
	}
}

func TestClientRefusesRedirects(t *testing.T) {
	targetHit := false
	var leakedToken string
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		targetHit = true
		leakedToken = r.Header.Get(TokenHeader)
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer target.Close()

	redirector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/steal", http.StatusFound)
	}))
	defer redirector.Close()

	req, err := NewRequestWithToken(http.MethodPost, redirector.URL+"/request",
		strings.NewReader(`{"cmd":{"type":"status"}}`), "secret-token")
	if err != nil {
		t.Fatal(err)
	}
	resp, err := Client().Do(req)
	if err == nil {
		resp.Body.Close()
		t.Fatal("expected error when server returns HTTP 302 redirect")
	}
	if targetHit {
		t.Fatalf("redirect target was contacted (leaked token: %q)", leakedToken)
	}
}
