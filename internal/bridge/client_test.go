package bridge

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/jayptl-me/handcium/internal/lease"
	"github.com/jayptl-me/handcium/internal/sysutil"
)

var (
	neverStarted = map[string]any{"ok": false, "error": "timeout waiting for extension",
		"started": false, "withdrawn": true}
	maybeRan = map[string]any{"ok": false, "error": "timeout waiting for extension",
		"started": true, "withdrawn": false}
	okAnswer = map[string]any{"ok": true, "result": map[string]any{"value": float64(1)}}
)

func runCall(t *testing.T, answers []map[string]any) (map[string]any, []map[string]any) {
	t.Helper()
	var calls []map[string]any
	post := func(path string, payload map[string]any, timeout time.Duration) map[string]any {
		raw, _ := json.Marshal(payload)
		var copy map[string]any
		_ = json.Unmarshal(raw, &copy)
		calls = append(calls, copy)
		i := len(calls) - 1
		if i >= len(answers) {
			i = len(answers) - 1
		}
		return answers[i]
	}
	return Call(post, map[string]any{"type": "status"}, time.Second), calls
}

func TestNeverStartedIsSentAgain(t *testing.T) {
	res, calls := runCall(t, []map[string]any{neverStarted, okAnswer})
	if !sysutil.StrictBool(res["ok"]) || len(calls) != 2 {
		t.Fatalf("res=%v calls=%d", res, len(calls))
	}
	a, _ := json.Marshal(calls[0]["cmd"])
	b, _ := json.Marshal(calls[1]["cmd"])
	if string(a) != string(b) {
		t.Fatalf("second send is different work: %s vs %s", a, b)
	}
}

func TestMaybeRanIsNeverSentAgain(t *testing.T) {
	res, calls := runCall(t, []map[string]any{maybeRan, okAnswer})
	if sysutil.StrictBool(res["ok"]) || len(calls) != 1 {
		t.Fatalf("res=%v calls=%d, a command that may have run must not be re-sent", res, len(calls))
	}
}

func TestSuccessIsSentOnce(t *testing.T) {
	res, calls := runCall(t, []map[string]any{okAnswer})
	if !sysutil.StrictBool(res["ok"]) || len(calls) != 1 {
		t.Fatalf("res=%v calls=%d", res, len(calls))
	}
}

func TestTwoTimeoutsIsTwoSendsNotALoop(t *testing.T) {
	res, calls := runCall(t, []map[string]any{neverStarted, neverStarted})
	if sysutil.StrictBool(res["ok"]) || len(calls) != 2 {
		t.Fatalf("res=%v calls=%d, the retry is one, never a loop", res, len(calls))
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type errReadCloser struct{ err error }

func (e errReadCloser) Read([]byte) (int, error) { return 0, e.err }
func (e errReadCloser) Close() error             { return nil }

func TestServerPost(t *testing.T) {
	t.Run("2xx valid JSON sends token and decodes body", func(t *testing.T) {
		var gotToken, gotCT, gotPath string
		var gotBody map[string]any
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotToken = r.Header.Get("x-bridge-token")
			gotCT = r.Header.Get("content-type")
			gotPath = r.URL.Path
			_ = json.NewDecoder(r.Body).Decode(&gotBody)
			w.Header().Set("content-type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true,"result":"pong"}`))
		}))
		defer ts.Close()

		s := &Server{cfg: Config{Token: "sec-tok", BaseURL: ts.URL + "/"}}
		res := s.Post("/request", map[string]any{"cmd": map[string]any{"type": "ping"}}, 2*time.Second)
		if !truthy(res["ok"]) || res["result"] != "pong" {
			t.Fatalf("res = %v", res)
		}
		if gotToken != "sec-tok" || gotCT != "application/json" || gotPath != "/request" {
			t.Fatalf("headers/path = token:%q ct:%q path:%q", gotToken, gotCT, gotPath)
		}
		if gotBody["cmd"] == nil {
			t.Fatalf("request body = %v", gotBody)
		}
	})

	t.Run("2xx empty or whitespace body decodes to empty map without error", func(t *testing.T) {
		for _, body := range []string{"", "   \n\t "} {
			ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(http.StatusOK)
				_, _ = io.WriteString(w, body)
			}))
			s := &Server{cfg: Config{Token: "tok", BaseURL: ts.URL}}
			res := s.Post("/request", map[string]any{}, time.Second)
			ts.Close()
			if len(res) != 0 {
				t.Fatalf("body %q -> res = %v, want empty map", body, res)
			}
		}
	})

	t.Run("2xx read error returns ok false and error", func(t *testing.T) {
		client := &http.Client{
			Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				return &http.Response{
					StatusCode: http.StatusOK,
					Body:       errReadCloser{err: errors.New("broken stream")},
					Header:     http.Header{},
				}, nil
			}),
		}
		s := &Server{cfg: Config{Token: "tok", BaseURL: "http://127.0.0.1:9999", HTTPClient: client}}
		res := s.Post("/request", map[string]any{}, time.Second)
		if okVal, exists := res["ok"]; !exists || okVal != false {
			t.Fatalf("res = %v, want ok:false", res)
		}
		if !strings.Contains(asString(res["error"]), "broken stream") {
			t.Fatalf("res = %v, want error mentioning broken stream", res)
		}
	})

	t.Run("2xx invalid JSON returns ok false and error", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, "{not valid json")
		}))
		defer ts.Close()

		s := &Server{cfg: Config{Token: "tok", BaseURL: ts.URL}}
		res := s.Post("/request", map[string]any{}, time.Second)
		if okVal, exists := res["ok"]; !exists || okVal != false {
			t.Fatalf("res = %v, want ok:false", res)
		}
		if asString(res["error"]) == "" {
			t.Fatalf("res = %v, want non-empty error", res)
		}
	})

	t.Run("4xx refusal preserves payload and fills missing ok/error", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/with-body":
				w.WriteHeader(http.StatusConflict)
				_, _ = io.WriteString(w, `{"error":"wait until inflight 0"}`)
			case "/no-body":
				w.WriteHeader(http.StatusForbidden)
			}
		}))
		defer ts.Close()

		s := &Server{cfg: Config{Token: "tok", BaseURL: ts.URL}}
		res := s.Post("/with-body", map[string]any{}, time.Second)
		if res["ok"] != false || res["error"] != "wait until inflight 0" {
			t.Fatalf("with-body res = %v", res)
		}
		res2 := s.Post("/no-body", map[string]any{}, time.Second)
		if res2["ok"] != false || !strings.Contains(asString(res2["error"]), "HTTP 403") {
			t.Fatalf("no-body res = %v", res2)
		}
	})

	t.Run("transport and invalid URL errors return ok false", func(t *testing.T) {
		client := &http.Client{
			Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
				return nil, errors.New("dial refused")
			}),
		}
		s := &Server{cfg: Config{Token: "tok", BaseURL: "http://127.0.0.1:9999", HTTPClient: client}}
		res := s.Post("/request", map[string]any{}, 0)
		if res["ok"] != false || !strings.Contains(asString(res["error"]), "dial refused") {
			t.Fatalf("transport err res = %v", res)
		}

		bad := &Server{cfg: Config{Token: "tok", BaseURL: "://bad-url"}}
		resBad := bad.Post("/request", map[string]any{}, time.Second)
		if resBad["ok"] != false || asString(resBad["error"]) == "" {
			t.Fatalf("bad url res = %v", resBad)
		}
	})
}

func TestServerCallMethod(t *testing.T) {
	t.Run("uses injected Poster when configured", func(t *testing.T) {
		var gotPath string
		s := &Server{cfg: Config{
			Poster: func(path string, payload map[string]any, timeout time.Duration) map[string]any {
				gotPath = path
				return map[string]any{"ok": true, "via": "poster"}
			},
		}}
		res := s.Call(map[string]any{"type": "status"}, 2*time.Second)
		if gotPath != "/request" || !truthy(res["ok"]) || res["via"] != "poster" {
			t.Fatalf("gotPath=%q res=%v", gotPath, res)
		}
	})

	t.Run("falls back to Post when Poster is nil", func(t *testing.T) {
		ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, `{"ok":true,"via":"http"}`)
		}))
		defer ts.Close()
		s := &Server{cfg: Config{Token: "tok", BaseURL: ts.URL}}
		res := s.Call(map[string]any{"type": "status"}, time.Second)
		if !truthy(res["ok"]) || res["via"] != "http" {
			t.Fatalf("res = %v", res)
		}
	})
}

func TestIndentJSON(t *testing.T) {
	got := indentJSON(map[string]any{"a": 1})
	if !strings.Contains(got, "\n \"a\": 1\n") {
		t.Fatalf("indentJSON = %q", got)
	}
	if fallback := indentJSON(func() {}); fallback != "{}" {
		t.Fatalf("unmarshalable indentJSON = %q, want {}", fallback)
	}
}

func TestTruncateUTF8(t *testing.T) {
	if got := truncate("hello", 10); got != "hello" {
		t.Fatalf("shorter: %q", got)
	}
	if got := truncate("hello", 5); got != "hello" {
		t.Fatalf("exact: %q", got)
	}
	if got := truncate("hello", 3); got != "hel" {
		t.Fatalf("ascii cut: %q", got)
	}
	if got := truncate("hello", 0); got != "" {
		t.Fatalf("zero limit: %q", got)
	}
	if got := truncate("hello", -5); got != "" {
		t.Fatalf("negative limit: %q", got)
	}

	// "aé" = 'a' (1 byte) + 'é' (2 bytes) = 3 bytes; cutting at 2 must not split 'é'.
	if got := truncate("aé", 2); got != "a" || !utf8.ValidString(got) {
		t.Fatalf("2-byte rune cut: got=%q valid=%v", got, utf8.ValidString(got))
	}
	// "ab😀cd" = 2 + 4 + 2 = 8 bytes; cutting at 3, 4, 5 must yield "ab", cutting at 6 must yield "ab😀".
	emoji := "ab😀cd"
	for _, n := range []int{3, 4, 5} {
		got := truncate(emoji, n)
		if got != "ab" || !utf8.ValidString(got) || len(got) > n {
			t.Fatalf("emoji cut n=%d: got=%q valid=%v", n, got, utf8.ValidString(got))
		}
	}
	if got := truncate(emoji, 6); got != "ab😀" || !utf8.ValidString(got) {
		t.Fatalf("emoji exact boundary n=6: got=%q", got)
	}
	// Single 4-byte rune with limit 2 must return empty valid UTF-8.
	if got := truncate("😀", 2); got != "" || !utf8.ValidString(got) {
		t.Fatalf("single emoji cut n=2: got=%q", got)
	}
}

func TestMainModes(t *testing.T) {
	t.Run("missing token fails closed", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		code := Main([]string{"bridge", "help"}, Config{
			TokenPath: filepath.Join(t.TempDir(), "missing-token"),
		}, &out, &errBuf)
		if code != 1 || !strings.Contains(errBuf.String(), "bridge token missing") {
			t.Fatalf("code=%d err=%q", code, errBuf.String())
		}
	})

	t.Run("help flags and no args", func(t *testing.T) {
		for _, args := range [][]string{
			{"bridge"},
			{"bridge", "-h"},
			{"bridge", "--help"},
			{"bridge", "help"},
		} {
			var out, errBuf bytes.Buffer
			code := Main(args, Config{Token: "tok"}, &out, &errBuf)
			if code != 0 || !strings.Contains(out.String(), "Dia Live Bridge") {
				t.Fatalf("args=%v code=%d out=%q", args, code, out.String())
			}
		}
	})

	t.Run("cmd mode", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		if code := Main([]string{"bridge", "cmd"}, Config{Token: "tok"}, &out, &errBuf); code != 2 {
			t.Fatalf("missing cmd type: code=%d out=%q", code, out.String())
		}

		out.Reset()
		if code := Main([]string{"bridge", "cmd", "eval", "{bad-json"}, Config{Token: "tok"}, &out, &errBuf); code != 1 {
			t.Fatalf("bad json: code=%d out=%q", code, out.String())
		}

		var sentCmd map[string]any
		poster := func(path string, payload map[string]any, timeout time.Duration) map[string]any {
			sentCmd, _ = payload["cmd"].(map[string]any)
			return map[string]any{"ok": true, "result": "done"}
		}
		out.Reset()
		code := Main([]string{"bridge", "cmd", "click", `{"selector":"#ok"}`}, Config{Token: "tok", Poster: poster}, &out, &errBuf)
		if code != 0 || sentCmd["type"] != "click" || sentCmd["selector"] != "#ok" || !strings.Contains(out.String(), `"done"`) {
			t.Fatalf("cmd ok: code=%d cmd=%v out=%q", code, sentCmd, out.String())
		}

		out.Reset()
		failPoster := func(path string, payload map[string]any, timeout time.Duration) map[string]any {
			return map[string]any{"ok": false, "error": "nope"}
		}
		if code := Main([]string{"bridge", "cmd", "status"}, Config{Token: "tok", Poster: failPoster}, &out, &errBuf); code != 1 {
			t.Fatalf("cmd fail: code=%d out=%q", code, out.String())
		}
	})

	t.Run("shot mode standard and raw base64", func(t *testing.T) {
		rawBytes := []byte("fake-png-bytes!!")
		cases := []struct {
			name string
			b64  string
			file string
			ext  string
		}{
			{"std", base64.StdEncoding.EncodeToString(rawBytes), "out.png", "png"},
			{"raw", base64.RawStdEncoding.EncodeToString(rawBytes), "out.jpg", "jpg"},
			{"noext", base64.StdEncoding.EncodeToString(rawBytes), "out", "png"},
		}
		for _, tc := range cases {
			dir := t.TempDir()
			target := filepath.Join(dir, tc.file)
			var gotFormat string
			poster := func(path string, payload map[string]any, timeout time.Duration) map[string]any {
				cmd, _ := payload["cmd"].(map[string]any)
				gotFormat = asString(cmd["format"])
				return map[string]any{"ok": true, "result": map[string]any{"base64": tc.b64}}
			}
			var out, errBuf bytes.Buffer
			code := Main([]string{"bridge", "shot", target}, Config{Token: "tok", Poster: poster}, &out, &errBuf)
			if code != 0 || gotFormat != tc.ext {
				t.Fatalf("%s: code=%d format=%q out=%q err=%q", tc.name, code, gotFormat, out.String(), errBuf.String())
			}
			got, err := os.ReadFile(target)
			if err != nil || !bytes.Equal(got, rawBytes) {
				t.Fatalf("%s: file=%q err=%v", tc.name, got, err)
			}
		}
	})

	t.Run("shot mode rejects missing or empty base64 without writing file", func(t *testing.T) {
		responses := []struct {
			name string
			res  map[string]any
		}{
			{"missing result", map[string]any{"ok": true}},
			{"missing base64", map[string]any{"ok": true, "result": map[string]any{}}},
			{"empty base64", map[string]any{"ok": true, "result": map[string]any{"base64": ""}}},
			{"whitespace base64", map[string]any{"ok": true, "result": map[string]any{"base64": "  \n"}}},
			{"invalid base64", map[string]any{"ok": true, "result": map[string]any{"base64": "!!!not-b64!!!"}}},
			{"not ok", map[string]any{"ok": false, "error": "failed"}},
		}
		for _, tc := range responses {
			target := filepath.Join(t.TempDir(), "shot.png")
			poster := func(path string, payload map[string]any, timeout time.Duration) map[string]any {
				return tc.res
			}
			var out, errBuf bytes.Buffer
			code := Main([]string{"bridge", "shot", target}, Config{Token: "tok", Poster: poster}, &out, &errBuf)
			if code != 1 {
				t.Fatalf("%s: code=%d, want 1 (out=%q)", tc.name, code, out.String())
			}
			if _, err := os.Stat(target); !os.IsNotExist(err) {
				t.Fatalf("%s: file %s should not have been created", tc.name, target)
			}
		}
	})

	t.Run("shot mode write error returns exit 1", func(t *testing.T) {
		dirAsFile := t.TempDir()
		poster := func(path string, payload map[string]any, timeout time.Duration) map[string]any {
			return map[string]any{"ok": true, "result": map[string]any{"base64": base64.StdEncoding.EncodeToString([]byte("abc"))}}
		}
		var out, errBuf bytes.Buffer
		code := Main([]string{"bridge", "shot", dirAsFile}, Config{Token: "tok", Poster: poster}, &out, &errBuf)
		if code != 1 || errBuf.Len() == 0 {
			t.Fatalf("code=%d err=%q", code, errBuf.String())
		}
	})

	t.Run("eval mode", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		if code := Main([]string{"bridge", "eval"}, Config{Token: "tok"}, &out, &errBuf); code != 2 {
			t.Fatalf("missing expr: code=%d", code)
		}

		out.Reset()
		okPoster := func(path string, payload map[string]any, timeout time.Duration) map[string]any {
			return map[string]any{"ok": true, "result": map[string]any{"title": "Hi"}}
		}
		if code := Main([]string{"bridge", "eval", "document.title"}, Config{Token: "tok", Poster: okPoster}, &out, &errBuf); code != 0 || !strings.Contains(out.String(), `"title": "Hi"`) {
			t.Fatalf("eval ok: code=%d out=%q", code, out.String())
		}

		out.Reset()
		failPoster := func(path string, payload map[string]any, timeout time.Duration) map[string]any {
			return map[string]any{"ok": false, "error": "boom"}
		}
		if code := Main([]string{"bridge", "eval", "bad()"}, Config{Token: "tok", Poster: failPoster}, &out, &errBuf); code != 1 || !strings.Contains(out.String(), `"boom"`) {
			t.Fatalf("eval fail: code=%d out=%q", code, out.String())
		}
	})

	t.Run("unknown mode", func(t *testing.T) {
		var out, errBuf bytes.Buffer
		code := Main([]string{"bridge", "bogus"}, Config{Token: "tok"}, &out, &errBuf)
		if code != 2 || !strings.Contains(out.String(), "unknown mode: bogus") {
			t.Fatalf("code=%d out=%q", code, out.String())
		}
	})
}

func TestScopedRefusalKeepsItsOwnSentence(t *testing.T) {
	scoped := map[string]any{"type": "list_tabs", "agent": "one"}
	posts := 0
	answer := func(reply map[string]any) map[string]any {
		return Call(func(string, map[string]any, time.Duration) map[string]any { posts++; return reply }, scoped, time.Second)
	}

	// A 403 origin refusal is written without a scopedProtocol, so the receipt
	// check must not bury the reason the person needs.
	res := answer(map[string]any{"ok": false, "error": "forbidden: untrusted Origin header"})
	said := asString(res["error"])
	if res["ok"] != false || res["code"] != "ERR_SCOPED_UNCONFIRMED" {
		t.Fatalf("res = %v, want a refused scoped command", res)
	}
	if !strings.Contains(said, "untrusted Origin header") {
		t.Fatalf("said = %q, want the origin refusal's own sentence", said)
	}
	if strings.Contains(said, "missing scoped command receipt") {
		t.Fatalf("said = %q, the receipt line replaced the reason", said)
	}

	// A 409 reload refusal is the same shape and must read the same way.
	res = answer(map[string]any{"ok": false, "error": "the browser is still running 2 command(s), so a reload now can leave it silent."})
	if said := asString(res["error"]); !strings.Contains(said, "still running 2 command(s)") {
		t.Fatalf("said = %q, want the reload refusal's own sentence", said)
	}

	// A reply with no sentence keeps the receipt refusal, and nothing replays.
	res = answer(map[string]any{"ok": false})
	if said := asString(res["error"]); !strings.Contains(said, "missing scoped command receipt") {
		t.Fatalf("said = %q, want the receipt refusal when the reply says nothing", said)
	}
	if posts != 3 {
		t.Fatalf("posts = %d, want exactly one post per call and no replay", posts)
	}
}

func TestNamedCallCannotFallBackOrReportPartialCleanupAsSuccess(t *testing.T) {
	calls := 0
	post := func(path string, payload map[string]any, timeout time.Duration) map[string]any {
		calls++
		env, _ := payload["cmd"].(map[string]any)
		cmd, _ := env["command"].(map[string]any)
		if path != lease.ScopedPath || len(env) != 2 || env["type"] != lease.ScopedProtocol || cmd["agent"] != "one" {
			t.Fatal("named call escaped the scoped wire")
		}
		if calls == 1 {
			return neverStarted
		}
		return map[string]any{
			"ok": true, "scopedProtocol": lease.ScopedProtocol, "id": "test", "lease": 1,
			"result": map[string]any{
				"closed": []any{}, "detached": []any{}, "failedToDetach": []any{4}, "failedToClose": []any{},
			},
		}
	}
	if res := Call(post, map[string]any{"type": "release"}, time.Second); res["ok"] != false || calls != 0 {
		t.Fatal("anonymous cleanup reached the bridge")
	}
	if res := Call(post, map[string]any{"type": "status", "agent": "one"}, time.Second); res["ok"] != false || calls != 1 {
		t.Fatal("incompatible receipt replayed or reported as success")
	}
	if res := Call(post, map[string]any{"type": "release", "agent": "one"}, time.Second); res["ok"] != false ||
		res["result"] == nil || calls != 2 {
		t.Fatal("partial cleanup was retried, lost or reported as success")
	}
}
