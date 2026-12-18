package mcpserver

import (
	"testing"
)

func TestWakeTargetSelection(t *testing.T) {
	// The shipped default stays Dia, with its macOS app path.
	got, ok := wakeTarget("")
	if !ok || got.appName != "Dia" || got.appPath != "/Applications/Dia.app" {
		t.Fatalf("default wake target = %+v, ok=%v; want the Dia app row", got, ok)
	}
	got, ok = wakeTarget("dia")
	if !ok || got.appName != "Dia" {
		t.Fatalf("dia wake target = %+v, ok=%v", got, ok)
	}
	// A browser with no extension / no OS wake path resolves to no target:
	// the caller must not guess an `open` command for it.
	if _, ok := wakeTarget("firefox"); ok {
		t.Fatal("a browser with no wake row must resolve to no target")
	}

	t.Setenv("HANDCIUM_BROWSER", "firefox")
	if id := configuredBrowserID(); id != "firefox" {
		t.Fatalf("configuredBrowserID = %q, want firefox", id)
	}
	t.Setenv("HANDCIUM_BROWSER", "")
	if id := configuredBrowserID(); id != defaultBrowserID {
		t.Fatalf("unset browser = %q, want shipped default %q", id, defaultBrowserID)
	}
}

func TestWakeBrowserGateAndNoExtension(t *testing.T) {
	dir := t.TempDir() // stands in for /Applications/Dia.app so the stat succeeds

	oldTable, oldOpen := browserWakeTable, wakeOpen
	browserWakeTable = map[string]browserWake{"dia": {appPath: dir, appName: "Dia"}}
	var opened []string
	wakeOpen = func(name string) error { opened = append(opened, name); return nil }
	t.Cleanup(func() { browserWakeTable, wakeOpen = oldTable, oldOpen })

	t.Setenv("DIA_WAKE", "") // the gate must read the current prefix
	t.Setenv("HANDCIUM_BROWSER", "dia")

	t.Setenv("HANDCIUM_WAKE", "0")
	if wakeBrowser() || len(opened) != 0 {
		t.Fatalf("WAKE=0 must not launch anything; opened=%v", opened)
	}

	t.Setenv("HANDCIUM_WAKE", "1")
	if !wakeBrowser() || len(opened) != 1 || opened[0] != "Dia" {
		t.Fatalf("WAKE=1 must wake Dia once; opened=%v", opened)
	}

	// No extension present for a browser with no wake row: select it and
	// nothing is launched.
	opened = nil
	t.Setenv("HANDCIUM_BROWSER", "firefox")
	if wakeBrowser() || len(opened) != 0 {
		t.Fatalf("browser with no wake row must not launch anything; opened=%v", opened)
	}
}
