package core

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
)

// Which extension build a live probe may grade. The build is read from the
// extension's own source on disk and compared with what a running browser
// answers — two sources, so the row can fail exactly when the browser runs
// older code. Pure: no browser, no bridge.

// DiaMCPDir and BuildFile default from the environment at init, as Python.
var (
	DiaMCPDir string
	BuildFile string
)

var buildRe = regexp.MustCompile(`BUILD\s*=\s*['"]([^'"]+)['"]`)

func initBuildGuardPaths() {
	DiaMCPDir = os.Getenv("DIA_MCP_DIR")
	if DiaMCPDir == "" && Dir != "" {
		// handcium/core -> repo root is two levels up.
		DiaMCPDir = filepath.Dir(filepath.Dir(Dir))
	}
	BuildFile = os.Getenv("DIA_BUILD_FILE")
	if BuildFile == "" {
		BuildFile = filepath.Join(DiaMCPDir, "extension", "background.js")
	}
}

// BuildOnDisk is the build written in the extension's source, or "" when it
// cannot be read. "" is not a build: callers must treat it as unprovable.
func BuildOnDisk(path string) string {
	target := path
	if target == "" {
		target = BuildFile
	}
	fh, err := os.Open(target)
	if err != nil {
		return ""
	}
	defer fh.Close()
	scanner := bufio.NewScanner(fh)
	scanner.Buffer(make([]byte, 0, 64*1024), 10*1024*1024)
	for scanner.Scan() {
		if m := buildRe.FindStringSubmatch(scanner.Text()); m != nil {
			return m[1]
		}
	}
	return ""
}

// BuildCheck: is the running build the one on disk (or the one named)?
// live is what the browser answered; it is never read from a file here.
func BuildCheck(live, expect, path string) (bool, string) {
	want := expect
	if want == "" {
		want = BuildOnDisk(path)
	}
	if want == "" {
		target := path
		if target == "" {
			target = BuildFile
		}
		return false, fmt.Sprintf("no build could be read from %s, so nothing can be proved", target)
	}
	if live == "" {
		return false, fmt.Sprintf("the browser answered no build; expected %s from disk", want)
	}
	if live != want {
		return false, fmt.Sprintf("running %s, but the code on disk is %s - reload the extension", live, want)
	}
	return true, live
}
