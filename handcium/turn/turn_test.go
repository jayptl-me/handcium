package turn

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jayptl-me/handcium/handcium/sites"
)

type cdpCall struct {
	Method string
	Params map[string]any
}

// fakeTab serves queued sample/record replies by script marker. The test
// site's scripts are single markers ("SAMPLE", "RECORD", ...) so the
// dispatch never reads a real page's words.
type fakeTab struct {
	mu          sync.Mutex
	id          int
	samples     []string
	sampleErrs  []error
	records     []string
	recordErrs  []error
	lastS       string
	lastR       string
	types       []string
	typeErrs    []error
	sends       []string
	sendErrs    []error
	stops       []string
	stopErrs    []error
	cdpErrs     []error
	cdpCalls    []cdpCall
	reloadErrs  []error
	reloadCount int
	reloaded    bool
	closed      bool
	clearCount  int
	evalScripts []string
}

func (f *fakeTab) ID() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.id != 0 {
		return f.id
	}
	return 7
}

func (f *fakeTab) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = true
	return nil
}

func pop(q []string, last string) (string, string) {
	if len(q) == 0 {
		return last, last
	}
	return q[0], q[0]
}

func popErr(q *[]error) error {
	if len(*q) == 0 {
		return nil
	}
	err := (*q)[0]
	*q = (*q)[1:]
	return err
}

func (f *fakeTab) Eval(_ context.Context, script string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.evalScripts = append(f.evalScripts, script)
	switch {
	case strings.Contains(script, "SAMPLE"):
		if err := popErr(&f.sampleErrs); err != nil {
			return "", err
		}
		f.lastS, _ = pop(f.samples, f.lastS)
		if len(f.samples) > 0 {
			f.samples = f.samples[1:]
		}
		if f.lastS == "" {
			f.lastS = `{"composer":true,"url":"https://chatgpt.com/c/abc12345","assistants":1,"text":""}`
		}
		return f.lastS, nil
	case strings.Contains(script, "RECORD"):
		if err := popErr(&f.recordErrs); err != nil {
			return "", err
		}
		f.lastR, _ = pop(f.records, f.lastR)
		if len(f.records) > 0 {
			f.records = f.records[1:]
		}
		if f.lastR == "" {
			f.lastR = `{"ok":false,"why":"none"}`
		}
		return f.lastR, nil
	case strings.Contains(script, "TYPE"):
		if err := popErr(&f.typeErrs); err != nil {
			return "", err
		}
		if len(f.types) > 0 {
			v := f.types[0]
			f.types = f.types[1:]
			return v, nil
		}
		return `{"ok":true,"draft":"hello"}`, nil
	case strings.Contains(script, "SEND"):
		if err := popErr(&f.sendErrs); err != nil {
			return "", err
		}
		if len(f.sends) > 0 {
			v := f.sends[0]
			f.sends = f.sends[1:]
			return v, nil
		}
		return `{"ok":true}`, nil
	case strings.Contains(script, "STOP"):
		if err := popErr(&f.stopErrs); err != nil {
			return "", err
		}
		if len(f.stops) > 0 {
			v := f.stops[0]
			f.stops = f.stops[1:]
			return v, nil
		}
		return `{"ok":true}`, nil
	case strings.Contains(script, "CLEAR"):
		f.clearCount++
		return `{}`, nil
	default:
		return `{}`, nil
	}
}

func (f *fakeTab) CDP(_ context.Context, method string, params map[string]any) (any, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cdpCalls = append(f.cdpCalls, cdpCall{Method: method, Params: params})
	if err := popErr(&f.cdpErrs); err != nil {
		return nil, err
	}
	return nil, nil
}

func (f *fakeTab) Reload(_ context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reloadCount++
	if err := popErr(&f.reloadErrs); err != nil {
		return err
	}
	f.reloaded = true
	return nil
}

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
	oldA, oldE, oldSP := RecordAfter, RecordEvery, sendPollEvery
	oldCP, oldCE, oldWS := composerPollEvery, composerWakeExtend, wakeSettleS
	oldRW, oldRP, oldAA, oldBH := reloadWait, reloadPollEvery, asleepAfter, bridgeHealthEvery
	oldBP, oldBAN := BridgePollers, BridgeAsleepNote
	RecordAfter, RecordEvery = 10*time.Millisecond, 10*time.Millisecond
	sendPollEvery = 1 * time.Millisecond
	composerPollEvery = 5 * time.Millisecond
	composerWakeExtend = 50 * time.Millisecond
	wakeSettleS = 0
	reloadWait = 50 * time.Millisecond
	reloadPollEvery = 5 * time.Millisecond
	asleepAfter = 25 * time.Millisecond
	bridgeHealthEvery = 5 * time.Millisecond
	one := 1
	BridgePollers = func() *int { return &one }
	BridgeAsleepNote = func() string { return "" }
	t.Cleanup(func() {
		RecordAfter, RecordEvery, sendPollEvery = oldA, oldE, oldSP
		composerPollEvery, composerWakeExtend, wakeSettleS = oldCP, oldCE, oldWS
		reloadWait, reloadPollEvery, asleepAfter, bridgeHealthEvery = oldRW, oldRP, oldAA, oldBH
		BridgePollers, BridgeAsleepNote = oldBP, oldBAN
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

// ---- Commit 1: Send, confirmSent, running, typeByCDP, PressEnter ------------

func TestConfirmSentExistingURLTimesOut(t *testing.T) {
	fastCadence(t)
	site := testSite("RECORD", true, 45)
	site.SendConfirmS = f64p(0.05)
	tab := &fakeTab{
		samples: []string{
			// Existing chat URL with no Stop and no new assistant container.
			`{"composer":true,"stop":false,"assistants":1,"url":"https://chatgpt.com/c/abc12345","text":"prior"}`,
		},
	}
	conv := &Conversation{Tab: tab, Site: site, ChatID: "abc12345", before: 1}
	err := conv.confirmSent(context.Background())
	var te *TurnError
	if !errors.As(err, &te) {
		t.Fatalf("confirmSent on existing chat URL with no turn start: got err=%v, want *TurnError timeout", err)
	}
	if !strings.Contains(te.Error(), "never left the page") {
		t.Fatalf("unexpected TurnError message: %q", te.Error())
	}
}

func TestConfirmSentBootInitializesChatID(t *testing.T) {
	fastCadence(t)
	site := testSite("RECORD", true, 45)
	site.SendConfirmS = f64p(0.05)
	tab := &fakeTab{
		samples: []string{
			// Boot: awaitComposer + Settled on an attached existing chat URL.
			`{"composer":true,"stop":false,"assistants":2,"url":"https://chatgpt.com/c/deadbeef1234","text":"old"}`,
		},
	}
	conv := &Conversation{Tab: tab, Site: site}
	if err := conv.Boot(context.Background(), 1); err != nil {
		t.Fatalf("Boot: %v", err)
	}
	if conv.ChatID != "deadbeef1234" {
		t.Fatalf("Boot did not initialize ChatID from URL: got %q, want %q", conv.ChatID, "deadbeef1234")
	}
	err := conv.confirmSent(context.Background())
	var te *TurnError
	if !errors.As(err, &te) {
		t.Fatalf("confirmSent after Boot on attached chat: got err=%v, want *TurnError", err)
	}
}

func TestRunningSignals(t *testing.T) {
	site := testSite("RECORD", true, 45)
	conv := &Conversation{Site: site, before: 1}

	// Turn 1: brand-new chat gets a conversation ID in the URL -> running true and records ChatID.
	if !conv.running(Sample{URL: "https://chatgpt.com/c/1111aaaa", Assistants: 1}) {
		t.Fatal("new conversation ID on turn 1 must count as running")
	}
	if conv.ChatID != "1111aaaa" {
		t.Fatalf("ChatID = %q, want 1111aaaa", conv.ChatID)
	}
	// Turn 2: same conversation ID with no Stop and no new assistant -> must be false.
	if conv.running(Sample{URL: "https://chatgpt.com/c/1111aaaa", Assistants: 1}) {
		t.Fatal("existing conversation ID must not count as running on turn 2")
	}
	// Stop=true -> running true.
	if !conv.running(Sample{URL: "https://chatgpt.com/c/1111aaaa", Stop: true, Assistants: 1}) {
		t.Fatal("Stop=true must count as running")
	}
	// Assistants > before -> running true.
	if !conv.running(Sample{URL: "https://chatgpt.com/c/1111aaaa", Assistants: 2}) {
		t.Fatal("Assistants > before must count as running")
	}
	// Brand-new conversation ID replacing prior -> running true and updates ChatID.
	if !conv.running(Sample{URL: "https://chatgpt.com/c/2222bbbb", Assistants: 1}) {
		t.Fatal("different conversation ID must count as running")
	}
	if conv.ChatID != "2222bbbb" {
		t.Fatalf("ChatID = %q, want 2222bbbb", conv.ChatID)
	}
}

func TestSendEvalErrorDuringPoll(t *testing.T) {
	fastCadence(t)
	evalErr := errors.New("send button eval failed")
	tab := &fakeTab{
		types:    []string{`{"ok":true,"draft":"hello world"}`},
		sendErrs: []error{evalErr},
	}
	conv := &Conversation{Tab: tab, Site: testSite("RECORD", true, 45)}
	err := conv.Send(context.Background(), "hello world")
	if !errors.Is(err, evalErr) {
		t.Fatalf("Send err = %v, want %v", err, evalErr)
	}
	if len(tab.cdpCalls) != 0 {
		t.Fatalf("expected no CDP calls after SEND eval error, got %+v", tab.cdpCalls)
	}
}

func TestSendSuccessAndCDPFallback(t *testing.T) {
	fastCadence(t)
	// Direct type lands, send button clicks, confirmSent sees Stop.
	tab := &fakeTab{
		types:   []string{`{"ok":true,"draft":"hello world"}`},
		sends:   []string{`{"ok":true}`},
		samples: []string{`{"composer":true,"stop":true,"assistants":0,"url":"https://chatgpt.com/c/abc12345"}`},
	}
	conv := &Conversation{Tab: tab, Site: testSite("RECORD", true, 45)}
	if err := conv.Send(context.Background(), "hello world"); err != nil {
		t.Fatalf("Send direct: %v", err)
	}

	// Type returns empty draft -> falls back to typeByCDP -> lands -> send ok.
	tab2 := &fakeTab{
		types: []string{`{"ok":true,"draft":""}`},
		sends: []string{`{"ok":true}`},
		samples: []string{
			`{"composer":true,"draft":"hello via cdp","url":"https://chatgpt.com/"}`,
			`{"composer":true,"stop":true,"assistants":1,"url":"https://chatgpt.com/c/abc12345"}`,
		},
	}
	conv2 := &Conversation{Tab: tab2, Site: testSite("RECORD", true, 45)}
	if err := conv2.Send(context.Background(), "hello via cdp"); err != nil {
		t.Fatalf("Send CDP fallback: %v", err)
	}
	if len(tab2.cdpCalls) != 1 || tab2.cdpCalls[0].Method != "Input.insertText" {
		t.Fatalf("expected Input.insertText CDP call, got %+v", tab2.cdpCalls)
	}

	// Send button never reports ok:true -> falls back to pressEnterKeys -> confirms sent.
	sends := make([]string, 40)
	for i := range sends {
		sends[i] = `{"ok":false}`
	}
	tab3 := &fakeTab{
		types:   []string{`{"ok":true,"draft":"hello enter"}`},
		sends:   sends,
		samples: []string{`{"composer":true,"stop":true,"assistants":1,"url":"https://chatgpt.com/c/abc12345"}`},
	}
	conv3 := &Conversation{Tab: tab3, Site: testSite("RECORD", true, 45)}
	if err := conv3.Send(context.Background(), "hello enter"); err != nil {
		t.Fatalf("Send Enter fallback: %v", err)
	}
	if len(tab3.cdpCalls) != 2 || tab3.cdpCalls[0].Method != "Input.dispatchKeyEvent" {
		t.Fatalf("expected keyDown/keyUp CDP fallback, got %+v", tab3.cdpCalls)
	}

	// Context cancelled during send polling returns ctx.Err().
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	tab4 := &fakeTab{
		types: []string{`{"ok":true,"draft":"hello cancel"}`},
		sends: []string{`{"ok":false}`},
	}
	conv4 := &Conversation{Tab: tab4, Site: testSite("RECORD", true, 45)}
	if err := conv4.Send(ctx, "hello cancel"); !errors.Is(err, context.Canceled) {
		t.Fatalf("Send cancel err = %v, want context.Canceled", err)
	}
}

func TestSendErrorPaths(t *testing.T) {
	fastCadence(t)
	site := testSite("RECORD", true, 45)

	// Type Eval error.
	typeErr := errors.New("type eval boom")
	conv := &Conversation{Tab: &fakeTab{typeErrs: []error{typeErr}}, Site: site}
	if err := conv.Send(context.Background(), "hi"); !errors.Is(err, typeErr) {
		t.Fatalf("got %v, want %v", err, typeErr)
	}

	// Bad JSON from Type.
	conv = &Conversation{Tab: &fakeTab{types: []string{"not-json"}}, Site: site}
	if err := conv.Send(context.Background(), "hi"); err == nil || !strings.Contains(err.Error(), "bad reply") {
		t.Fatalf("got %v, want bad reply TurnError", err)
	}

	// Type ok:false.
	conv = &Conversation{Tab: &fakeTab{types: []string{`{"ok":false,"why":"no composer"}`}}, Site: site}
	if err := conv.Send(context.Background(), "hi"); err == nil || !strings.Contains(err.Error(), "no composer") {
		t.Fatalf("got %v, want no composer TurnError", err)
	}

	// typeByCDP fails with CDP error.
	cdpErr := errors.New("cdp insert failed")
	conv = &Conversation{Tab: &fakeTab{types: []string{`{"ok":true,"draft":""}`}, cdpErrs: []error{cdpErr}}, Site: site}
	if err := conv.Send(context.Background(), "hi"); !errors.Is(err, cdpErr) {
		t.Fatalf("got %v, want %v", err, cdpErr)
	}

	// typeByCDP succeeds but text still didn't land.
	conv = &Conversation{Tab: &fakeTab{
		types:   []string{`{"ok":true,"draft":""}`},
		samples: []string{`{"composer":true,"draft":"unrelated"}`},
	}, Site: site}
	if err := conv.Send(context.Background(), "hi"); err == nil || !strings.Contains(err.Error(), "did not land") {
		t.Fatalf("got %v, want did not land TurnError", err)
	}

	// typeByCDP Sample error.
	sampleErr := errors.New("sample after cdp failed")
	conv = &Conversation{Tab: &fakeTab{
		types:      []string{`{"ok":true,"draft":""}`},
		sampleErrs: []error{sampleErr},
	}, Site: site}
	if err := conv.Send(context.Background(), "hi"); !errors.Is(err, sampleErr) {
		t.Fatalf("got %v, want %v", err, sampleErr)
	}
}

func TestPressEnterAndConfirmSentErrors(t *testing.T) {
	fastCadence(t)
	site := testSite("RECORD", true, 45)

	// PressEnter dispatches keyDown + keyUp and confirms sent.
	tab := &fakeTab{
		samples: []string{`{"composer":true,"stop":true,"assistants":1,"url":"https://chatgpt.com/c/abc12345"}`},
	}
	conv := &Conversation{Tab: tab, Site: site}
	if err := conv.PressEnter(context.Background()); err != nil {
		t.Fatalf("PressEnter: %v", err)
	}
	if len(tab.cdpCalls) != 2 || tab.cdpCalls[0].Params["type"] != "keyDown" || tab.cdpCalls[1].Params["type"] != "keyUp" {
		t.Fatalf("unexpected PressEnter CDP calls: %+v", tab.cdpCalls)
	}

	// PressEnter CDP error returns TurnError.
	tabErr := &fakeTab{cdpErrs: []error{errors.New("cdp down")}}
	convErr := &Conversation{Tab: tabErr, Site: site}
	var te *TurnError
	if err := convErr.PressEnter(context.Background()); !errors.As(err, &te) {
		t.Fatalf("PressEnter CDP err = %v, want *TurnError", err)
	}

	// confirmSent Sample error.
	sampleErr := errors.New("sample failed")
	convSampleErr := &Conversation{Tab: &fakeTab{sampleErrs: []error{sampleErr}}, Site: site}
	if err := convSampleErr.confirmSent(context.Background()); !errors.Is(err, sampleErr) {
		t.Fatalf("confirmSent sample err = %v, want %v", err, sampleErr)
	}

	// confirmSent context cancellation.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	convCancel := &Conversation{
		Tab:    &fakeTab{samples: []string{`{"composer":true,"stop":false,"assistants":0,"url":"https://chatgpt.com/"}`}},
		Site:   site,
		before: 0,
	}
	if err := convCancel.confirmSent(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("confirmSent cancel err = %v, want context.Canceled", err)
	}
}

// ---- Commit 2: Wait hard-settle freshRecord and completed-record handling ---

func TestWaitHardSettleIgnoresStaleUnfinishedRecord(t *testing.T) {
	fastCadence(t)
	RecordAfter = 5 * time.Second // ensure we hit settle_hard_s directly
	tab := &fakeTab{
		samples: []string{`{"composer":true,"stop":true,"assistants":2,"url":"https://chatgpt.com/c/abc12345","text":"Fresh page answer"}`},
		records: []string{`{"ok":true,"status":"active","text":"stale partial","messageId":"m1"}`},
	}
	conv := &Conversation{Tab: tab, Site: testSite("RECORD", true, 0.04)}
	res, err := conv.Wait(context.Background(), WaitOptions{
		Baseline: "", LimitS: 5,
		Base: Record{OK: true, Text: "prior", MessageID: "m1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != "completed" || res.Source != "page" || res.Text != "Fresh page answer" || !res.Done {
		t.Fatalf("got %+v, want completed/page ignoring stale unfinished record", res)
	}
}

func TestWaitHardSettleReturnsFreshCompletedRecord(t *testing.T) {
	fastCadence(t)
	RecordAfter = 5 * time.Second // ensure we hit settle_hard_s directly
	tab := &fakeTab{
		samples: []string{`{"composer":true,"stop":true,"assistants":2,"url":"https://chatgpt.com/c/abc12345","text":"Page text"}`},
		records: []string{`{"ok":true,"status":"done","text":"Exact server record","messageId":"m2"}`},
	}
	var lastProgress string
	conv := &Conversation{Tab: tab, Site: testSite("RECORD", true, 0.04)}
	res, err := conv.Wait(context.Background(), WaitOptions{
		Baseline: "", LimitS: 5,
		Progress: func(text string) { lastProgress = text },
		Base:     Record{OK: true, Text: "prior", MessageID: "m1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != "completed" || res.Source != "record" || res.Text != "Exact server record" || res.MessageID != "m2" || !res.Done {
		t.Fatalf("got %+v, want completed/record with MessageID m2", res)
	}
	if lastProgress != "Exact server record" {
		t.Fatalf("lastProgress = %q, want Exact server record", lastProgress)
	}
	if conv.BeforeCount() != 2 {
		t.Fatalf("BeforeCount = %d, want 2", conv.BeforeCount())
	}
}

func TestWaitHardSettleFreshUnfinishedStalledAndUnstated(t *testing.T) {
	fastCadence(t)
	RecordAfter = 5 * time.Second

	// StatesCompletion=true -> stalled
	tab1 := &fakeTab{
		samples: []string{`{"composer":true,"stop":true,"assistants":2,"url":"https://chatgpt.com/c/abc12345","text":"Page text"}`},
		records: []string{`{"ok":true,"status":"active","text":"  still generating  ","messageId":"m2"}`},
	}
	conv1 := &Conversation{Tab: tab1, Site: testSite("RECORD", true, 0.04)}
	res1, err := conv1.Wait(context.Background(), WaitOptions{
		Baseline: "", LimitS: 5,
		Base: Record{OK: true, Text: "prior", MessageID: "m1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res1.Outcome != "stalled" || res1.Source != "record" || res1.Done || res1.Text != "still generating" {
		t.Fatalf("got %+v, want stalled/record", res1)
	}

	// StatesCompletion=false -> unstated
	tab2 := &fakeTab{
		samples: []string{`{"composer":true,"stop":true,"assistants":2,"url":"https://chatgpt.com/c/abc12345","text":"Page text"}`},
		records: []string{`{"ok":true,"status":"active","text":"  partial unstated  ","messageId":"m2"}`},
	}
	conv2 := &Conversation{Tab: tab2, Site: testSite("RECORD", false, 0.04)}
	res2, err := conv2.Wait(context.Background(), WaitOptions{
		Baseline: "", LimitS: 5,
		Base: Record{OK: true, Text: "prior", MessageID: "m1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res2.Outcome != "unstated" || res2.Source != "record" || res2.Done || res2.Text != "partial unstated" {
		t.Fatalf("got %+v, want unstated/record", res2)
	}
}

// ---- Commit 3: Wait pre-reload c.before update, frozen-tab wake cap, reload -

func TestWaitPreReloadRecordUpdatesBeforeCount(t *testing.T) {
	fastCadence(t)
	site := testSite("RECORD", true, 45)
	site.FreezeS = f64p(1)
	tab := &fakeTab{
		samples: []string{`{"composer":true,"stop":false,"assistants":3,"still":5,"url":"https://chatgpt.com/c/abc12345","text":""}`},
		records: []string{
			`{"ok":false,"why":"not yet"}`, // consumed by empty-page check
			`{"ok":true,"status":"done","text":"Pre-reload server answer","messageId":"m2"}`, // consumed by pre-reload check
		},
	}
	var progressed string
	conv := &Conversation{Tab: tab, Site: site, before: 1}
	res, err := conv.Wait(context.Background(), WaitOptions{
		Baseline: "", LimitS: 5,
		Progress: func(text string) { progressed = text },
		Base:     Record{OK: true, Text: "old", MessageID: "m1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != "completed" || res.Source != "record" || res.Text != "Pre-reload server answer" || res.MessageID != "m2" || res.Reloaded {
		t.Fatalf("got %+v, want completed/record without reload", res)
	}
	if progressed != "Pre-reload server answer" {
		t.Fatalf("progressed = %q, want Pre-reload server answer", progressed)
	}
	if conv.BeforeCount() != 3 {
		t.Fatalf("BeforeCount = %d, want 3 (s.Assistants)", conv.BeforeCount())
	}
}

func TestWaitFrozenWakeCap(t *testing.T) {
	fastCadence(t)
	frozenErr := errors.New("eval failed: " + FrozenMarker)
	stopErr := errors.New("sentinel to bound pre-fix loop")
	tab := &fakeTab{
		sampleErrs: []error{frozenErr, frozenErr, frozenErr, stopErr},
	}
	conv := &Conversation{Tab: tab, Site: testSite("RECORD", true, 45)}
	_, err := conv.Wait(context.Background(), WaitOptions{LimitS: 30})
	var te *TurnError
	if !errors.As(err, &te) {
		t.Fatalf("Wait on persistently frozen tab: got err=%v, want *TurnError after 2 wakes", err)
	}
	if !strings.Contains(te.Error(), "frozen after two reloads") {
		t.Fatalf("unexpected TurnError message: %q", te.Error())
	}
	if tab.reloadCount != 2 {
		t.Fatalf("reloadCount = %d, want 2", tab.reloadCount)
	}
}

func TestWaitFrozenWakeRecoversAndNonFrozenErrors(t *testing.T) {
	fastCadence(t)
	frozenErr := errors.New("eval: " + FrozenMarker)
	tab := &fakeTab{
		sampleErrs: []error{frozenErr},
		samples:    []string{`{"composer":true,"stop":true,"assistants":2,"url":"https://chatgpt.com/c/abc12345","text":"Recovered"}`},
		records:    []string{`{"ok":true,"status":"done","text":"Recovered exact","messageId":"m2"}`},
	}
	conv := &Conversation{Tab: tab, Site: testSite("RECORD", true, 45)}
	res, err := conv.Wait(context.Background(), WaitOptions{LimitS: 5, Base: Record{OK: true, MessageID: "m1"}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != "completed" || res.Text != "Recovered exact" || tab.reloadCount != 1 {
		t.Fatalf("got res=%+v reloadCount=%d", res, tab.reloadCount)
	}

	// Non-frozen sample error returns immediately without reload.
	otherErr := errors.New("connection reset")
	tab2 := &fakeTab{sampleErrs: []error{otherErr}}
	conv2 := &Conversation{Tab: tab2, Site: testSite("RECORD", true, 45)}
	if _, err := conv2.Wait(context.Background(), WaitOptions{LimitS: 5}); !errors.Is(err, otherErr) {
		t.Fatalf("got err=%v, want %v", err, otherErr)
	}
	if tab2.reloadCount != 0 {
		t.Fatalf("expected 0 reloads on non-frozen error, got %d", tab2.reloadCount)
	}
}

func TestWaitEmptyPageRecordCompletes(t *testing.T) {
	fastCadence(t)
	tab := &fakeTab{
		samples: []string{`{"composer":true,"stop":false,"assistants":2,"url":"https://chatgpt.com/c/abc12345","text":""}`},
		records: []string{`{"ok":true,"status":"done","text":"Record-only answer","messageId":"m2"}`},
	}
	var progressed string
	conv := &Conversation{Tab: tab, Site: testSite("RECORD", true, 45), before: 1}
	res, err := conv.Wait(context.Background(), WaitOptions{
		LimitS:   5,
		Progress: func(text string) { progressed = text },
		Base:     Record{OK: true, MessageID: "m1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Outcome != "completed" || res.Source != "record" || res.Text != "Record-only answer" || !res.Done {
		t.Fatalf("got %+v", res)
	}
	if progressed != "Record-only answer" || conv.BeforeCount() != 2 {
		t.Fatalf("progressed=%q before=%d", progressed, conv.BeforeCount())
	}
}

func TestWaitReloadCompletedStalledAndErrors(t *testing.T) {
	fastCadence(t)
	site := testSite("RECORD", true, 45)
	site.FreezeS = f64p(1)

	// Reload reveals new assistant text -> completed with Reloaded=true.
	tab1 := &fakeTab{
		samples: []string{
			`{"composer":true,"stop":false,"assistants":1,"still":5,"url":"https://chatgpt.com/c/abc12345","text":""}`,
			`{"composer":true,"stop":false,"assistants":2,"still":0,"url":"https://chatgpt.com/c/abc12345","text":"After reload"}`,
			`{"composer":true,"stop":false,"assistants":2,"still":0,"url":"https://chatgpt.com/c/abc12345","text":"After reload"}`,
		},
		records: []string{`{"ok":false}`},
	}
	var progressed string
	conv1 := &Conversation{Tab: tab1, Site: site, before: 1}
	res1, err := conv1.Wait(context.Background(), WaitOptions{
		LimitS:   5,
		Progress: func(text string) { progressed = text },
	})
	if err != nil {
		t.Fatal(err)
	}
	if res1.Outcome != "completed" || !res1.Reloaded || res1.Text != "After reload" || conv1.BeforeCount() != 2 {
		t.Fatalf("got %+v before=%d", res1, conv1.BeforeCount())
	}
	if progressed != "After reload" {
		t.Fatalf("progressed = %q", progressed)
	}

	// Reload still empty -> stalled with Reloaded=true.
	tab2 := &fakeTab{
		samples: []string{
			`{"composer":true,"stop":false,"assistants":1,"still":5,"url":"https://chatgpt.com/c/abc12345","text":""}`,
			`{"composer":true,"stop":false,"assistants":1,"still":0,"url":"https://chatgpt.com/c/abc12345","text":""}`,
		},
		records: []string{`{"ok":false}`},
	}
	conv2 := &Conversation{Tab: tab2, Site: site, before: 1}
	res2, err := conv2.Wait(context.Background(), WaitOptions{LimitS: 5})
	if err != nil {
		t.Fatal(err)
	}
	if res2.Outcome != "stalled" || !res2.Reloaded || res2.Text != "" {
		t.Fatalf("got %+v, want stalled/reloaded", res2)
	}

	// Page.reload CDP error returns error.
	cdpErr := errors.New("reload cdp boom")
	tab3 := &fakeTab{
		samples: []string{`{"composer":true,"stop":false,"assistants":1,"still":5,"url":"https://chatgpt.com/c/abc12345","text":""}`},
		records: []string{`{"ok":false}`},
		cdpErrs: []error{cdpErr},
	}
	conv3 := &Conversation{Tab: tab3, Site: site, before: 1}
	if _, err := conv3.Wait(context.Background(), WaitOptions{LimitS: 5}); !errors.Is(err, cdpErr) {
		t.Fatalf("got %v, want %v", err, cdpErr)
	}
}

func TestWaitBridgeAsleepUnreadableCancelAndTimeout(t *testing.T) {
	fastCadence(t)
	site := testSite("RECORD", true, 45)

	// bridge_asleep when pollers == 0.
	zero := 0
	BridgePollers = func() *int { return &zero }
	conv1 := &Conversation{Tab: &fakeTab{}, Site: site}
	res1, err := conv1.Wait(context.Background(), WaitOptions{LimitS: 5})
	if err != nil || res1.Outcome != "bridge_asleep" {
		t.Fatalf("got res=%+v err=%v, want bridge_asleep", res1, err)
	}

	// bridge_unreadable when pollers == nil and BridgeAsleepNote == SquatterNote.
	BridgePollers = func() *int { return nil }
	BridgeAsleepNote = func() string { return SquatterNote }
	res2, err := conv1.Wait(context.Background(), WaitOptions{LimitS: 5})
	if err != nil || res2.Outcome != "bridge_unreadable" || res2.Note != SquatterNote {
		t.Fatalf("got res=%+v err=%v, want bridge_unreadable", res2, err)
	}

	// Cancel while bridge is asleep.
	ctx, cancel := context.WithCancel(context.Background())
	asleepAfter = 5 * time.Second
	bridgeHealthEvery = 50 * time.Millisecond
	go func() {
		time.Sleep(10 * time.Millisecond)
		cancel()
	}()
	res3, err := conv1.Wait(ctx, WaitOptions{LimitS: 5})
	if err != nil || res3.Outcome != "cancelled" {
		t.Fatalf("got res=%+v err=%v, want cancelled", res3, err)
	}

	// Restore healthy bridge for ShouldStop and timeout tests.
	one := 1
	BridgePollers = func() *int { return &one }
	res4, err := conv1.Wait(context.Background(), WaitOptions{
		LimitS:     5,
		ShouldStop: func() bool { return true },
	})
	if err != nil || res4.Outcome != "cancelled" {
		t.Fatalf("ShouldStop: got res=%+v err=%v, want cancelled", res4, err)
	}

	// Timeout with no running/changed -> unknown.
	tabUnknown := &fakeTab{
		samples: []string{`{"composer":true,"stop":false,"assistants":0,"still":0,"url":"https://chatgpt.com/c/u1","text":""}`},
		records: []string{`{"ok":false}`},
	}
	convUnknown := &Conversation{Tab: tabUnknown, Site: site}
	res5, err := convUnknown.Wait(context.Background(), WaitOptions{LimitS: 0.04})
	if err != nil || res5.Outcome != "unknown" || res5.URL != "https://chatgpt.com/c/u1" {
		t.Fatalf("timeout unknown: got res=%+v err=%v", res5, err)
	}

	// Timeout with sawRunning -> stalled.
	tabStalled := &fakeTab{
		samples: []string{`{"composer":true,"stop":true,"assistants":1,"still":0,"url":"https://chatgpt.com/c/s1","text":"partial"}`},
		records: []string{`{"ok":false}`},
	}
	convStalled := &Conversation{Tab: tabStalled, Site: site}
	res6, err := convStalled.Wait(context.Background(), WaitOptions{LimitS: 0.04})
	if err != nil || res6.Outcome != "stalled" || res6.Text != "partial" {
		t.Fatalf("timeout stalled: got res=%+v err=%v", res6, err)
	}
}
