package turn

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jayptl-me/handcium/handcium/sites"
)

// fakeTab serves queued sample/record replies by script marker. The test
// site's scripts are single markers ("SAMPLE", "RECORD", ...) so the
// dispatch never reads a real page's words.
type fakeTab struct {
	mu       sync.Mutex
	samples  []string
	records  []string
	lastS    string
	lastR    string
	types    []string
	sends    []string
	reloaded bool
}

func (f *fakeTab) ID() int { return 7 }
func (f *fakeTab) Close() error { return nil }

func pop(q []string, last string) (string, string) {
	if len(q) == 0 {
		return last, last
	}
	return q[0], q[0]
}

func (f *fakeTab) Eval(_ context.Context, script string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch {
	case strings.Contains(script, "SAMPLE"):
		f.lastS, _ = pop(f.samples, f.lastS)
		if len(f.samples) > 0 {
			f.samples = f.samples[1:]
		}
		if f.lastS == "" {
			f.lastS = `{"composer":true,"url":"https://chatgpt.com/c/abc12345","assistants":1,"text":""}`
		}
		return f.lastS, nil
	case strings.Contains(script, "RECORD"):
		f.lastR, _ = pop(f.records, f.lastR)
		if len(f.records) > 0 {
			f.records = f.records[1:]
		}
		if f.lastR == "" {
			f.lastR = `{"ok":false,"why":"none"}`
		}
		return f.lastR, nil
	case strings.Contains(script, "TYPE"):
		if len(f.types) > 0 {
			v := f.types[0]
			f.types = f.types[1:]
			return v, nil
		}
		return `{"ok":true,"draft":"hello"}`, nil
	case strings.Contains(script, "SEND"):
		if len(f.sends) > 0 {
			v := f.sends[0]
			f.sends = f.sends[1:]
			return v, nil
		}
		return `{"ok":true}`, nil
	default:
		return `{}`, nil
	}
}

func (f *fakeTab) CDP(_ context.Context, _ string, _ map[string]any) (any, error) {
	return nil, nil
}

func (f *fakeTab) Reload(_ context.Context) error { f.reloaded = true; return nil }

func testSite(record string, states bool, settleHard float64) *sites.Site {
	return &sites.Site{
		ID: "testsite", Home: "https://example.com/",
		ConvPattern: `/c/([0-9a-f-]{8,})`,
		Composer:    "COMP", Sample: "SAMPLE", Type: "TYPE", Send: "SEND",
		Stop: "STOP", Clear: "CLEAR", Record: record,
		StatesCompletion: states, SettleHardS: &settleHard,
		SampleS: f64p(0.01),
		DoneFunc: func(rec map[string]any) bool {
			return rec["status"] == "done"
		},
	}
}

func f64p(v float64) *float64 { return &v }

func fastCadence(t *testing.T) {
	t.Helper()
	oldA, oldE := RecordAfter, RecordEvery
	RecordAfter, RecordEvery = 10*time.Millisecond, 10*time.Millisecond
	one := 1
	BridgePollers = func() *int { return &one }
	t.Cleanup(func() {
		RecordAfter, RecordEvery = oldA, oldE
		BridgePollers = func() *int { return nil }
	})
}

func TestWaitRecordCompletes(t *testing.T) {
	fastCadence(t)
	tab := &fakeTab{
		samples: []string{`{"composer":true,"stop":true,"assistants":1,"url":"https://chatgpt.com/c/abc12345","text":"Answer"}`},
		records: []string{`{"ok":true,"status":"done","text":"Answer exact","messageId":"m2"}`},
	}
	conv := &Conversation{Tab: tab, Site: testSite("RECORD", true, 45)}
	res, err := conv.Wait(context.Background(), WaitOptions{
		Baseline: "", LimitS: 5,
		Base: Record{OK: true, Text: "old", MessageID: "m1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != "completed" || res.Source != "record" || res.Text != "Answer exact" || !res.Done {
		t.Fatalf("got %+v, want completed/record exact done", res)
	}
	if res.MessageID != "m2" {
		t.Fatalf("messageId = %q", res.MessageID)
	}
}

func TestWaitNoRecordHardSettle(t *testing.T) {
	fastCadence(t)
	// No record script: page text after the hard settle, completion
	// unstated by design (the site's documented no-record path).
	tab := &fakeTab{
		samples: []string{`{"composer":true,"stop":true,"assistants":1,"url":"https://example.com/c/abc12345","text":"Page answer"}`},
	}
	conv := &Conversation{Tab: tab, Site: testSite("", false, 0.15)}
	res, err := conv.Wait(context.Background(), WaitOptions{
		Baseline: "", LimitS: 5,
		Base: Record{OK: false},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != "completed" || res.Source != "page" || res.Text != "Page answer" {
		t.Fatalf("got %+v, want completed/page", res)
	}
}

func TestWaitUnstatedRecord(t *testing.T) {
	fastCadence(t)
	// A record that answers but states no completion is its own outcome,
	// never a false finish.
	tab := &fakeTab{
		samples: []string{`{"composer":true,"stop":true,"assistants":1,"url":"https://example.com/c/abc12345","text":"Partial"}`},
		records: []string{`{"ok":true,"status":"active","text":"Partial text","messageId":"m2"}`},
	}
	conv := &Conversation{Tab: tab, Site: testSite("RECORD", false, 45)}
	res, err := conv.Wait(context.Background(), WaitOptions{
		Baseline: "", LimitS: 5,
		Base: Record{OK: true, Text: "old", MessageID: "m1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != "unstated" || res.Done || res.Text != "Partial text" {
		t.Fatalf("got %+v, want unstated unfinished", res)
	}
}

func TestLandedFlat(t *testing.T) {
	if !Landed("FROM T3 — hi\n\nthere", "FROM T3 — hi\n\n\nthere friend", 24) {
		t.Fatal("newline run should still count as landed")
	}
	if Landed("hello world this is it", "unrelated", 24) {
		t.Fatal("unrelated draft must not count")
	}
}

func TestReceiptRoundTripAndStale(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HANDCIUM_RECEIPTS_DIR", dir)
	id := 42
	mid := "m1"
	ReceiptWrite(Receipt{At: float64(time.Now().UnixMilli()) / 1000.0, Site: "chatgpt", URL: "u", Tab: &id, MessageID: &mid, Sent: "hi"}, "chatgpt", "sess 1/x")
	path := ReceiptPath("chatgpt", "sess 1/x")
	if filepath.Base(path) != "chatgpt-sess1x.json" {
		t.Fatalf("path = %s", path)
	}
	got := ReceiptRead("chatgpt", "sess 1/x")
	if got == nil || got.Sent != "hi" || got.Tab == nil || *got.Tab != 42 {
		t.Fatalf("read back %+v", got)
	}
	// Stale receipt is dropped on read.
	ReceiptWrite(Receipt{At: float64(time.Now().UnixMilli())/1000.0 - ReceiptMaxAgeS - 10, Site: "chatgpt", Sent: "old"}, "chatgpt", "sess 1/x")
	if ReceiptRead("chatgpt", "sess 1/x") != nil {
		t.Fatal("stale receipt must read nil")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("stale receipt file must be cleared, stat err = %v", err)
	}
}

func TestStopNoScript(t *testing.T) {
	site := testSite("", false, 45)
	site.Stop = ""
	conv := &Conversation{Tab: &fakeTab{}, Site: site}
	if conv.Stop(context.Background()) {
		t.Fatal("no stop script must return false at once")
	}
}

func TestSampleParse(t *testing.T) {
	tab := &fakeTab{samples: []string{`{"composer":true,"title":"T","assistants":3,"still":9,"text":"x"}`}}
	conv := &Conversation{Tab: tab, Site: testSite("RECORD", true, 45)}
	s, err := conv.Sample(context.Background())
	if err != nil || !s.Composer || s.Assistants != 3 || s.Still != 9 {
		t.Fatalf("sample %+v err %v", s, err)
	}
	data, _ := json.Marshal(s)
	if !strings.Contains(string(data), `"assistants":3`) {
		t.Fatalf("marshal %s", data)
	}
}

func TestAskWritesRedactedReceiptSnippet(t *testing.T) {
	fastCadence(t)
	dir := t.TempDir()
	t.Setenv("HANDCIUM_RECEIPTS_DIR", dir)

	key := "AIza" + strings.Repeat("Ab1", 14)
	// Place key so it straddles the 400-rune snippet limit: truncating first would leak a prefix,
	// while redacting first keeps the full marker before truncation.
	prompt := strings.Repeat("a", 370) + " " + key + " " + strings.Repeat("z", 20)

	tab := &fakeTab{
		samples: []string{
			`{"composer":true,"url":"https://example.com/c/abc12345","assistants":1,"text":""}`,
		},
		records: []string{
			`{"ok":true,"status":"done","text":"old","messageId":"m1"}`,
		},
		types: []string{
			`{"ok":false,"why":"forced send failure"}`,
		},
	}
	conv := &Conversation{Tab: tab, Site: testSite("RECORD", true, 45), Session: "redact-sess"}
	_, err := conv.Ask(context.Background(), prompt, 5, nil, nil)
	if err == nil {
		t.Fatal("expected Send to fail so first receipt stays on disk")
	}
	got := ReceiptRead("testsite", "redact-sess")
	if got == nil {
		t.Fatal("expected receipt on disk")
	}
	if strings.Contains(got.Sent, "AIza") || strings.Contains(got.Sent, "Ab1Ab1") {
		t.Fatalf("receipt leaked secret: %q", got.Sent)
	}
	if !strings.Contains(got.Sent, "<redacted: google-api-key>") {
		t.Fatalf("receipt missing redaction marker: %q", got.Sent)
	}
	if !strings.HasSuffix(got.Sent, "...") {
		t.Fatalf("long receipt snippet should be truncated with ellipsis: %q", got.Sent)
	}
}

func TestReceiptPermissions(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "receipts-private")
	t.Setenv("HANDCIUM_RECEIPTS_DIR", dir)
	ReceiptWrite(Receipt{At: float64(time.Now().UnixMilli()) / 1000.0, Site: "chatgpt", Sent: "hello"}, "chatgpt", "perm-sess")

	dirInfo, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("stat receipts dir: %v", err)
	}
	if perm := dirInfo.Mode().Perm(); perm != 0o700 {
		t.Fatalf("receipts dir perm = %o, want 0700", perm)
	}
	path := ReceiptPath("chatgpt", "perm-sess")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat receipt: %v", err)
	}
	if perm := info.Mode().Perm(); perm != 0o600 {
		t.Fatalf("receipt perm = %o, want 0600", perm)
	}
}
