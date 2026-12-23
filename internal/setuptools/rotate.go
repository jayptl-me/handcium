package setuptools

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// RotateTargets are the two files that hold the one bridge token.
func RotateTargets(root string) [2]string {
	return [2]string{
		filepath.Join(root, ".bridge-token"),
		filepath.Join(root, "extension", "bridge-token.txt"),
	}
}

func archiveDir(c Config) string {
	if c.ArchiveDir != "" {
		return c.ArchiveDir
	}
	return filepath.Join(c.Home, ".local", "state", "handcium", "retired-tokens")
}

func writeSecret(path, value string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(value + "\n"); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Chmod(path, 0o600)
}

func newTokenValue() (string, error) {
	var b [24]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// rotateToken archives the old pair, then writes both files with one new
// 48-hex value (0600). The value is never printed.
func rotateToken(c Config) error {
	c = c.withDefaults()
	targets := RotateTargets(c.Root)
	value, err := newTokenValue()
	if err != nil {
		return err
	}
	archive := archiveDir(c)
	if err := os.MkdirAll(archive, 0o700); err != nil {
		return err
	}
	_ = os.Chmod(archive, 0o700)
	stamp := c.Now().UTC().Format("20060102T150405Z")
	for _, path := range targets {
		rel, rerr := filepath.Rel(c.Root, path)
		if rerr != nil {
			rel = path
		}
		if fileExists(path) {
			old, rerr := os.ReadFile(path)
			if rerr != nil {
				return rerr
			}
			kept := filepath.Join(archive, strings.ReplaceAll(rel, string(filepath.Separator), "-")+"."+stamp)
			if err := os.WriteFile(kept, old, 0o600); err != nil {
				return err
			}
			_ = os.Chmod(kept, 0o600)
			fmt.Fprintf(c.Out, "archived the old %s at %s\n", rel, kept)
		}
	}
	for _, path := range targets {
		rel, rerr := filepath.Rel(c.Root, path)
		if rerr != nil {
			rel = path
		}
		if err := writeSecret(path, value); err != nil {
			return err
		}
		fmt.Fprintf(c.Out, "wrote %s (0600)\n", rel)
	}
	fmt.Fprintln(c.Out, "next: restart the bridge so it re-reads .bridge-token, then reload the Handcium extension")
	return nil
}

// RotateRun is rotate-token's core: dry runs print the plan and write
// nothing; --apply rotates both copies. Exit code 0, or 1 on failure.
func RotateRun(c Config, apply bool) int {
	c = c.withDefaults()
	targets := RotateTargets(c.Root)
	verb := "would write"
	if apply {
		verb = "writing"
	}
	fmt.Fprintf(c.Out, "%s a new 48-character token to %d files:\n", verb, len(targets))
	for _, path := range targets {
		rel, err := filepath.Rel(c.Root, path)
		if err != nil {
			rel = path
		}
		note := "missing, would be created"
		if fileExists(path) {
			note = "replaces the current value"
		}
		fmt.Fprintf(c.Out, "  %s (%s)\n", rel, note)
	}
	if !apply {
		fmt.Fprintln(c.Out, "dry run: nothing written. Re-run with --apply.")
		return 0
	}
	if err := rotateToken(c); err != nil {
		fmt.Fprintln(c.Err, err)
		return 1
	}
	return 0
}

// RotateMain is the rotate-token CLI (--apply to write; default dry run).
func RotateMain(args []string, c Config) int {
	c = c.withDefaults()
	fs := flag.NewFlagSet("rotate-token", flag.ContinueOnError)
	fs.SetOutput(c.Err)
	apply := fs.Bool("apply", false, "write the new token (default: dry run)")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return 0
		}
		return 2
	}
	return RotateRun(c, *apply)
}

// RunRotateToken is the cmd/handcium entry point for `rotate-token`.
func RunRotateToken(args []string) int {
	root := findRepoRoot()
	if !isHandciumCheckout(root) {
		fmt.Fprintln(os.Stderr, "Handcium installation not found: keep the binary and extension together")
		return 1
	}
	return RotateMain(args, Config{Root: root})
}
