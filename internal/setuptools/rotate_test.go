package setuptools

import (
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

var hex48AnyRe = regexp.MustCompile(`[0-9a-f]{48}`)

func TestRotateTokenWritesBothKeepsOldNeverPrints(t *testing.T) {
	cfg, root, home := setupCfg(t)
	_ = os.Remove(filepath.Join(root, ".bridge-token"))
	_ = os.Remove(filepath.Join(root, "extension", "bridge-token.txt"))
	oldValue := strings.Repeat("a", 48)
	bridgeToken := filepath.Join(root, ".bridge-token")
	writeFile(t, bridgeToken, oldValue+"\n")
	if err := os.Chmod(bridgeToken, 0o600); err != nil {
		t.Fatal(err)
	}

	cfg = resetOut(cfg)
	if rc := RotateRun(cfg, false); rc != 0 {
		t.Fatalf("dry run failed:\n%s", outText(cfg))
	}
	dryOut := outText(cfg)
	if got := readTokenFile(bridgeToken); got != oldValue {
		t.Fatalf("the dry run wrote the token: %q", got)
	}

	cfg = resetOut(cfg)
	if rc := RotateRun(cfg, true); rc != 0 {
		t.Fatalf("apply failed:\n%s", outText(cfg))
	}
	applyOut := outText(cfg)

	values := map[string]string{}
	for _, rel := range []string{".bridge-token", filepath.Join("extension", "bridge-token.txt")} {
		path := filepath.Join(root, rel)
		if !fileExists(path) {
			t.Fatalf("%s was not written", rel)
		}
		value := readTokenFile(path)
		values[rel] = value
		if !hex48TestRe.MatchString(value) {
			t.Fatalf("%s is not a 48-character hex token: %q", rel, value)
		}
		if runtime.GOOS != "windows" {
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if mode := info.Mode().Perm(); mode != 0o600 {
				t.Fatalf("%s has mode %o, want 600", rel, mode)
			}
		}
		if value == oldValue {
			t.Fatalf("%s still holds the old value", rel)
		}
	}
	if values[".bridge-token"] != values[filepath.Join("extension", "bridge-token.txt")] {
		t.Fatal("the two copies disagree")
	}

	archive := filepath.Join(home, ".local", "state", "handcium", "retired-tokens")
	kept, err := os.ReadDir(archive)
	if err != nil || len(kept) == 0 {
		t.Fatalf("the old value was not archived: %v %v", kept, err)
	}
	oldKept, _ := os.ReadFile(filepath.Join(archive, kept[0].Name()))
	if strings.TrimSpace(string(oldKept)) != oldValue {
		t.Fatalf("the archived copy does not hold the old value: %q", oldKept)
	}

	for _, stream := range []string{dryOut, applyOut} {
		if hex48AnyRe.MatchString(stream) {
			t.Fatal("the output printed a 48-character token")
		}
	}
	if !strings.Contains(dryOut, "would write") {
		t.Fatal("the dry run does not say 'would write'")
	}
	if strings.Contains(applyOut, "would write") {
		t.Fatal("the --apply run says 'would write' while it writes")
	}
	if !strings.Contains(applyOut, "writing a new 48-character token") {
		t.Fatal("the --apply run never says it is writing")
	}
}

func TestRotateMainFlags(t *testing.T) {
	cfg, root, _ := setupCfg(t)
	_ = os.Remove(filepath.Join(root, ".bridge-token"))
	_ = os.Remove(filepath.Join(root, "extension", "bridge-token.txt"))

	// Default (no flags) is a dry run and writes nothing.
	cfg = resetOut(cfg)
	if rc := RotateMain(nil, cfg); rc != 0 {
		t.Fatalf("dry run rc=%d out=%s", rc, outText(cfg))
	}
	if !strings.Contains(outText(cfg), "dry run: nothing written") {
		t.Fatalf("expected dry-run message:\n%s", outText(cfg))
	}
	if fileExists(filepath.Join(root, ".bridge-token")) {
		t.Fatal("dry run must not create .bridge-token")
	}

	// --apply writes both copies.
	cfg = resetOut(cfg)
	if rc := RotateMain([]string{"--apply"}, cfg); rc != 0 {
		t.Fatalf("--apply rc=%d out=%s", rc, outText(cfg))
	}
	assertTokenPair(t, root, "RotateMain --apply")

	// --help exits 0.
	cfg = resetOut(cfg)
	if rc := RotateMain([]string{"--help"}, cfg); rc != 0 {
		t.Fatalf("--help rc=%d, want 0", rc)
	}

	// Unknown flag exits 2.
	cfg = resetOut(cfg)
	if rc := RotateMain([]string{"--bogus"}, cfg); rc != 2 {
		t.Fatalf("unknown flag rc=%d, want 2", rc)
	}
}
