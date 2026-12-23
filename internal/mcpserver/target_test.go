package mcpserver

import "testing"

func TestScopedCommandTargetEnvAttachment(t *testing.T) {
	s := New()
	clearTargetEnv := func() {
		t.Setenv("HANDCIUM_TARGET_WORKER", "")
		t.Setenv("HANDCIUM_TARGET_PROFILE", "")
		t.Setenv("DIA_TARGET_WORKER", "")
		t.Setenv("DIA_TARGET_PROFILE", "")
	}

	clearTargetEnv()
	env, err := s.scopedCommand(map[string]any{"type": "status"})
	if err != nil {
		t.Fatal(err)
	}
	inner, _ := env["command"].(map[string]any)
	if inner["type"] != "status" || inner["agent"] != s.owner {
		t.Fatalf("base scoped envelope = %v", env)
	}
	if _, ok := inner["targetWorker"]; ok {
		t.Fatalf("unset env must not attach targetWorker: %v", inner)
	}
	if _, ok := inner["targetProfile"]; ok {
		t.Fatalf("unset env must not attach targetProfile: %v", inner)
	}

	t.Setenv("HANDCIUM_TARGET_WORKER", " worker-1 ")
	t.Setenv("HANDCIUM_TARGET_PROFILE", "Work")
	env, err = s.scopedCommand(map[string]any{"type": "status"})
	if err != nil {
		t.Fatal(err)
	}
	inner, _ = env["command"].(map[string]any)
	if inner["targetWorker"] != "worker-1" || inner["targetProfile"] != "Work" {
		t.Fatalf("target env not attached: %v", inner)
	}
	if env["type"] != "handcium.scoped.v1" {
		t.Fatalf("envelope type = %v", env["type"])
	}

	// Caller-supplied target fields are preserved when env is unset.
	clearTargetEnv()
	env, err = s.scopedCommand(map[string]any{
		"type": "status", "targetWorker": "caller-worker", "targetProfile": "Personal",
	})
	if err != nil {
		t.Fatal(err)
	}
	inner, _ = env["command"].(map[string]any)
	if inner["targetWorker"] != "caller-worker" || inner["targetProfile"] != "Personal" {
		t.Fatalf("caller target fields not preserved: %v", inner)
	}
}

func TestBrowserNeutralDefaults(t *testing.T) {
	if defaultBrowserID != "chrome" {
		t.Fatalf("defaultBrowserID = %q, want chrome", defaultBrowserID)
	}
	for _, id := range []string{"chrome", "chromium", "edge", "brave", "arc", "vivaldi", "opera", "ardia", "dia"} {
		w, ok := wakeTarget(id)
		if !ok || w.appName == "" || w.appPath == "" {
			t.Fatalf("wakeTarget(%q) = %+v, ok=%v; want supported row", id, w, ok)
		}
	}
	if w, ok := wakeTarget("dia"); !ok || w.appName != "Dia" {
		t.Fatalf("explicit dia wake target = %+v, ok=%v", w, ok)
	}
	if _, ok := wakeTarget("firefox"); ok {
		t.Fatal("unsupported browser must resolve to no wake target")
	}
	t.Setenv("HANDCIUM_BROWSER", "")
	t.Setenv("DIA_BROWSER", "")
	if got := configuredBrowserID(); got != "chrome" {
		t.Fatalf("configuredBrowserID unset = %q, want chrome", got)
	}
	if got, _ := wakeTarget(""); got.appName != browserWakeTable["chrome"].appName {
		t.Fatalf("wakeTarget('') = %+v, want chrome row", got)
	}
	t.Setenv("HANDCIUM_BROWSER", "Edge")
	if got := configuredBrowserID(); got != "edge" {
		t.Fatalf("configuredBrowserID(Edge) = %q, want edge", got)
	}
}
