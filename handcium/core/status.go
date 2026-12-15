package core

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/jayptl-me/handcium/internal/sysutil"
)

// Status: one line answering is the web working, idle, or waiting on us?
// Three facts settle it: newest request, newest code write, and which
// request a reply names as answered. Content cannot lie about that last
// one the way timestamps can.

// GameDir is the game folder whose code writes are the heartbeat.
var GameDir string

// IdleAfter is how stale both sides must be to read idle (seconds).
const IdleAfter = 3600.0

var skipDirs = map[string]bool{".godot": true, "build": true, ".import": true, "generated": true}

var codeSuffixes = []string{".gd", ".tscn", ".tres", ".godot", ".cfg"}

func mtimeFloat(path string) (float64, bool) {
	info, err := os.Stat(path)
	if err != nil {
		return 0, false
	}
	return float64(info.ModTime().UnixNano()) / 1e9, true
}

// NewestWrite finds the newest code or scene file under root.
func NewestWrite(root string) (float64, string) {
	bestM, bestP := 0.0, ""
	_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if skipDirs[d.Name()] && path != root {
				return filepath.SkipDir
			}
			return nil
		}
		ip := path
		matched := false
		for _, suffix := range codeSuffixes {
			if strings.HasSuffix(d.Name(), suffix) {
				matched = true
				break
			}
		}
		if !matched {
			return nil
		}
		if m, ok := mtimeFloat(ip); ok && m > bestM {
			bestM, bestP = m, path
		}
		return nil
	})
	return bestM, bestP
}

// NewestRequest finds the newest request file and its payload.
func NewestRequest() (float64, string, map[string]any) {
	bestM, bestP := 0.0, ""
	payload := map[string]any{}
	entries, err := os.ReadDir(RequestsDir)
	if err != nil {
		return bestM, bestP, payload
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		path := filepath.Join(RequestsDir, entry.Name())
		m, ok := mtimeFloat(path)
		if !ok || m <= bestM {
			continue
		}
		bestM, bestP = m, path
		payload = map[string]any{}
		if data, err := os.ReadFile(path); err == nil {
			var parsed map[string]any
			if json.Unmarshal(data, &parsed) == nil && parsed != nil {
				payload = parsed
			}
		}
	}
	return bestM, bestP, payload
}

// NewestOutgoing finds the most recent outgoing-*.md drop in requests/.
func NewestOutgoing() (float64, string) {
	bestM, bestP := 0.0, ""
	entries, err := os.ReadDir(RequestsDir)
	if err != nil {
		return bestM, bestP
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasPrefix(name, "outgoing-") || !strings.HasSuffix(name, ".md") {
			continue
		}
		path := filepath.Join(RequestsDir, name)
		if m, ok := mtimeFloat(path); ok && m > bestM {
			bestM, bestP = m, path
		}
	}
	return bestM, bestP
}

// AnsweredRequests maps each request named in OUTGOING.md to the drop that
// answers it, by content — never by clock.
func AnsweredRequests() map[string]string {
	rows := map[string]string{}
	data, err := os.ReadFile(filepath.Join(RequestsDir, "OUTGOING.md"))
	if err != nil {
		return rows
	}
	for _, line := range strings.Split(string(data), "\n") {
		if !strings.HasPrefix(line, "|") || !strings.Contains(line, "answers ") {
			continue
		}
		cells := []string{}
		for _, c := range strings.Split(strings.Trim(line, "|"), "|") {
			cells = append(cells, strings.TrimSpace(c))
		}
		if len(cells) < 2 {
			continue
		}
		name := cells[1]
		for _, cell := range cells {
			if strings.HasPrefix(cell, "answers ") {
				fields := strings.Fields(cell)
				if len(fields) >= 2 {
					target := strings.TrimRight(fields[1], ".,")
					rows[target] = name
				}
			}
		}
	}
	return rows
}

// Ago renders an age the way status.py does.
func Ago(seconds float64) string {
	if seconds < 90 {
		return fmt.Sprintf("%ds ago", int(seconds))
	}
	if seconds < 5400 {
		return fmt.Sprintf("%dm ago", int(seconds/60))
	}
	return fmt.Sprintf("%.1fh ago", seconds/3600)
}

// StatusVerdict is the one-line verdict from the three ages. Answered is
// the drop naming the newest request ("" when none does). Ages are math.Inf
// when their side has never happened, as in Python.
func StatusVerdict(writeAge, reqAge, outAge float64, answered string, hasOut bool) string {
	repliedUnread := answered != "" && writeAge > 0
	switch {
	case repliedUnread && writeAge < outAge:
		return "WORKING — it has written since our reply to that request"
	case repliedUnread:
		return "WAITING ON IT — our reply answers its newest request and nothing has been written since"
	case reqAge > IdleAfter && writeAge > IdleAfter && (!hasOut || outAge > IdleAfter):
		return "IDLE — nothing running and nothing owed"
	case writeAge < reqAge:
		return "WORKING — it has written since its last request"
	default:
		return "WAITING ON US — its request is newer than anything we did"
	}
}

// StatusReport renders status.py's output (long adds the file table).
func StatusReport(long bool) string {
	now := float64(nowFunc().UnixNano()) / 1e9
	writeM, writeP := NewestWrite(GameDir)
	reqM, reqP, req := NewestRequest()
	outM, outP := NewestOutgoing()

	age := func(m float64) float64 {
		if m == 0 {
			return math.Inf(1)
		}
		return now - m
	}
	writeAge, reqAge, outAge := age(writeM), age(reqM), age(outM)

	reqName := ""
	if reqP != "" {
		reqName = filepath.Base(reqP)
	}
	answered := AnsweredRequests()[reqName]
	verdict := StatusVerdict(writeAge, reqAge, outAge, answered, outM != 0)

	lines := []string{verdict}
	if reqP != "" {
		what, _ := req["what"].(string)
		if what == "" {
			what = "?"
		}
		lines = append(lines, fmt.Sprintf("  last request %s: %s", Ago(reqAge), what))
	}
	if writeP != "" {
		rel, err := filepath.Rel(GameDir, writeP)
		if err != nil {
			rel = writeP
		}
		lines = append(lines, fmt.Sprintf("  last write   %s: %s", Ago(writeAge), rel))
	}
	if outP != "" {
		why := " (does NOT answer the newest request)"
		if answered != "" {
			why = fmt.Sprintf(" (answers %s)", reqName)
		}
		lines = append(lines, fmt.Sprintf("  last reply   %s: %s%s", Ago(outAge), filepath.Base(outP), why))
	}
	if strings.HasPrefix(verdict, "WAITING") {
		if detail, ok := req["detail"].(string); ok && detail != "" {
			flat := strings.Join(strings.Fields(detail), " ")
			if runeLen(flat) > 600 {
				flat = sysutil.TruncateRunes(flat, 600) + "…"
			}
			lines = append(lines, "", "  it asks for: "+flat)
		}
	}
	if long {
		lines = append(lines, "", "newest files:")
		type row struct {
			m    float64
			path string
		}
		rows := []row{}
		_ = filepath.WalkDir(GameDir, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				if skipDirs[d.Name()] && path != GameDir {
					return filepath.SkipDir
				}
				return nil
			}
			if m, ok := mtimeFloat(path); ok {
				rows = append(rows, row{m, path})
			}
			return nil
		})
		sort.Slice(rows, func(i, j int) bool { return rows[i].m > rows[j].m })
		for i, r := range rows {
			if i >= 10 {
				break
			}
			rel, err := filepath.Rel(GameDir, r.path)
			if err != nil {
				rel = r.path
			}
			lines = append(lines, fmt.Sprintf("  %9s  %s", Ago(now-r.m), rel))
		}
	}
	return strings.Join(lines, "\n") + "\n"
}
