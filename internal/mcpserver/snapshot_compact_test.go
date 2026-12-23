package mcpserver

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func compactEl(ref int, role, name string) map[string]any {
	return map[string]any{"ref": fmt.Sprintf("e%d", ref), "role": role, "name": name}
}

func compactSnapshot(t *testing.T, elements []map[string]any, args map[string]any) string {
	t.Helper()
	mb := newMockBridge(t)
	mb.setElements(elements...)
	s := newTestServer(t, mb)
	cs := newTestMCPClient(t, s)
	if args == nil {
		args = map[string]any{}
	}
	callArgs := map[string]any{"pageId": 1}
	for k, v := range args {
		callArgs[k] = v
	}
	return callToolText(t, cs, "take_snapshot", callArgs)
}

var compactUIDLine = regexp.MustCompile(`^(\d+_\d+) (\S+) "`)

func TestSnapshotCompactRules(t *testing.T) {
	t.Run("text after link is dropped but verbose keeps both", func(t *testing.T) {
		els := []map[string]any{
			compactEl(1, "RootWebArea", "Example"),
			compactEl(2, "link", "Jump to content"),
			compactEl(3, "StaticText", "Jump to content"),
			compactEl(4, "button", "Go"),
			compactEl(5, "StaticText", "  Go  "),
		}
		compact := compactSnapshot(t, els, nil)
		if got := strings.Count(compact, "Jump to content"); got != 1 {
			t.Fatalf("compact has %d copies of Jump to content, want 1:\n%s", got, compact)
		}
		if got := strings.Count(compact, `button "Go"`); got != 1 {
			t.Fatalf("compact button Go count = %d, want 1:\n%s", got, compact)
		}
		if strings.Contains(compact, `text "Jump to content"`) || strings.Contains(compact, `text "  Go  "`) {
			t.Fatalf("compact kept duplicate text rows:\n%s", compact)
		}

		verbose := compactSnapshot(t, els, map[string]any{"verbose": true})
		if strings.Count(verbose, `StaticText "Jump to content"`) != 1 ||
			strings.Count(verbose, `StaticText "  Go  "`) != 1 {
			t.Fatalf("verbose lost old rows:\n%s", verbose)
		}
		if !strings.Contains(verbose, `uid=1_1 RootWebArea "Example"`) {
			t.Fatalf("verbose is not the old format:\n%s", verbose)
		}
	})

	t.Run("text after heading is dropped", func(t *testing.T) {
		els := []map[string]any{
			compactEl(1, "heading", "Overview"),
			compactEl(2, "StaticText", "Overview"),
			compactEl(3, "StaticText", "Body copy"),
		}
		out := compactSnapshot(t, els, nil)
		if strings.Count(out, "Overview") != 1 {
			t.Fatalf("heading duplicate kept:\n%s", out)
		}
		if !strings.Contains(out, `Body copy`) {
			t.Fatalf("body text lost:\n%s", out)
		}
	})

	t.Run("two different links with the same name both stay", func(t *testing.T) {
		mb := newMockBridge(t)
		mb.setElements(
			compactEl(11, "link", "Star"),
			compactEl(12, "link", "Star"),
		)
		s := newTestServer(t, mb)
		cs := newTestMCPClient(t, s)
		out := callToolText(t, cs, "take_snapshot", map[string]any{"pageId": 1})
		if got := strings.Count(out, ` link "Star"`); got != 2 {
			t.Fatalf("same-name link count = %d, want 2:\n%s", got, out)
		}
		uids := []string{}
		for uid, backend := range s.uids {
			if backend == 11 || backend == 12 {
				uids = append(uids, uid)
			}
		}
		if len(uids) != 2 || len(s.uids) != 2 {
			t.Fatalf("uids = %v, want two distinct uids for backends 11 and 12", s.uids)
		}
		if s.uids["1_1"] != 11 || s.uids["1_2"] != 12 {
			t.Fatalf("uids = %v, want 1_1->11 and 1_2->12", s.uids)
		}
	})

	t.Run("layout cell repeated by child is dropped and a table price stays", func(t *testing.T) {
		els := []map[string]any{
			compactEl(1, "heading", "Pricing"),
			compactEl(2, "LayoutTable", "Plan $19.99"),
			compactEl(3, "LayoutTableRow", "Plan $19.99"),
			compactEl(4, "LayoutTableCell", "Plan"),
			compactEl(5, "StaticText", "Plan"),
			compactEl(6, "LayoutTableCell", "$19.99"),
			compactEl(7, "StaticText", "$19.99"),
			compactEl(8, "LayoutTableCell", "$29.99"),
		}
		out := compactSnapshot(t, els, nil)
		if strings.Count(out, "$19.99") != 1 {
			t.Fatalf("price $19.99 count = %d, want 1:\n%s", strings.Count(out, "$19.99"), out)
		}
		if !strings.Contains(out, `text "Plan $19.99"`) {
			t.Fatalf("price in table cell text was lost:\n%s", out)
		}
		if !strings.Contains(out, `cell "$29.99"`) {
			t.Fatalf("unique price in a cell with no child was lost:\n%s", out)
		}
		for _, line := range strings.Split(out, "\n") {
			if strings.HasPrefix(line, "table ") || strings.HasPrefix(line, "row ") ||
				line == `cell "Plan"` || line == `cell "$19.99"` {
				t.Fatalf("repeated layout row kept: %q\n%s", line, out)
			}
		}
	})

	t.Run("blank names are dropped but unique layout text is kept", func(t *testing.T) {
		els := []map[string]any{
			compactEl(1, "LayoutTableRow", "   "),
			compactEl(2, "LayoutTableCell", ""),
			compactEl(3, "StaticText", "Only appears here"),
			compactEl(4, "LayoutTableCell", "Unique cell"),
		}
		out := compactSnapshot(t, els, nil)
		if strings.Contains(out, `""`) || strings.Contains(out, `"   "`) {
			t.Fatalf("blank row kept:\n%s", out)
		}
		if !strings.Contains(out, "Only appears here") || !strings.Contains(out, "Unique cell") {
			t.Fatalf("unique text dropped:\n%s", out)
		}
	})

	t.Run("neighbouring plain text rows are joined", func(t *testing.T) {
		els := []map[string]any{
			compactEl(1, "StaticText", "Hello"),
			compactEl(2, "StaticText", "world"),
			compactEl(3, "StaticText", "again"),
		}
		out := compactSnapshot(t, els, nil)
		if !strings.Contains(out, `text "Hello world again"`) {
			t.Fatalf("text rows not joined:\n%s", out)
		}
		if strings.Count(out, "Hello") != 1 || strings.Count(out, "again") != 1 {
			t.Fatalf("joined text lost words:\n%s", out)
		}
	})

	t.Run("uids only on actionable rows and short role names", func(t *testing.T) {
		els := []map[string]any{
			compactEl(1, "RootWebArea", "Example"),
			compactEl(2, "heading", "Title"),
			compactEl(3, "link", "Docs"),
			compactEl(4, "StaticText", "Body text"),
			compactEl(5, "LayoutTableCell", "Cell text"),
			compactEl(6, "button", "Save"),
			compactEl(7, "textbox", "Name"),
		}
		out := compactSnapshot(t, els, nil)
		for _, long := range []string{"RootWebArea", "StaticText", "LayoutTableCell", "uid="} {
			if strings.Contains(out, long) {
				t.Fatalf("compact output still contains %q:\n%s", long, out)
			}
		}
		if !strings.Contains(out, `root "Example"`) || !strings.Contains(out, `heading "Title"`) ||
			!strings.Contains(out, `text "Body text"`) || !strings.Contains(out, `cell "Cell text"`) {
			t.Fatalf("short role names missing:\n%s", out)
		}
		uidRows := 0
		for _, line := range strings.Split(out, "\n") {
			if m := compactUIDLine.FindStringSubmatch(line); m != nil {
				uidRows++
				switch m[2] {
				case "link", "button", "textbox":
				default:
					t.Fatalf("non-actionable row has uid: %q", line)
				}
			}
		}
		if uidRows != 3 {
			t.Fatalf("uid rows = %d, want 3 (link/button/textbox):\n%s", uidRows, out)
		}
	})

	t.Run("blank actionable element is never hidden", func(t *testing.T) {
		els := []map[string]any{
			compactEl(1, "button", ""),
		}
		out := compactSnapshot(t, els, nil)
		if !strings.Contains(out, `button ""`) {
			t.Fatalf("blank actionable button was hidden:\n%s", out)
		}
		if m := compactUIDLine.FindStringSubmatch(strings.Split(out, "\n")[1]); m == nil {
			t.Fatalf("blank actionable button has no uid:\n%s", out)
		}
	})

	t.Run("sensitive redaction is unchanged", func(t *testing.T) {
		name := `Password (redacted, 8 chars)`
		els := []map[string]any{
			compactEl(1, "textbox", name),
		}
		compact := compactSnapshot(t, els, nil)
		verbose := compactSnapshot(t, els, map[string]any{"verbose": true})
		if !strings.Contains(compact, `textbox "Password (redacted, 8 chars)"`) {
			t.Fatalf("compact changed redacted name:\n%s", compact)
		}
		if !strings.Contains(verbose, `uid=1_1 textbox "Password (redacted, 8 chars)"`) {
			t.Fatalf("verbose changed redacted name:\n%s", verbose)
		}
	})

	t.Run("compact uid still works with click", func(t *testing.T) {
		mb := newMockBridge(t)
		mb.setElements(compactEl(22, "link", "Learn more"))
		mb.onCmd("uid_click", func(cmd map[string]any) map[string]any {
			if intVal(cmd["backendNodeId"]) != 22 {
				t.Errorf("click backend = %v, want 22", cmd["backendNodeId"])
			}
			return map[string]any{"ok": true, "result": map[string]any{"clicked": true, "clicks": 1}}
		})
		s := newTestServer(t, mb)
		cs := newTestMCPClient(t, s)
		out := callToolText(t, cs, "take_snapshot", map[string]any{"pageId": 1})
		if strings.Contains(out, "uid=") {
			t.Fatalf("compact output kept uid= prefix:\n%s", out)
		}
		clickOut := callToolText(t, cs, "click", map[string]any{"pageId": 1, "uid": "1_1"})
		if !strings.Contains(clickOut, "clicked uid=1_1") {
			t.Fatalf("click with compact uid = %q", clickOut)
		}
	})
}

func TestSnapshotSafetyTable(t *testing.T) {
	cases := []struct {
		name   string
		els    []map[string]any
		wants  []string
		drops  []string
		counts map[string]int
	}{
		{
			name: "two different links with the same name both stay",
			els: []map[string]any{
				compactEl(1, "link", "Star"),
				compactEl(2, "link", "Star"),
			},
			wants:  []string{` link "Star"`},
			counts: map[string]int{` link "Star"`: 2},
		},
		{
			name: "price in a table cell stays",
			els: []map[string]any{
				compactEl(1, "heading", "Pricing"),
				compactEl(2, "LayoutTable", "Plan $19.99"),
				compactEl(3, "LayoutTableRow", "Plan $19.99"),
				compactEl(4, "LayoutTableCell", "Plan"),
				compactEl(5, "StaticText", "Plan"),
				compactEl(6, "LayoutTableCell", "$19.99"),
				compactEl(7, "StaticText", "$19.99"),
			},
			wants:  []string{`text "Plan $19.99"`},
			drops:  []string{`table "Plan $19.99"`, `row "Plan $19.99"`, `cell "Plan"`, `cell "$19.99"`},
			counts: map[string]int{"$19.99": 1},
		},
		{
			name: "duplicate text after link drops only the text",
			els: []map[string]any{
				compactEl(1, "link", "Jump to content"),
				compactEl(2, "StaticText", "Jump to content"),
			},
			wants:  []string{`link "Jump to content"`},
			drops:  []string{`text "Jump to content"`},
			counts: map[string]int{"Jump to content": 1},
		},
		{
			name: "layout-only row repeated by children drops; unique text stays",
			els: []map[string]any{
				compactEl(1, "LayoutTableRow", "Alpha Beta"),
				compactEl(2, "LayoutTableCell", "Alpha"),
				compactEl(3, "StaticText", "Alpha"),
				compactEl(4, "LayoutTableCell", "Beta"),
				compactEl(5, "StaticText", "Beta"),
				compactEl(6, "LayoutTableCell", "Gamma only here"),
			},
			wants: []string{"Alpha", "Beta", `cell "Gamma only here"`},
			drops: []string{`row "Alpha Beta"`},
		},
		{
			name: "blank rows drop and redacted names are unchanged",
			els: []map[string]any{
				compactEl(1, "LayoutTableCell", "   "),
				compactEl(2, "textbox", `Password (redacted, 8 chars)`),
			},
			wants: []string{`textbox "Password (redacted, 8 chars)"`},
			drops: []string{`""`, `"   "`},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out := compactSnapshot(t, tc.els, nil)
			for _, want := range tc.wants {
				if !strings.Contains(out, want) {
					t.Fatalf("missing %q:\n%s", want, out)
				}
			}
			for _, drop := range tc.drops {
				for _, line := range strings.Split(out, "\n") {
					if strings.HasSuffix(line, drop) || line == drop {
						t.Fatalf("unexpected %q in line %q:\n%s", drop, line, out)
					}
				}
			}
			for sub, want := range tc.counts {
				if got := strings.Count(out, sub); got != want {
					t.Fatalf("count(%q) = %d, want %d:\n%s", sub, got, want, out)
				}
			}
		})
	}
}

func TestSnapshotQueryAndNearestHeading(t *testing.T) {
	els := []map[string]any{
		compactEl(1, "heading", "Pricing"),
		compactEl(2, "button", "Buy $10"),
		compactEl(3, "StaticText", "Unrelated body"),
		compactEl(4, "heading", "Support"),
		compactEl(5, "link", "Contact support"),
		compactEl(6, "StaticText", "Support hours 9-5"),
		compactEl(7, "heading", "Footer"),
		compactEl(8, "link", "Privacy"),
	}
	out := compactSnapshot(t, els, map[string]any{"query": "SUPPORT"})
	if !strings.Contains(out, `heading "Support"`) {
		t.Fatalf("nearest heading missing:\n%s", out)
	}
	if !strings.Contains(out, "Contact support") || !strings.Contains(out, "Support hours 9-5") {
		t.Fatalf("matching rows missing:\n%s", out)
	}
	for _, unwanted := range []string{"Pricing", "Buy $10", "Unrelated body", "Footer", "Privacy"} {
		if strings.Contains(out, unwanted) {
			t.Fatalf("non-matching %q kept in query result:\n%s", unwanted, out)
		}
	}

	none := compactSnapshot(t, els, map[string]any{"query": "no-such-text"})
	for _, unwanted := range []string{"Pricing", "Contact support", "Support"} {
		if strings.Contains(none, unwanted) {
			t.Fatalf("unexpected %q in empty query result:\n%s", unwanted, none)
		}
	}
}

func TestSnapshotMaxChars(t *testing.T) {
	els := []map[string]any{compactEl(1, "heading", "List")}
	for i := 0; i < 30; i++ {
		els = append(els, compactEl(100+i, "link", fmt.Sprintf("Item number %02d", i)))
	}
	const limit = 260
	out := compactSnapshot(t, els, map[string]any{"maxChars": limit})
	if len(out) > limit {
		t.Fatalf("maxChars output length = %d, want <= %d:\n%s", len(out), limit, out)
	}
	if !strings.Contains(out, "omitted") || !strings.Contains(out, "maxChars") {
		t.Fatalf("omitted footer missing or lacks how to get rows:\n%s", out)
	}
	lines := strings.Split(out, "\n")
	last := lines[len(lines)-1]
	if !strings.Contains(last, "rows omitted") {
		t.Fatalf("last line is not an omission notice: %q", last)
	}
	visible := 0
	for _, line := range lines[1 : len(lines)-1] {
		if !compactUIDLine.MatchString(line) && !strings.HasPrefix(line, "heading ") {
			t.Fatalf("cut line is not a complete row: %q", line)
		}
		visible++
	}
	omitted := 0
	for _, line := range lines[1 : len(lines)-1] {
		if strings.HasPrefix(line, "heading ") {
			continue
		}
		omitted++
	}
	// Extract the number reported in the footer and check counts add up.
	fields := strings.Fields(last)
	reported := -1
	for i, f := range fields {
		if f == "rows" && i > 0 {
			n, err := strconv.Atoi(fields[i-1])
			if err == nil {
				reported = n
			}
		}
	}
	if reported < 0 || visible-1+reported != 30 { // heading is visible; 30 links split between shown and omitted
		t.Fatalf("reported omitted=%d visibleLines=%d (heading + %d links), want 30 links + heading split at a row end:\n%s", reported, visible, omitted, out)
	}
	if visible < 2 {
		t.Fatalf("maxChars showed too little:\n%s", out)
	}

	all := compactSnapshot(t, els, map[string]any{"maxChars": 100000})
	if strings.Contains(all, "omitted") || strings.Count(all, "Item number") != 30 {
		t.Fatalf("large maxChars should show all rows:\n%s", all)
	}
}

func TestSnapshotChangesOnly(t *testing.T) {
	mb := newMockBridge(t)
	mb.setElements(
		compactEl(1, "heading", "Home"),
		compactEl(2, "link", "Docs"),
		compactEl(3, "StaticText", "Welcome"),
		compactEl(4, "link", "Old"),
	)
	s := newTestServer(t, mb)
	cs := newTestMCPClient(t, s)

	first := callToolText(t, cs, "take_snapshot", map[string]any{"pageId": 1, "changesOnly": true})
	for _, want := range []string{`heading "Home"`, `link "Docs"`, `"Welcome"`, `link "Old"`} {
		if !strings.Contains(first, want) {
			t.Fatalf("first changesOnly capture missing %q:\n%s", want, first)
		}
	}

	mb.setElements(
		compactEl(1, "heading", "Home"),
		compactEl(2, "link", "Docs"),
		compactEl(3, "StaticText", "Welcome"),
		compactEl(5, "link", "New"),
		compactEl(6, "StaticText", "Fresh text"),
	)
	second := callToolText(t, cs, "take_snapshot", map[string]any{"pageId": 1, "changesOnly": true})
	if !strings.Contains(second, `- link "Old"`) {
		t.Fatalf("removed row missing:\n%s", second)
	}
	if !strings.Contains(second, `+ link "New"`) && !regexp.MustCompile(`\+ \d+_\d+ link "New"`).MatchString(second) {
		t.Fatalf("added row missing uid or row:\n%s", second)
	}
	if !strings.Contains(second, "Fresh text") {
		t.Fatalf("added text missing:\n%s", second)
	}
	for _, unchanged := range []string{"Home", "Docs", "Welcome"} {
		if strings.Contains(second, unchanged) {
			t.Fatalf("unchanged row %q returned in changesOnly:\n%s", unchanged, second)
		}
	}
	if !strings.Contains(second, `+ 1_`) {
		t.Fatalf("added actionable row should have a fresh uid:\n%s", second)
	}

	third := callToolText(t, cs, "take_snapshot", map[string]any{"pageId": 1, "changesOnly": true})
	if !strings.Contains(strings.ToLower(third), "no changes") {
		t.Fatalf("no-change snapshot = %q", third)
	}
	if strings.Contains(third, "Docs") || strings.Contains(third, "New") {
		t.Fatalf("no-change snapshot listed rows:\n%s", third)
	}
}

func TestSnapshotFixturesSaveAtLeastHalf(t *testing.T) {
	fixtures := map[string][]map[string]any{
		"github":    githubLikeFixture(),
		"wikipedia": wikipediaLikeFixture(),
	}
	for name, els := range fixtures {
		t.Run(name, func(t *testing.T) {
			if len(els) < 200 {
				t.Fatalf("fixture has %d rows, want 200+", len(els))
			}
			oldOut := compactSnapshot(t, els, map[string]any{"verbose": true})
			newOut := compactSnapshot(t, els, nil)
			ratio := float64(len(newOut)) / float64(len(oldOut))
			t.Logf("%s: verbose=%d chars, compact=%d chars (%.1f%% of old, %.1f%% smaller)",
				name, len(oldOut), len(newOut), ratio*100, (1-ratio)*100)
			if len(newOut)*2 > len(oldOut) {
				t.Fatalf("%s compact=%d chars, verbose=%d chars: not at least 50%% smaller (%.1f%%)",
					name, len(newOut), len(oldOut), (1-ratio)*100)
			}
			if strings.Contains(newOut, "uid=") {
				t.Fatalf("compact fixture still has uid= prefix")
			}
			for _, longRole := range []string{"RootWebArea", "StaticText", "LayoutTableCell"} {
				if strings.Contains(newOut, longRole) {
					t.Fatalf("compact fixture still has long role %q", longRole)
				}
			}
			// Every unique actionable name must still be present in compact output.
			seen := map[string]int{}
			for _, el := range els {
				role := strings.ToLower(strAny(el["role"]))
				if !snapshotActionableRoles[role] {
					continue
				}
				name := strAny(el["name"])
				if name == "" || strings.TrimSpace(name) == "" {
					continue
				}
				seen[name]++
			}
			for name, want := range seen {
				if got := strings.Count(newOut, fmt.Sprintf("%q", name)); got < want {
					t.Fatalf("actionable %q appears %d times, want at least %d", name, got, want)
				}
			}
			// A price in a table cell must survive.
			if !strings.Contains(newOut, "$19.99") {
				t.Fatalf("fixture price $19.99 was dropped")
			}
		})
	}
}

func githubLikeFixture() []map[string]any {
	els := []map[string]any{
		compactEl(1, "RootWebArea", "octocat/hello-world: My first repository - GitHub"),
		compactEl(2, "navigation", "Global"),
		compactEl(3, "link", "Skip to content"),
		compactEl(4, "StaticText", "Skip to content"),
	}
	header := []string{"Product", "Solutions", "Resources", "Open Source", "Enterprise", "Pricing", "Sign in", "Sign up"}
	for i, name := range header {
		els = append(els, compactEl(10+i, "link", name))
		els = append(els, compactEl(30+i, "StaticText", name))
	}
	els = append(els,
		compactEl(50, "banner", "Repository header"),
		compactEl(51, "link", "octocat / hello-world"),
		compactEl(52, "button", "Watch"),
		compactEl(53, "button", "Fork"),
		compactEl(54, "button", "Star"),
		compactEl(55, "LayoutTableCell", "   "),
		compactEl(56, "heading", "Files"),
		compactEl(57, "LayoutTable", "Name Last commit message Last updated"),
	)
	ref := 100
	for i := 0; i < 40; i++ {
		file := fmt.Sprintf("src/component_%02d.go", i)
		msg := fmt.Sprintf("Update parser path %02d", i)
		when := fmt.Sprintf("%d hours ago", i%12+1)
		els = append(els,
			compactEl(ref, "LayoutTableRow", file+" "+msg+" "+when),
			compactEl(ref+1, "LayoutTableCell", file),
			compactEl(ref+2, "link", file),
			compactEl(ref+3, "StaticText", file),
			compactEl(ref+4, "LayoutTableCell", msg),
			compactEl(ref+5, "StaticText", msg),
			compactEl(ref+6, "LayoutTableCell", when),
			compactEl(ref+7, "StaticText", when),
		)
		ref += 10
	}
	els = append(els,
		compactEl(900, "heading", "README"),
		compactEl(901, "StaticText", "This repository contains a small example service."),
		compactEl(902, "StaticText", "It is used to test snapshots on realistic pages."),
		compactEl(903, "link", "Read the license"),
		compactEl(904, "StaticText", "Read the license"),
		compactEl(905, "heading", "Pricing"),
		compactEl(906, "LayoutTableRow", "Team $19.99"),
		compactEl(907, "LayoutTableCell", "Team"),
		compactEl(908, "StaticText", "Team"),
		compactEl(909, "LayoutTableCell", "$19.99"),
		compactEl(910, "StaticText", "$19.99"),
	)
	return els
}

func wikipediaLikeFixture() []map[string]any {
	els := []map[string]any{
		compactEl(1, "RootWebArea", "Example topic - Wikipedia"),
		compactEl(2, "banner", "Site banner"),
		compactEl(3, "link", "Jump to content"),
		compactEl(4, "StaticText", "Jump to content"),
		compactEl(5, "link", "Main page"),
		compactEl(6, "link", "Contents"),
		compactEl(7, "link", "Current events"),
		compactEl(8, "link", "Random article"),
		compactEl(9, "textbox", "Search Wikipedia"),
		compactEl(10, "button", "Search"),
		compactEl(11, "heading", "Example topic"),
		compactEl(12, "StaticText", "From Wikipedia, the free encyclopedia"),
		compactEl(13, "StaticText", "   "),
	}
	ref := 100
	for p := 0; p < 8; p++ {
		for s := 0; s < 14; s++ {
			els = append(els, compactEl(ref, "StaticText",
				fmt.Sprintf("Paragraph %d sentence %d has details", p+1, s+1)))
			ref++
		}
		els = append(els, compactEl(ref, "link", fmt.Sprintf("Reference %d", p+1)))
		els = append(els, compactEl(ref+1, "StaticText", fmt.Sprintf("Reference %d", p+1)))
		ref += 2
	}
	els = append(els,
		compactEl(500, "heading", "Infobox"),
		compactEl(501, "LayoutTable", "Field Value"),
	)
	for row := 0; row < 12; row++ {
		field := fmt.Sprintf("Field %02d", row)
		value := fmt.Sprintf("Value %02d for the subject", row)
		els = append(els,
			compactEl(ref, "LayoutTableRow", field+" "+value),
			compactEl(ref+1, "LayoutTableCell", field),
			compactEl(ref+2, "StaticText", field),
			compactEl(ref+3, "LayoutTableCell", value),
			compactEl(ref+4, "StaticText", value),
		)
		ref += 5
	}
	els = append(els,
		compactEl(700, "heading", "Contents"),
		compactEl(701, "link", "1 History"),
		compactEl(702, "link", "2 Geography"),
		compactEl(703, "link", "3 Economy"),
		compactEl(704, "link", "4 See also"),
		compactEl(705, "heading", "Pricing"),
		compactEl(706, "LayoutTableRow", "Plan $19.99"),
		compactEl(707, "LayoutTableCell", "Plan"),
		compactEl(708, "StaticText", "Plan"),
		compactEl(709, "LayoutTableCell", "$19.99"),
		compactEl(710, "StaticText", "$19.99"),
	)
	return els
}

// After an action the agent sees only what changed, and the uids it already
// holds for everything else still point at the same nodes.
func TestSnapshotChangesAfterActionKeepOldUIDs(t *testing.T) {
	mb := newMockBridge(t)
	mb.setElements(compactEl(1, "heading", "Home"), compactEl(2, "link", "Docs"), compactEl(3, "button", "Save"), compactEl(4, "link", "Help"))
	s := newTestServer(t, mb)
	cs := newTestMCPClient(t, s)
	first := callToolText(t, cs, "take_snapshot", map[string]any{"pageId": 1})
	docs := regexp.MustCompile(`(\d+_\d+) link "Docs"`).FindStringSubmatch(first)
	save := regexp.MustCompile(`(\d+_\d+) button "Save"`).FindStringSubmatch(first)
	if docs == nil || save == nil {
		t.Fatalf("no uids in:\n%s", first)
	}
	s.mu.Lock()
	s.forgetSnapshot(1) // what every click and fill does
	if _, ok := s.uids[docs[1]]; ok {
		t.Error("an old uid must not work between an action and the next capture")
	}
	s.mu.Unlock()
	// Save was replaced by a new node with the same words; Docs and Help are untouched.
	mb.setElements(compactEl(1, "heading", "Home"), compactEl(2, "link", "Docs"), compactEl(9, "button", "Save"), compactEl(4, "link", "Help"))
	second := callToolText(t, cs, "take_snapshot", map[string]any{"pageId": 1, "changesOnly": true})
	if strings.Contains(second, "Docs") || !regexp.MustCompile(`\+ \d+_\d+ button "Save"`).MatchString(second) {
		t.Fatalf("want only the replaced button:\n%s", second)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.uids[docs[1]] != 2 {
		t.Errorf("kept uid %s points at %d, want node 2", docs[1], s.uids[docs[1]])
	}
	if _, ok := s.uids[save[1]]; ok {
		t.Errorf("uid %s of the replaced button still works", save[1])
	}
}

func TestSnapshotChangesFallBackToFullPage(t *testing.T) {
	mb := newMockBridge(t)
	mb.setElements(compactEl(1, "link", "One"), compactEl(2, "link", "Two"))
	s := newTestServer(t, mb)
	cs := newTestMCPClient(t, s)
	callToolText(t, cs, "take_snapshot", map[string]any{"pageId": 1})
	mb.setElements(compactEl(11, "link", "Three"), compactEl(12, "link", "Four"))
	out := callToolText(t, cs, "take_snapshot", map[string]any{"pageId": 1, "changesOnly": true})
	if strings.Contains(out, "One") || strings.Contains(out, "changes only") || !strings.Contains(out, `link "Four"`) {
		t.Fatalf("a new page should come back whole:\n%s", out)
	}
}

// Looking for something must not break the uids the agent already holds.
func TestSnapshotQueryKeepsOldUIDs(t *testing.T) {
	mb := newMockBridge(t)
	mb.setElements(compactEl(1, "link", "Docs"), compactEl(2, "button", "Save"))
	s := newTestServer(t, mb)
	cs := newTestMCPClient(t, s)
	first := callToolText(t, cs, "take_snapshot", map[string]any{"pageId": 1})
	docs := regexp.MustCompile(`(\d+_\d+) link "Docs"`).FindStringSubmatch(first)
	if docs == nil {
		t.Fatalf("no uid in:\n%s", first)
	}
	callToolText(t, cs, "take_snapshot", map[string]any{"pageId": 1, "query": "save"})
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.uids[docs[1]] != 1 {
		t.Fatalf("uid %s stopped working after a query", docs[1])
	}
}
