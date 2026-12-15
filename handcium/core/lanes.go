package core

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/jayptl-me/handcium/handcium/sites"
	"github.com/jayptl-me/handcium/internal/sysutil"
)

// Lanes: more than one web chat at once, each with its own tab and receipt.
// A lane brings back research, never a file change: the parent is the only
// writer. The registry lives in state.json under "lanes" (same key as
// Python's agent state), so a restarted parent can still ask what its
// lanes did. The conversation opener is injected: core does not own tabs.

// MaxLanes caps concurrent lanes — an allowance decision, not hardware.
const MaxLanes = 3

// AnswerStore caps a stored lane answer (characters).
const AnswerStore = 8000

// WaitS is the default foreground wait when polling a lane.
const WaitS = 120.0

// LanesStatePath is the state file holding the lanes registry.
var LanesStatePath string

// Conversation is one lane's chat: ask one self-contained question, close.
type Conversation interface {
	Ask(text string, limitS float64) (map[string]any, error)
	Close() error
	TabID() any
}

// OpenConversationFunc opens a brand-new chat for a lane. The parent wires
// its turn implementation here; nil leaves every lane failed with a reason.
var OpenConversationFunc func(siteID, sessionID string) (Conversation, error)

var lanesMu sync.Mutex
var lanesRunning = map[string]bool{}

func loadLanesState() map[string]any {
	data, err := os.ReadFile(LanesStatePath)
	if err != nil {
		return map[string]any{}
	}
	var state map[string]any
	if err := json.Unmarshal(data, &state); err != nil || state == nil {
		return map[string]any{}
	}
	return state
}

func lanesRegistry(state map[string]any) map[string]any {
	if lanes, isMap := state["lanes"].(map[string]any); isMap {
		return lanes
	}
	return map[string]any{}
}

// mutateLane changes one lane's record under the one lock and returns it,
// pruning finished history past fifty lanes as Python does.
func mutateLane(laneID string, fields map[string]any) map[string]any {
	lanesMu.Lock()
	defer lanesMu.Unlock()
	state := loadLanesState()
	lanes := lanesRegistry(state)
	state["lanes"] = lanes
	entry, _ := lanes[laneID].(map[string]any)
	if entry == nil {
		entry = map[string]any{}
	}
	for k, v := range fields {
		entry[k] = v
	}
	lanes[laneID] = entry
	if len(lanes) > 50 {
		done := []string{}
		for k, v := range lanes {
			if vm, isMap := v.(map[string]any); isMap && vm["status"] != "running" {
				done = append(done, k)
			}
		}
		sort.Slice(done, func(i, j int) bool {
			return laneFinishRank(lanes[done[i]]) < laneFinishRank(lanes[done[j]])
		})
		prune := maxInt(0, len(lanes)-50)
		if prune > len(done) {
			prune = len(done)
		}
		for _, key := range done[:prune] {
			delete(lanes, key)
		}
	}
	if data, err := json.MarshalIndent(state, "", " "); err == nil {
		writeJSONAtomic(LanesStatePath, data)
	}
	out := make(map[string]any, len(entry))
	for k, v := range entry {
		out[k] = v
	}
	return out
}

func laneFinishRank(v any) float64 {
	m, _ := v.(map[string]any)
	if f, ok := m["finishedAt"].(float64); ok && f != 0 {
		return f
	}
	if f, ok := m["startedAt"].(float64); ok {
		return f
	}
	return 0
}

func laneRegistryNow() map[string]any {
	lanesMu.Lock()
	defer lanesMu.Unlock()
	return lanesRegistry(loadLanesState())
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// Running counts lanes the registry says are running.
func Running() int {
	n := 0
	for _, v := range laneRegistryNow() {
		if m, isMap := v.(map[string]any); isMap && m["status"] == "running" {
			n++
		}
	}
	return n
}

func newLaneID() string {
	var b [5]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("lane_%d", nowFunc().UnixNano())
	}
	return "lane_" + hex.EncodeToString(b[:])
}

// Spawn starts a lane and returns its record at once. Refuses past MaxLanes
// rather than queueing silently. siteID "" means the env default site.
func Spawn(task, siteID, title string) map[string]any {
	text := strings.TrimSpace(task)
	if text == "" {
		return map[string]any{"ok": false, "why": "a lane needs a question; nothing was started"}
	}
	if Running() >= MaxLanes {
		return map[string]any{"ok": false,
			"why": fmt.Sprintf("%d lanes are already running; wait for one with lane_wait, or read one with lanes/lane_read", MaxLanes)}
	}
	chosen, err := sites.Get(siteID)
	if err != nil {
		return map[string]any{"ok": false, "why": err.Error()}
	}
	laneID := newLaneID()
	firstLine := text
	if idx := strings.Index(text, "\n"); idx >= 0 {
		firstLine = text[:idx]
	}
	if title == "" {
		title = firstLine
	}
	mutateLane(laneID, map[string]any{
		"id": laneID, "site": chosen.ID, "task": sysutil.TruncateRunes(text, 2000),
		"title": sysutil.TruncateRunes(title, 90), "status": "running",
		"startedAt": nowFloat(), "finishedAt": nil, "outcome": nil,
		"answer": "", "tab": nil, "turnMs": nil,
	})
	lanesMu.Lock()
	lanesRunning[laneID] = true
	lanesMu.Unlock()
	go runLane(laneID, chosen.ID, text)
	return map[string]any{
		"ok": true, "lane": laneID, "site": chosen.ID,
		"who":  "a new tab on the same site",
		"note": "it is working now; ask again with lanes(), lane_read(lane) or lane_wait(lane)",
	}
}

func runLane(laneID, siteID, text string) {
	started := nowFloat()
	var conv Conversation
	defer func() {
		if conv != nil {
			_ = conv.Close()
		}
		lanesMu.Lock()
		delete(lanesRunning, laneID)
		lanesMu.Unlock()
	}()
	if OpenConversationFunc == nil {
		mutateLane(laneID, map[string]any{
			"status": "failed", "finishedAt": nowFloat(), "outcome": "failed",
			"answer": "", "error": sysutil.TruncateRunes("no conversation opener wired", 600),
			"turnMs": int((nowFloat() - started) * 1000),
		})
		return
	}
	var err error
	conv, err = OpenConversationFunc(siteID, laneID)
	if err != nil {
		mutateLane(laneID, map[string]any{
			"status": "failed", "finishedAt": nowFloat(), "outcome": "failed",
			"answer": "", "error": sysutil.TruncateRunes(err.Error(), 600),
			"turnMs": int((nowFloat() - started) * 1000),
		})
		return
	}
	mutateLane(laneID, map[string]any{"tab": conv.TabID()})
	result, err := conv.Ask(text, 600.0)
	if err != nil {
		mutateLane(laneID, map[string]any{
			"status": "failed", "finishedAt": nowFloat(), "outcome": "failed",
			"answer": "", "error": sysutil.TruncateRunes(err.Error(), 600),
			"turnMs": int((nowFloat() - started) * 1000),
		})
		return
	}
	answerText, _ := result["text"].(string)
	mutateLane(laneID, map[string]any{
		"status": "done", "finishedAt": nowFloat(), "outcome": result["outcome"],
		"answer": sysutil.TruncateRunes(strings.TrimSpace(answerText), AnswerStore),
		"turnMs": int((nowFloat() - started) * 1000), "source": result["source"],
	})
}

// LanesList is every lane, newest first, one line each.
func LanesList() map[string]any {
	reg := laneRegistryNow()
	lanes := []map[string]any{}
	for _, v := range reg {
		if m, isMap := v.(map[string]any); isMap {
			lanes = append(lanes, m)
		}
	}
	sort.Slice(lanes, func(i, j int) bool {
		ai, _ := lanes[i]["startedAt"].(float64)
		aj, _ := lanes[j]["startedAt"].(float64)
		return ai > aj
	})
	now := nowFloat()
	rows := []map[string]any{}
	for _, lane := range lanes {
		answer, _ := lane["answer"].(string)
		firstLine := ""
		if trimmed := strings.TrimSpace(answer); trimmed != "" {
			first := trimmed
			if idx := strings.Index(trimmed, "\n"); idx >= 0 {
				first = trimmed[:idx]
			}
			firstLine = sysutil.TruncateRunes(first, 160)
		}
		startedAt, hasStarted := lane["startedAt"].(float64)
		age := 0
		if hasStarted {
			age = int(now - startedAt)
		}
		stale := lane["status"] == "running" && hasStarted && now-startedAt > 900
		rows = append(rows, map[string]any{
			"lane": lane["id"], "site": lane["site"], "status": lane["status"],
			"stale": stale, "title": lane["title"], "ageS": age,
			"turnMs": lane["turnMs"], "outcome": lane["outcome"],
			"line": firstLine, "error": lane["error"],
		})
	}
	return map[string]any{"ok": true, "running": Running(), "cap": MaxLanes, "lanes": rows}
}

// LaneRead returns one lane's whole answer and how it ended.
func LaneRead(laneID string) map[string]any {
	lane, _ := laneRegistryNow()[laneID].(map[string]any)
	if lane == nil {
		known := []string{}
		for k := range laneRegistryNow() {
			known = append(known, k)
		}
		sort.Strings(known)
		name := "none"
		if len(known) > 0 {
			name = strings.Join(known, ", ")
		}
		return map[string]any{"ok": false, "why": fmt.Sprintf("no lane %s; lanes that exist: %s", laneID, name)}
	}
	return map[string]any{
		"ok": true, "lane": lane["id"], "status": lane["status"],
		"outcome": lane["outcome"], "title": lane["title"], "task": lane["task"],
		"answer": lane["answer"], "turnMs": lane["turnMs"], "error": lane["error"],
	}
}

func clampWait(timeoutS float64) float64 {
	if timeoutS <= 0 {
		timeoutS = WaitS
	}
	if timeoutS < 1 {
		timeoutS = 1
	}
	if timeoutS > 900 {
		timeoutS = 900
	}
	return timeoutS
}

// LaneWait blocks until the lane ends or the timeout, and says which.
func LaneWait(laneID string, timeoutS float64) map[string]any {
	wait := clampWait(timeoutS)
	deadline := time.Now().Add(time.Duration(wait * float64(time.Second)))
	for time.Now().Before(deadline) {
		lane, _ := laneRegistryNow()[laneID].(map[string]any)
		if lane == nil {
			return map[string]any{"ok": false, "why": fmt.Sprintf("no lane %s", laneID)}
		}
		if lane["status"] != "running" {
			answer, _ := lane["answer"].(string)
			return map[string]any{
				"ok": true, "lane": laneID, "status": lane["status"],
				"outcome": lane["outcome"], "answer": sysutil.TruncateRunes(answer, AnswerStore),
				"turnMs": lane["turnMs"], "error": lane["error"],
			}
		}
		time.Sleep(250 * time.Millisecond)
	}
	return map[string]any{
		"ok": false, "lane": laneID,
		"why":  fmt.Sprintf("still running after %ds", int(timeoutS)),
		"hint": "take another step and come back with lane_wait, or lanes() to see it",
	}
}

// WaitForAll waits until no lane runs (or the timeout), then reports all.
func WaitForAll(timeoutS float64) map[string]any {
	wait := clampWait(timeoutS)
	deadline := time.Now().Add(time.Duration(wait * float64(time.Second)))
	for time.Now().Before(deadline) {
		if Running() == 0 {
			break
		}
		time.Sleep(250 * time.Millisecond)
	}
	rows := []map[string]any{}
	for _, v := range laneRegistryNow() {
		if lane, isMap := v.(map[string]any); isMap {
			answer, _ := lane["answer"].(string)
			rows = append(rows, map[string]any{
				"lane": lane["id"], "status": lane["status"], "outcome": lane["outcome"],
				"answer": sysutil.TruncateRunes(answer, AnswerStore), "error": lane["error"],
			})
		}
	}
	return map[string]any{"ok": true, "stillRunning": Running(), "lanes": rows}
}
