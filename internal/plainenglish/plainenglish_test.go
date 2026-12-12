package plainenglish

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

var buttons = []Element{
	{Ref: "e1", Role: "button", Name: "Continue"},
	{Ref: "e2", Role: "button", Name: "Cancel"},
	{Ref: "e3", Role: "link", Name: "Privacy policy"},
}

func mustParse(t *testing.T, intent string) Parsed {
	t.Helper()
	p, err := Parse(intent)
	if err != nil {
		t.Fatalf("Parse(%q): %v", intent, err)
	}
	return p
}

func mustExplain(t *testing.T, intent string, els []Element) Explanation {
	t.Helper()
	out, err := Explain(intent, els)
	if err != nil {
		t.Fatalf("Explain(%q): %v", intent, err)
	}
	return out
}

func TestParsing(t *testing.T) {
	p := mustParse(t, "fill the email box with jay@x.com")
	if p.Verb != "fill" || valueOr(p.Value) != "jay@x.com" || p.Target != "email" {
		t.Fatalf("fill-with: %+v value=%v", p, valueOr(p.Value))
	}
	p = mustParse(t, "type hello there into the search box")
	if p.Verb != "fill" || valueOr(p.Value) != "hello there" || p.Target != "search" {
		t.Fatalf("type-into: %+v value=%v", p, valueOr(p.Value))
	}
	p = mustParse(t, "click the Continue button")
	if p.Value != nil {
		t.Fatalf("no value expected, got %q", valueOr(p.Value))
	}
	p = mustParse(t, "click the second Continue")
	if p.Hint == nil || *p.Hint != (Hint{Word: "second", Index: 1}) || p.Target != "continue" {
		t.Fatalf("position: %+v hint=%+v", p, p.Hint)
	}
	p = mustParse(t, "click Continue but not Cancel")
	if len(p.Negatives) != 1 || p.Negatives[0] != "cancel" || p.Target != "continue" {
		t.Fatalf("negative: %+v", p)
	}
	if got := mustParse(t, "please can you now click Continue").Verb; got != "click" {
		t.Fatalf("politeness verb = %q", got)
	}
	if got := mustParse(t, "go to Settings").Verb; got != "click" {
		t.Fatalf("go-to verb = %q, want default click", got)
	}
	if _, err := Parse("   "); err == nil {
		t.Fatal("empty intent must raise")
	}
}

func TestScoring(t *testing.T) {
	t.Run("role for click prefers button over textbox", func(t *testing.T) {
		top := mustExplain(t, "click Continue", []Element{
			{Ref: "e1", Role: "textbox", Name: "Continue"},
			{Ref: "e2", Role: "button", Name: "Continue"},
		}).Top
		if top == nil || top.Ref != "e2" {
			t.Fatalf("top = %+v", top)
		}
	})
	t.Run("role for fill prefers textbox", func(t *testing.T) {
		top := mustExplain(t, "fill the Email box with x", []Element{
			{Ref: "e1", Role: "button", Name: "Email"},
			{Ref: "e2", Role: "textbox", Name: "Email"},
		}).Top
		if top == nil || top.Ref != "e2" || top.Role != "textbox" {
			t.Fatalf("top = %+v", top)
		}
	})
	t.Run("role for check prefers checkbox", func(t *testing.T) {
		top := mustExplain(t, "check the terms box", []Element{
			{Ref: "e1", Role: "button", Name: "terms"},
			{Ref: "e2", Role: "checkbox", Name: "terms"},
		}).Top
		if top == nil || top.Ref != "e2" {
			t.Fatalf("top = %+v", top)
		}
	})
	t.Run("typo still finds the element", func(t *testing.T) {
		out := mustExplain(t, "click Contineu", buttons)
		if !out.OK || out.Top == nil || out.Top.Ref != "e1" {
			t.Fatalf("got %+v", out)
		}
	})
	t.Run("exact name beats merely containing name", func(t *testing.T) {
		out := mustExplain(t, "click Save", []Element{
			{Ref: "e1", Role: "button", Name: "Save all changes"},
			{Ref: "e2", Role: "button", Name: "Save"},
		})
		if out.Top == nil || out.Top.Ref != "e2" {
			t.Fatalf("top = %+v", out.Top)
		}
		if !(out.Candidates[0].Score > out.Candidates[1].Score) {
			t.Fatalf("scores not ordered: %+v", out.Candidates)
		}
	})
	t.Run("second picks by list order", func(t *testing.T) {
		out := mustExplain(t, "click the second Continue", []Element{
			{Ref: "e1", Role: "button", Name: "Continue"},
			{Ref: "e2", Role: "button", Name: "Continue"},
			{Ref: "e3", Role: "button", Name: "Cancel"},
		})
		if !out.OK || out.Top.Ref != "e2" {
			t.Fatalf("got %+v top=%+v", out, out.Top)
		}
	})
	t.Run("last picks the final candidate", func(t *testing.T) {
		out := mustExplain(t, "click the last Continue", []Element{
			{Ref: "e1", Role: "button", Name: "Continue"},
			{Ref: "e2", Role: "button", Name: "Continue"},
			{Ref: "e3", Role: "button", Name: "Continue"},
		})
		if !out.OK || out.Top.Ref != "e3" {
			t.Fatalf("got %+v top=%+v", out, out.Top)
		}
	})
	t.Run("ambiguity is refused not guessed", func(t *testing.T) {
		out := mustExplain(t, "click the Continue button", []Element{
			{Ref: "e1", Role: "button", Name: "Continue"},
			{Ref: "e2", Role: "button", Name: "Continue"},
		})
		if out.OK || out.Reason != "ambiguous" || len(out.Candidates) != 2 {
			t.Fatalf("got ok=%v reason=%q candidates=%d", out.OK, out.Reason, len(out.Candidates))
		}
	})
	t.Run("negative hint pushes a name down", func(t *testing.T) {
		out := mustExplain(t, "click cancel but not the order", []Element{
			{Ref: "e1", Role: "button", Name: "Cancel order"},
			{Ref: "e2", Role: "button", Name: "Cancel"},
		})
		if out.Top == nil || out.Top.Ref != "e2" {
			t.Fatalf("top = %+v", out.Top)
		}
		var ruledOut *Candidate
		for i := range out.Candidates {
			if out.Candidates[i].Ref == "e1" {
				ruledOut = &out.Candidates[i]
			}
		}
		if ruledOut == nil {
			t.Fatal("e1 missing from candidates")
		}
		found := false
		for _, w := range ruledOut.Why {
			if strings.Contains(w, "ruled out") {
				found = true
			}
		}
		if !found {
			t.Fatalf("e1 why must say ruled out: %v", ruledOut.Why)
		}
	})
	t.Run("candidates are sorted descending", func(t *testing.T) {
		out := mustExplain(t, "click Continue", buttons)
		for i := 1; i < len(out.Candidates); i++ {
			if out.Candidates[i-1].Score < out.Candidates[i].Score {
				t.Fatalf("not descending: %+v", out.Candidates)
			}
		}
	})
	t.Run("no elements says so", func(t *testing.T) {
		out := mustExplain(t, "click Continue", nil)
		if out.OK || out.Reason != "no elements" {
			t.Fatalf("got %+v", out)
		}
	})
}

func TestLevenshtein(t *testing.T) {
	if got := Levenshtein("contimue", "continue"); got != 1 {
		t.Fatalf("one substitution: got %d", got)
	}
	if got := Levenshtein("contineu", "continue"); got != 2 {
		t.Fatalf("a transposition is two edits: got %d", got)
	}
	if got := Levenshtein("continue", "continue"); got != 0 {
		t.Fatalf("identical: got %d", got)
	}
	if got := Levenshtein("continue", "cancel"); got <= 3 {
		t.Fatalf("far words must exceed the cutoff: got %d", got)
	}
}

func TestSelectTargets(t *testing.T) {
	scores := VerbRoleScores()["select"]
	if !(scores["combobox"] > scores["option"]) || scores["option"] >= 0 {
		t.Fatalf("control must outscore its option: %v", scores)
	}
	out := mustExplain(t, "choose Gamma from the dropdown", []Element{
		{Ref: "e1", Role: "combobox", Name: "Gamma"},
		{Ref: "e2", Role: "option", Name: "Gamma"},
	})
	if !out.OK || out.Top.Ref != "e1" || out.Top.Role != "combobox" {
		t.Fatalf("got %+v top=%+v", out, out.Top)
	}
}

func TestDuplicates(t *testing.T) {
	out := mustExplain(t, "click the Editorial tab", []Element{
		{Ref: "e1", Role: "StaticText", Name: "Editorial"},
		{Ref: "e2", Role: "StaticText", Name: "Editorial"},
	})
	if !out.OK || out.Top.Ref != "e1" {
		t.Fatalf("same label twice collapses: %+v top=%+v", out, out.Top)
	}
	if len(out.Top.Alternates) != 1 || out.Top.Alternates[0] != "e2" {
		t.Fatalf("alternates = %v, want [e2]", out.Top.Alternates)
	}

	out = mustExplain(t, "click the Continue button", []Element{
		{Ref: "e1", Role: "button", Name: "Continue"},
		{Ref: "e2", Role: "button", Name: "Continue"},
	})
	if out.OK || out.Reason != "ambiguous" {
		t.Fatalf("same button twice still refuses: %+v", out)
	}

	out = mustExplain(t, "click Save", []Element{
		{Ref: "e1", Role: "button", Name: "Save"},
		{Ref: "e2", Role: "StaticText", Name: "Save"},
	})
	if !out.OK || out.Top.Role != "button" {
		t.Fatalf("button beside its label: %+v top=%+v", out, out.Top)
	}
	for _, alt := range out.Top.Alternates {
		if alt == "e2" {
			t.Fatalf("e2 must not be an alternate: %v", out.Top.Alternates)
		}
	}
}

func TestRoleWordWins(t *testing.T) {
	els := []Element{
		{Ref: "e1", Role: "tab", Name: "Likes"},
		{Ref: "e2", Role: "button", Name: "894 Likes. Like"},
		{Ref: "e3", Role: "button", Name: "337 Likes. Liked"},
	}
	out := mustExplain(t, "open the Likes tab", els)
	if !out.OK || out.Top.Ref != "e1" || out.Top.Role != "tab" {
		t.Fatalf("tab word picks the tab: %+v top=%+v", out, out.Top)
	}
	out = mustExplain(t, "click the Like button", []Element{
		{Ref: "e1", Role: "button", Name: "Like"},
		{Ref: "e2", Role: "tab", Name: "Like"},
	})
	if !out.OK || out.Top.Role != "button" {
		t.Fatalf("button word picks a button: %+v top=%+v", out, out.Top)
	}
	out = mustExplain(t, "open Likes", els)
	if out.OK {
		t.Fatalf("no role word must keep refusing: %+v", out)
	}
}

func TestGuard(t *testing.T) {
	refused := []string{
		"like the top post", "reply to this post",
		"send a message to Jay Patel - RQ", "dm me the link",
		"post this tweet", "follow Elon Musk", "bookmark this post",
		"retweet this", "share it with my followers", "delete this post",
		"open the post and like it", "message the author", "comment on this",
	}
	for _, intent := range refused {
		r := Guard(intent, GuardOptions{Action: "click"})
		if r.OK || r.Reason != "outward" || !r.Refused {
			t.Errorf("%q must be refused: %+v", intent, r)
		}
	}
	allowed := []string{
		"open my bookmarks", "show my saved posts", "open the bookmark menu",
		"read the top post", "scroll down", "click the Run button",
		"search for rust", "check the terms box",
		"fill the search box with cats", "count the posts", "read my messages",
	}
	for _, intent := range allowed {
		r := Guard(intent, GuardOptions{Action: "click"})
		if !r.OK {
			t.Errorf("%q must be allowed: %+v", intent, r)
		}
	}
	r := Guard("like the top post", GuardOptions{})
	if !strings.Contains(r.Message, "like") || !strings.Contains(r.Message, "Jay") {
		t.Fatalf("refusal must name what it would do: %q", r.Message)
	}
	for _, name := range []string{"Like", "Reply", "Send", "  lIkE ", "Like button", "Send message"} {
		if r := Guard("click it", GuardOptions{TargetName: name}); r.OK {
			t.Errorf("control named %q must be refused", name)
		}
	}
	for _, name := range []string{"Read more", "Likes", "Show more replies"} {
		if r := Guard("click it", GuardOptions{TargetName: name}); !r.OK {
			t.Errorf("control named %q must be allowed: %+v", name, r)
		}
	}
	r = Guard("send a message to Jay Patel - RQ",
		GuardOptions{AllowOutward: "Jay said yes 26 Nov 12:40"})
	if !r.OK || r.OutwardAllowed != "Jay said yes 26 Nov 12:40" {
		t.Fatalf("a reason lets it through and is recorded: %+v", r)
	}
	if r := Guard("like the top post", GuardOptions{AllowOutward: ""}); r.OK {
		t.Fatal("an empty reason is not a yes")
	}
	if r := Guard("like the top post", GuardOptions{AllowOutward: "   "}); r.OK {
		t.Fatal("a blank reason is not a yes")
	}
}

var errNoTab = errors.New("no tab attached")

func tempCache(t *testing.T) (*Cache, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "cache.json")
	return NewCache(path), path
}

func mustRemember(t *testing.T, c *Cache, site, intent, ref, role, name string) {
	t.Helper()
	if err := c.Remember(site, intent, ref, role, name); err != nil {
		t.Fatalf("Remember: %v", err)
	}
}

func TestCache(t *testing.T) {
	c, path := tempCache(t)
	mustRemember(t, c, "https://example.com/a", "click Continue", "e12", "button", "Continue")
	hit := c.Recall("https://example.com/a", "click Continue")
	if hit == nil || *hit != (CacheEntry{Site: "https://example.com/a", Intent: "click continue", Ref: "e12", Role: "button", Name: "Continue"}) {
		t.Fatalf("round trip: %+v", hit)
	}
	if SiteKey("https://Example.com/path/?q=1#frag") != "https://example.com/path" ||
		SiteKey("https://example.com/path/") != "https://example.com/path" {
		t.Fatalf("site keys: %q %q", SiteKey("https://Example.com/path/?q=1#frag"), SiteKey("https://example.com/path/"))
	}
	mustRemember(t, c, "https://Example.com/path/?q=1#frag", "click  Continue ", "e12", "button", "Continue")
	if c.Recall("https://example.com/path", "click continue") == nil {
		t.Fatal("normalised recall must hit")
	}
	if c.Recall("https://other.test/a", "click Continue") != nil {
		t.Fatal("a different site must miss")
	}

	c2, path2 := tempCache(t)
	mustRemember(t, c2, "https://example.com/a", "click Continue", "e12", "button", "Continue")
	mustRemember(t, c2, "https://example.com/a", "click Continue", "e99", "button", "Continue")
	if hit := c2.Recall("https://example.com/a", "click Continue"); hit == nil || hit.Ref != "e99" {
		t.Fatalf("newest wins: %+v", hit)
	}
	data, err := os.ReadFile(path2)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(data), `"ref":`); n != 1 {
		t.Fatalf("same key must keep one entry on disk, found %d refs in %s", n, data)
	}

	c3, path3 := tempCache(t)
	for i := 0; i < 520; i++ {
		mustRemember(t, c3, "https://example.com/a",
			"click thing "+itoa(i), "e"+itoa(i), "button", "thing")
	}
	if c3.Len() != 500 {
		t.Fatalf("capped at 500: %d", c3.Len())
	}
	if c3.Recall("https://example.com/a", "click thing 0") != nil {
		t.Fatal("oldest must be evicted")
	}
	if c3.Recall("https://example.com/a", "click thing 519") == nil {
		t.Fatal("newest must survive")
	}
	raw, err := os.ReadFile(path3)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"intent": "click thing 519"`) {
		t.Fatal("newest intent must be last on disk")
	}
	entries, _ := filepath.Glob(filepath.Join(filepath.Dir(path3), "*.tmp-*"))
	if len(entries) != 0 {
		t.Fatalf("atomic write leaves no tmp file: %v", entries)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("cache file exists: %v", err)
	}
}

func itoa(i int) string { return strconv.Itoa(i) }

func mustResolve(t *testing.T, intent string, els []Element, site string, opts ResolveOptions) Resolution {
	t.Helper()
	out, err := Resolve(intent, els, site, opts)
	if err != nil {
		t.Fatalf("Resolve(%q): %v", intent, err)
	}
	return out
}

func TestLadder(t *testing.T) {
	ambiguous := []Element{buttons[0], buttons[1], buttons[0]}

	c, _ := tempCache(t)
	mustRemember(t, c, "https://example.com/a", "click Continue", "e1", "button", "Continue")
	out := mustResolve(t, "click Continue", buttons, "https://example.com/a", ResolveOptions{Cache: c})
	if !out.OK || out.Via != "cache" || out.Ref != "e1" {
		t.Fatalf("cache hit answers first: %+v", out)
	}

	c2, _ := tempCache(t)
	mustRemember(t, c2, "https://example.com/a", "click Continue", "e99", "button", "Continue")
	out = mustResolve(t, "click Continue", buttons, "https://example.com/a", ResolveOptions{Cache: c2})
	if out.Via != "match" {
		t.Fatalf("stale cached ref falls through: %+v", out)
	}

	c3, _ := tempCache(t)
	out = mustResolve(t, "click Continue", buttons, "https://example.com/a", ResolveOptions{Cache: c3})
	if !out.OK || out.Via != "match" || out.Ref != "e1" {
		t.Fatalf("scorer answers without a model: %+v", out)
	}

	calls := 0
	counting := func(intent string, candidates []Candidate) *ModelAnswer {
		calls++
		return &ModelAnswer{Ref: "e3"}
	}
	out = mustResolve(t, "click Continue", buttons, "https://example.com/a",
		ResolveOptions{Cache: c3, Model: counting})
	if out.Via != "match" || calls != 0 {
		t.Fatalf("model must not run when scoring succeeds: %+v calls=%d", out, calls)
	}

	modelCalls := 0
	model := func(intent string, candidates []Candidate) *ModelAnswer {
		modelCalls++
		return &ModelAnswer{Ref: "e2", Role: "button", Name: "Cancel"}
	}
	out = mustResolve(t, "click Continue", ambiguous, "https://example.com/a",
		ResolveOptions{Cache: c3, Model: model})
	if modelCalls != 1 || !out.OK || out.Via != "model" || out.Ref != "e2" {
		t.Fatalf("model runs only on scorer failure: %+v calls=%d", out, modelCalls)
	}

	// Python also accepts a bare string ref; the Go ModelAnswer is that form.
	strModel := func(intent string, candidates []Candidate) *ModelAnswer {
		return &ModelAnswer{Ref: "e99"}
	}
	out = mustResolve(t, "do the ambiguous thing", ambiguous, "https://example.com/a",
		ResolveOptions{Cache: c3, Model: strModel})
	if out.Via != "model" || out.Ref != "e99" {
		t.Fatalf("bare ref answer: %+v", out)
	}

	out = mustResolve(t, "do the ambiguous thing", ambiguous, "https://example.com/a",
		ResolveOptions{Cache: c3})
	if out.OK || out.Via != "none" || out.Reason != "ambiguous" || len(out.Candidates) == 0 {
		t.Fatalf("rung none: %+v", out)
	}

	panics := func(intent string, candidates []Candidate) *ModelAnswer {
		panic("upstream 500")
	}
	out = mustResolve(t, "do the ambiguous thing", ambiguous, "https://example.com/a",
		ResolveOptions{Cache: c3, Model: panics})
	if out.OK || out.Via != "none" {
		t.Fatalf("a panicking model falls to rung none: %+v", out)
	}
}

func TestModelClient(t *testing.T) {
	t.Setenv("PLAINENGLISH_BASE_URL", "")
	t.Setenv("PLAINENGLISH_API_KEY", "sk-secret-value")
	t.Setenv("PLAINENGLISH_MODEL", "")
	if _, err := NewModelClient("", "", "", 0); err == nil {
		t.Fatal("unconfigured client must error")
	} else {
		msg := err.Error()
		if !strings.Contains(msg, "no model configured") ||
			!strings.Contains(msg, "PLAINENGLISH_BASE_URL") {
			t.Fatalf("error must name what is missing: %q", msg)
		}
		if strings.Contains(msg, "sk-secret-value") {
			t.Fatalf("error must never carry the key: %q", msg)
		}
	}
	client, err := NewModelClient("https://llm.test/v1", "sk-secret-value", "m1", 0)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(client.String(), "sk-secret-value") ||
		!strings.Contains(client.String(), "***") {
		t.Fatalf("repr must hide the key: %s", client.String())
	}
	cands := []Candidate{
		{Ref: buttons[0].Ref, Role: buttons[0].Role, Name: buttons[0].Name},
		{Ref: buttons[1].Ref, Role: buttons[1].Role, Name: buttons[1].Name},
	}
	prompt := client.Prompt("click Continue", cands)
	if !strings.Contains(prompt, "1. role=button name=Continue") ||
		!strings.Contains(prompt, "2. role=button name=Cancel") {
		t.Fatalf("prompt lists candidates:\n%s", prompt)
	}
	if ans := fromText("2", cands); ans == nil || ans.Ref != "e2" {
		t.Fatalf("number from text: %+v", ans)
	}
	if ans := fromText("none", cands); ans != nil {
		t.Fatalf("none answer: %+v", ans)
	}
	if ans := fromText("9", cands); ans != nil {
		t.Fatalf("out of range answer: %+v", ans)
	}
}

type fakeBridge struct {
	small []Element
	big   []Element
	actOK bool
	cmds  []map[string]any
}

func elementsAny(els []Element) []any {
	out := make([]any, len(els))
	for i, e := range els {
		out[i] = map[string]any{"ref": e.Ref, "role": e.Role, "name": e.Name}
	}
	return out
}

func cmdMax(cmd map[string]any) int {
	switch n := cmd["max"].(type) {
	case int:
		return n
	case float64:
		return int(n)
	}
	return 0
}

func (f *fakeBridge) call(cmd map[string]any) map[string]any {
	f.cmds = append(f.cmds, cmd)
	switch cmd["type"] {
	case "snapshot":
		els := f.small
		if cmdMax(cmd) == 1500 {
			if f.big != nil {
				els = f.big
			} else {
				els = f.small
			}
		}
		return map[string]any{"ok": true, "result": map[string]any{"elements": elementsAny(els)}}
	case "act", "fill", "type":
		if !f.actOK {
			return map[string]any{"ok": false, "error": "no such node"}
		}
		return map[string]any{"ok": true, "result": map[string]any{"done": true}}
	case "eval":
		return map[string]any{"ok": true, "result": map[string]any{"value": "https://example.com/a"}}
	}
	return map[string]any{"ok": false, "error": "unexpected"}
}

func (f *fakeBridge) hasCmd(want map[string]any) bool {
	for _, cmd := range f.cmds {
		if reflect.DeepEqual(cmd, want) {
			return true
		}
	}
	return false
}

func mustRun(t *testing.T, intent, action string, value *string, opts RunOptions) RunResult {
	t.Helper()
	out, err := Run(intent, action, value, opts)
	if err != nil {
		t.Fatalf("Run(%q): %v", intent, err)
	}
	return out
}

func TestRun(t *testing.T) {
	c, _ := tempCache(t)
	bridge := &fakeBridge{small: buttons, actOK: true}
	out := mustRun(t, "click the Continue button", "click", nil,
		RunOptions{Site: "https://example.com/a", Bridge: bridge.call, Cache: c})
	if !out.OK || out.Via != "match" || out.Ref != "e1" || !out.Acted {
		t.Fatalf("clicks: %+v", out)
	}
	if !bridge.hasCmd(map[string]any{"type": "act", "how": "click", "ref": "e1"}) {
		t.Fatalf("act command missing: %v", bridge.cmds)
	}
	if c.Recall("https://example.com/a", "click the Continue button") == nil {
		t.Fatal("run must remember")
	}

	second := mustRun(t, "click the Continue button", "click", nil,
		RunOptions{Site: "https://example.com/a", Bridge: (&fakeBridge{small: buttons, actOK: true}).call, Cache: c})
	if second.Via != "cache" || !second.Acted {
		t.Fatalf("second run uses the cache: %+v", second)
	}

	c2, _ := tempCache(t)
	fillBridge := &fakeBridge{small: []Element{{Ref: "e7", Role: "textbox", Name: "Email"}}, actOK: true}
	out = mustRun(t, "fill the email box with jay@x.com", "fill", nil,
		RunOptions{Site: "https://example.com/a", Bridge: fillBridge.call, Cache: c2})
	if !out.OK {
		t.Fatalf("fill: %+v", out)
	}
	if !fillBridge.hasCmd(map[string]any{"type": "fill", "ref": "e7", "value": "jay@x.com"}) {
		t.Fatalf("fill command missing: %v", fillBridge.cmds)
	}

	c3, _ := tempCache(t)
	retryBridge := &fakeBridge{
		small: []Element{{Ref: "e1", Role: "button", Name: "Zzzz"}},
		big:   buttons, actOK: true,
	}
	out = mustRun(t, "click the Continue button", "click", nil,
		RunOptions{Site: "https://example.com/a", Bridge: retryBridge.call, Cache: c3})
	if !out.OK || out.Ref != "e1" {
		t.Fatalf("retry with bigger snapshot: %+v", out)
	}
	var maxes []int
	for _, cmd := range retryBridge.cmds {
		if cmd["type"] == "snapshot" {
			maxes = append(maxes, cmdMax(cmd))
		}
	}
	if !reflect.DeepEqual(maxes, []int{400, 1500}) {
		t.Fatalf("snapshot maxes = %v", maxes)
	}

	c4, _ := tempCache(t)
	out = mustRun(t, "click the Continue button", "click", nil,
		RunOptions{Site: "https://example.com/a",
			Bridge: (&fakeBridge{small: []Element{
				{Ref: "e1", Role: "button", Name: "Continue"},
				{Ref: "e2", Role: "button", Name: "Continue"},
			}, actOK: true}).call,
			Cache: c4})
	if out.OK || out.Acted || out.Reason != "ambiguous" || len(out.Candidates) != 2 {
		t.Fatalf("failure returns candidates: %+v", out)
	}

	c5, _ := tempCache(t)
	out = mustRun(t, "click the Continue button", "click", nil,
		RunOptions{Site: "https://example.com/a",
			Bridge: (&fakeBridge{small: buttons, actOK: false}).call, Cache: c5})
	if out.OK || out.Error != "no such node" {
		t.Fatalf("bridge rejection reported: %+v", out)
	}
	if c5.Recall("https://example.com/a", "click the Continue button") != nil {
		t.Fatal("a rejected action must not be remembered")
	}

	if _, err := Run("click Continue", "teleport", nil,
		RunOptions{Site: "https://example.com/a",
			Bridge: (&fakeBridge{small: buttons, actOK: true}).call, Cache: c5}); err == nil {
		t.Fatal("unknown action must raise")
	}
}

func TestRunGuardNeverTouchesPage(t *testing.T) {
	calls := 0
	bridge := func(cmd map[string]any) map[string]any {
		calls++
		return map[string]any{"ok": true, "result": map[string]any{"elements": []any{}}}
	}
	out := mustRun(t, "like the top post", "click", nil, RunOptions{Bridge: bridge, NoCache: true})
	if out.OK || out.Reason != "outward" || out.Via != "guard" || out.Acted {
		t.Fatalf("refused: %+v", out)
	}
	if calls != 0 {
		t.Fatalf("a refused instruction must cost zero page work, saw %d calls", calls)
	}
}

func TestRunSecondGateBlocksNamedLikeButton(t *testing.T) {
	c, _ := tempCache(t)
	bridge := &fakeBridge{small: []Element{
		{Ref: "e1", Role: "button", Name: "Like button"},
		{Ref: "e2", Role: "button", Name: "Continue"},
	}, actOK: true}
	out := mustRun(t, "click Lik button", "click", nil,
		RunOptions{Site: "https://example.com/a", Bridge: bridge.call, Cache: c})
	if out.OK || out.Reason != "outward" || out.Name != "Like button" || out.Acted {
		t.Fatalf("second gate: %+v", out)
	}
	for _, cmd := range bridge.cmds {
		if cmd["type"] == "act" {
			t.Fatalf("an outward control was acted on: %v", cmd)
		}
	}
}

func TestGuardDestructiveAndFinancialTerms(t *testing.T) {
	// Financial and destructive verbs must be refused anywhere in intent, not only as leading verb.
	refusedIntents := []string{
		"click the delete button",
		"click remove account",
		"click destroy cluster",
		"click purchase now",
		"click the buy button",
		"click pay now",
		"go to checkout",
		"confirm order",
	}
	for _, intent := range refusedIntents {
		r := Guard(intent, GuardOptions{Action: "click"})
		if r.OK || r.Reason != "outward" || !r.Refused {
			t.Errorf("intent %q must be refused: %+v", intent, r)
		}
	}

	// Destructive and financial control names must be refused via TargetName even when intent is generic.
	refusedTargets := []string{
		"Delete", "Delete item", "Remove", "Destroy",
		"Purchase", "Buy now", "Pay $49", "Checkout", "Order now",
	}
	for _, name := range refusedTargets {
		r := Guard("click it", GuardOptions{TargetName: name})
		if r.OK || r.Reason != "outward" || !r.Refused {
			t.Errorf("target %q must be refused: %+v", name, r)
		}
	}
}

func TestResolveInvalidatesStaleCacheAndProtectsGuard(t *testing.T) {
	t.Run("empty elements invalidates cache hit", func(t *testing.T) {
		c, _ := tempCache(t)
		mustRemember(t, c, "https://example.com/a", "click Continue", "e1", "button", "Continue")
		out := mustResolve(t, "click Continue", nil, "https://example.com/a", ResolveOptions{Cache: c})
		if out.OK || out.Via != "none" {
			t.Fatalf("empty snapshot must not return cached ref: %+v", out)
		}
	})

	t.Run("mutated live name invalidates cache hit", func(t *testing.T) {
		c, _ := tempCache(t)
		mustRemember(t, c, "https://example.com/a", "click Continue", "e1", "button", "Continue")
		mutated := []Element{
			{Ref: "e1", Role: "button", Name: "Delete account"},
			{Ref: "e2", Role: "button", Name: "Continue"},
		}
		out := mustResolve(t, "click Continue", mutated, "https://example.com/a", ResolveOptions{Cache: c})
		if !out.OK || out.Via != "match" || out.Ref != "e2" || out.Name != "Continue" {
			t.Fatalf("mutated ref must fall through to live match: %+v", out)
		}
	})

	t.Run("mutated live role invalidates cache hit", func(t *testing.T) {
		c, _ := tempCache(t)
		mustRemember(t, c, "https://example.com/a", "click Continue", "e1", "button", "Continue")
		mutated := []Element{
			{Ref: "e1", Role: "textbox", Name: "Continue"},
			{Ref: "e2", Role: "button", Name: "Continue"},
		}
		out := mustResolve(t, "click Continue", mutated, "https://example.com/a", ResolveOptions{Cache: c})
		if !out.OK || out.Via != "match" || out.Ref != "e2" {
			t.Fatalf("mutated role must fall through to live match: %+v", out)
		}
	})

	t.Run("stale cache cannot bypass Guard in Run when ref mutates to Delete or Buy", func(t *testing.T) {
		c, _ := tempCache(t)
		mustRemember(t, c, "https://example.com/a", "click Confirm", "e1", "button", "Confirm")
		bridge := &fakeBridge{
			small: []Element{
				{Ref: "e1", Role: "button", Name: "Delete Confirm"},
				{Ref: "e2", Role: "button", Name: "Cancel"},
			},
			actOK: true,
		}
		out := mustRun(t, "click Confirm", "click", nil,
			RunOptions{Site: "https://example.com/a", Bridge: bridge.call, Cache: c})
		if out.OK || out.Reason != "outward" || !out.Refused || out.Acted {
			t.Fatalf("stale cache bypassed Guard: %+v", out)
		}
		if out.Name != "Delete Confirm" {
			t.Fatalf("Guard must see live name, got %q", out.Name)
		}
		for _, cmd := range bridge.cmds {
			if cmd["type"] == "act" {
				t.Fatalf("destructive control was acted on: %v", cmd)
			}
		}
	})
}

func lostReplyBridge(before, after string, actOK bool) BridgeFunc {
	evals := 0
	return func(cmd map[string]any) map[string]any {
		switch cmd["type"] {
		case "eval":
			evals++
			value := after
			if evals == 1 {
				value = before
			}
			return map[string]any{"ok": true, "result": map[string]any{"value": value}}
		case "snapshot":
			return map[string]any{"ok": true, "result": map[string]any{
				"elements": elementsAny([]Element{{Ref: "e1", Role: "tab", Name: "Likes"}}),
			}}
		case "act":
			if actOK {
				return map[string]any{"ok": true, "result": map[string]any{}}
			}
			return map[string]any{"ok": false, "error": "timeout waiting for extension"}
		}
		return map[string]any{"ok": false, "error": "unexpected"}
	}
}

func TestLostReplyOnNavigation(t *testing.T) {
	out := mustRun(t, "open the Likes tab", "click", nil, RunOptions{
		Site: "x.com", NoCache: true,
		Bridge: lostReplyBridge("https://x.com/i/history", "https://x.com/i/history/likes", false),
	})
	if !out.Acted || out.Error != "" || out.Verified != "url changed" {
		t.Fatalf("lost reply with a moved page counts as acted: %+v", out)
	}

	out = mustRun(t, "open the Likes tab", "click", nil, RunOptions{
		Site: "x.com", NoCache: true,
		Bridge: lostReplyBridge("https://x.com/i/history", "https://x.com/i/history", false),
	})
	if out.Acted || out.OK || out.Error != "timeout waiting for extension" {
		t.Fatalf("lost reply without a moved page still fails: %+v", out)
	}

	out = mustRun(t, "open the Likes tab", "click", nil, RunOptions{
		Site: "x.com", NoCache: true,
		Bridge: lostReplyBridge("https://x.com/i/history", "https://x.com/i/history", true),
	})
	if !out.Acted || out.Verified != "" {
		t.Fatalf("a successful act is not marked verified: %+v", out)
	}
}

func TestObserve(t *testing.T) {
	attr := "data-price"
	var captured string
	evaluate := func(expression string) (any, error) {
		captured = expression
		return `{"title": "Widget", "price": "9.99"}`, nil
	}
	out, err := Observe("https://shop.test/item/1", []Field{
		{Name: "title", Selector: "h1"},
		{Name: "price", Selector: "[data-price]", Attr: &attr},
	}, evaluate)
	if err != nil {
		t.Fatal(err)
	}
	if !out.OK || out.Data["title"] != "Widget" || out.Data["price"] != "9.99" {
		t.Fatalf("reads fields: %+v", out)
	}
	if !reflect.DeepEqual(out.Fields, []string{"title", "price"}) {
		t.Fatalf("fields order: %v", out.Fields)
	}
	if !strings.Contains(captured, "[data-price]") {
		t.Fatalf("expression must carry the selector: %s", captured)
	}

	failing := func(expression string) (any, error) { return nil, errNoTab }
	out, err = Observe("https://shop.test/item/1", []Field{{Name: "title", Selector: "h1"}}, failing)
	if err != nil {
		t.Fatal(err)
	}
	if out.OK || !strings.Contains(out.Error, "eval failed") {
		t.Fatalf("evaluator failure is reported: %+v", out)
	}

	if _, err := Observe("https://shop.test/x", []Field{{Name: "title"}}, evaluate); err == nil {
		t.Fatal("a bad field spec must raise (empty selector)")
	}
	if _, err := Observe("https://shop.test/x", nil, evaluate); err == nil {
		t.Fatal("empty fields must raise")
	}
}

func TestBridgeCallMissingToken(t *testing.T) {
	oldPath, oldBridge := TokenPath, BRIDGE
	defer func() { TokenPath, BRIDGE = oldPath, oldBridge }()
	TokenPath = filepath.Join(t.TempDir(), "nope", ".bridge-token")

	reply := BridgeCall(map[string]any{"type": "status"}, 2)
	want := "bridge token file missing: " + TokenPath
	if reply["ok"] != false || reply["error"] != want {
		t.Fatalf("got %v, want error %q", reply, want)
	}
}

func TestBridgeCallCarriesToken(t *testing.T) {
	var seenToken string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenToken = r.Header.Get("x-bridge-token")
		body, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(body), `"type":"status"`) &&
			!strings.Contains(string(body), `"type": "status"`) {
			t.Errorf("command missing from body: %s", body)
		}
		_, _ = io.WriteString(w, `{"ok":true,"result":{"text":"fine"}}`)
	}))
	defer srv.Close()

	tokenFile := filepath.Join(t.TempDir(), ".bridge-token")
	if err := os.WriteFile(tokenFile, []byte("test-token\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	oldPath, oldBridge := TokenPath, BRIDGE
	defer func() { TokenPath, BRIDGE = oldPath, oldBridge }()
	TokenPath, BRIDGE = tokenFile, srv.URL

	reply := BridgeCall(map[string]any{"type": "status"}, 2)
	if reply["ok"] != true {
		t.Fatalf("reply: %v", reply)
	}
	if seenToken != "test-token" {
		t.Fatalf("token header = %q", seenToken)
	}
}
