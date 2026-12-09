// Package core: the small shared behaviours of the web-brain harness —
// pacing, stuck rows, status, notify, redact, say, native routing, slash
// commands, lanes and the build guard. Port of the matching dia-agent
// modules, one file per module, state-file formats unchanged.
//
// Paths default beside this package's source (the Python HERE). Tests and
// embedders point the exported path vars at scratch dirs before use.
package core

import (
	"os"
	"path/filepath"
	"runtime"
	"time"
)

// Dir is this package's directory: where pacing.jsonl, recoveries/ and
// requests/ live by default, as in Python beside the module file.
var Dir string

// RequestsDir is where the web files requests and we drop replies.
var RequestsDir string

// HereDir is the harness root relative message paths resolve against.
var HereDir string

// nowFunc is the clock. Tests pin it.
var nowFunc = time.Now

func init() {
	if _, file, _, ok := runtime.Caller(0); ok {
		Dir = filepath.Dir(file)
	}
	HereDir = Dir
	RequestsDir = filepath.Join(Dir, "requests")
	PacingLogPath = filepath.Join(Dir, "pacing.jsonl")
	PacingStatePath = filepath.Join(Dir, "pacing.json")
	RecoveriesDir = filepath.Join(Dir, "recoveries")
	GameDir = "/Users/jay/Development/Projects/Games/zombie-city"
	LanesStatePath = filepath.Join(Dir, "state.json")
	initBuildGuardPaths()
}

// truncRunes cuts s to n characters, as Python string slicing counts them.
func truncRunes(s string, n int) string {
	if n < 0 {
		n = 0
	}
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

func writeJSONAtomic(path string, data []byte) {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return
	}
	_ = os.Rename(tmp, path)
}

func runeLen(s string) int { return len([]rune(s)) }
