package mcpserver

import (
	"os"
	"strings"
	"testing"
)

// Neutral copy is part of the phase-1 contract: these are the exact
// operator-facing strings the audit names. Copy has no runtime symbol, so its
// declaration site is the file itself. Legacy config keys (the lowercase dia
// name) and legacy DIA_* variable names are kept on purpose and are not
// asserted here.
func TestNeutralBrowserCopy(t *testing.T) {
	cases := []struct {
		file string
		want []string
		drop []string
	}{
		{"server.go", []string{
			"Controls only pages claimed by this session in the browser.",
			"no web tabs open in the browser",
			"is not available in this browser.",
		}, []string{"in Dia", "driving Dia", "wakeDia"}},
		{"../../extension/manifest.json", []string{
			`"description": "Drive the browser you already have open:`,
		}, []string{"Drive the Dia browser"}},
		{"../bridge/bridge.go", []string{
			"local half of the browser bridge",
			"extension must be loaded in the browser",
		}, []string{"local half of the Dia bridge", "loaded in Dia"}},
		{"../../handcium/tabdriver/tabdriver.go", []string{
			"our side of the browser bridge",
			"the browser's background worker may be asleep",
			"bring the browser to the front",
		}, []string{"Dia's background worker", "bring Dia"}},
		{"../../cmd/handcium/models.go", []string{
			"model menu through the browser",
			"a tab the browser parks in the",
		}, []string{"through Dia", "that Dia parks"}},
		{"../setuptools/register.go", []string{
			"The browser must be open with the extension loaded",
			"it is a click in your browser's extension settings",
		}, []string{"Dia must be open", "click in Dia", "chrome://extensions"}},
		{"tools2.go", []string{
			"Not available in this browser.",
		}, []string{"Not available on Dia", "which Dia cannot offer", "when driving Dia"}},
		{"../../handcium/agent/prompt.go", []string{
			"Open the browser, check the Handcium extension is loaded",
			"Open the browser on a chatgpt.com tab",
		}, []string{"Open Dia"}},
	}
	for _, tc := range cases {
		body, err := os.ReadFile(tc.file)
		if err != nil {
			t.Fatalf("read %s: %v", tc.file, err)
		}
		for _, want := range tc.want {
			if !strings.Contains(string(body), want) {
				t.Errorf("%s is missing neutral copy %q", tc.file, want)
			}
		}
		for _, drop := range tc.drop {
			if strings.Contains(string(body), drop) {
				t.Errorf("%s still contains brand copy %q", tc.file, drop)
			}
		}
	}
}
