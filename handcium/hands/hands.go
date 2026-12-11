// Package hands is files, shell and read-only git, spoken as tools.
//
// Port of dia-agent/hands.py. Two numbers decide the shape, both from the
// tunnel docs: a request must finish within 120 seconds and within 10 MiB,
// so every result caps its output and run_command never waits longer than
// 100 seconds — a longer command becomes a job collected with job_output.
// The working directory comes from state.json, which the ACP agent rewrites
// on every turn; it is read on every call because the MCP process outlives
// any one turn. In-process callers (loop) scope the directory per context
// instead of per thread: see WithContext.
package hands

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"time"
)

const (
	ServerName    = "dia-hands"
	ServerVersion = "0.1.0"

	// MaxText caps one tool result's text, far below the tunnel's 10 MiB.
	MaxText = 30_000
	// CommandCapS is the tunnel budget minus room to serialise and answer.
	CommandCapS    = 100.0
	PhoneMaxPerRun = 6
	RelatedMax     = 8
)

var phoneSent atomic.Int64

// Mode is DIA_HANDS_MODE: safe (read-only verbs), trusted, or dangerous.
var Mode = envMode()

func envMode() string {
	m := strings.ToLower(strings.TrimSpace(os.Getenv("DIA_HANDS_MODE")))
	if m == "" {
		return "safe"
	}
	return m
}

// StatePath is where the agent records the working directory. The agent and
// this server must agree: set HANDCIUM_STATE_PATH in both processes.
func StatePath() string {
	if p := os.Getenv("HANDCIUM_STATE_PATH"); p != "" {
		return p
	}
	return "state.json"
}

func stateDir() string {
	if d := filepath.Dir(StatePath()); d != "" {
		return d
	}
	return "."
}

func requestsDir() string {
	if d := os.Getenv("HANDCIUM_REQUESTS_DIR"); d != "" {
		return d
	}
	return filepath.Join(stateDir(), "requests")
}

func stepsDir() string {
	if d := os.Getenv("HANDCIUM_STEPS_DIR"); d != "" {
		return d
	}
	return filepath.Join(stateDir(), "steps")
}

func relatedPath() string {
	if p := os.Getenv("HANDCIUM_RELATED_PATH"); p != "" {
		return p
	}
	return filepath.Join(stateDir(), "related.json")
}

// AllowPath is the tunnel grant file: a fresh grant Jay leaves here lets
// the ChatGPT tunnel write or run until it expires.
func AllowPath() string {
	if p := os.Getenv("HANDCIUM_ALLOW_PATH"); p != "" {
		return p
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "state", "dia-hands", "allow.json")
}

func logLine(msg string) {
	fmt.Fprintf(os.Stderr, "[%s] %s\n", ServerName, msg)
}

// ---- where we are -----------------------------------------------------------

type ctxKey struct{}

// SessionCtx carries one thread's folder and id, replacing Python's
// threading.local: prompts run on their own goroutines, so a process-wide
// value would let one thread's write land in another thread's project.
type SessionCtx struct {
	CWD       string
	SessionID string
}

// WithContext scopes every hand called with ctx to one folder.
func WithContext(ctx context.Context, cwd, sessionID string) context.Context {
	real := ""
	if cwd != "" {
		if r, err := realPath(cwd); err == nil {
			if st, err := os.Stat(r); err == nil && st.IsDir() {
				real = r
			}
		}
	}
	return context.WithValue(ctx, ctxKey{}, SessionCtx{CWD: real, SessionID: sessionID})
}

func sessionFrom(ctx context.Context) SessionCtx {
	if ctx != nil {
		if v, ok := ctx.Value(ctxKey{}).(SessionCtx); ok {
			return v
		}
	}
	return SessionCtx{}
}

// Process-wide fallback for callers with no context (the MCP server wraps
// these per call). Not goroutine-scoped: prefer WithContext.
var (
	fallbackCWD     atomic.Value // string
	fallbackSession atomic.Value // string
)

// SetWorkingDir scopes this process's hands to one folder ("" clears).
func SetWorkingDir(path string) {
	real := ""
	if path != "" {
		if r, err := realPath(path); err == nil {
			if st, err := os.Stat(r); err == nil && st.IsDir() {
				real = r
			}
		}
	}
	fallbackCWD.Store(real)
}

// SetSession says which thread this process serves.
func SetSession(id string) { fallbackSession.Store(id) }

func ctxSession(ctx context.Context) string {
	if id := sessionFrom(ctx).SessionID; id != "" {
		return id
	}
	if v := fallbackSession.Load(); v != nil {
		return v.(string)
	}
	return ""
}

// WorkingDir is this thread's folder when one was set, else the value the
// agent records in state.json.
func WorkingDir(ctx context.Context) (string, error) {
	if cwd := sessionFrom(ctx).CWD; cwd != "" {
		return cwd, nil
	}
	if v := fallbackCWD.Load(); v != nil && v.(string) != "" {
		return v.(string), nil
	}
	data, err := os.ReadFile(StatePath())
	if err != nil {
		if os.IsNotExist(err) {
			return "", fmt.Errorf("no state.json yet: send one message in the T3 thread first, so the agent can record which project this is")
		}
		return "", err
	}
	var st struct {
		Hands struct {
			CWD string `json:"cwd"`
		} `json:"hands"`
	}
	if err := json.Unmarshal(data, &st); err != nil {
		return "", fmt.Errorf("state.json could not be read (%v)", err)
	}
	cwd := st.Hands.CWD
	if cwd == "" {
		return "", fmt.Errorf("state.json has no usable cwd (%q)", cwd)
	}
	if r, err := realPath(cwd); err == nil {
		if s, err := os.Stat(r); err == nil && s.IsDir() {
			return r, nil
		}
	}
	return "", fmt.Errorf("state.json has no usable cwd (%q)", cwd)
}

// realPath is os.path.realpath: symlinks resolved for the existing prefix,
// lexical for the rest (the target may not exist yet).
func realPath(p string) (string, error) {
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", err
	}
	abs = filepath.Clean(abs)
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		return resolved, nil
	}
	dir, rest := filepath.Split(abs)
	if dir == abs {
		return abs, nil
	}
	resolvedDir, err := realPath(dir)
	if err != nil {
		return abs, nil
	}
	return filepath.Join(resolvedDir, rest), nil
}

func expandUser(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		home, _ := os.UserHomeDir()
		if p == "~" {
			return home
		}
		return filepath.Join(home, p[2:])
	}
	return p
}

// OutsideFolder is a path outside the session folder: the caller's fault,
// never a setup fault.
type OutsideFolder struct{ Msg string }

func (e *OutsideFolder) Error() string { return e.Msg }

// isWithin reports whether child is equal to or inside parent. Both paths
// must be cleaned absolute paths.
func isWithin(parent, child string) bool {
	rel, err := filepath.Rel(parent, child)
	if err != nil {
		return false
	}
	return rel == "." || (rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)))
}

// Resolve is a path inside the session directory, or a loud refusal.
func Resolve(ctx context.Context, path string) (string, error) {
	root, err := WorkingDir(ctx)
	if err != nil {
		return "", err
	}
	root, _ = realPath(root)
	if path == "" {
		return root, nil
	}
	path = expandUser(path)
	candidate := path
	if !filepath.IsAbs(candidate) {
		candidate = filepath.Join(root, candidate)
	}
	real, err := realPath(candidate)
	if err != nil {
		return "", err
	}
	if !isWithin(root, real) {
		return "", &OutsideFolder{Msg: fmt.Sprintf("%q is outside the session directory %s", path, root)}
	}
	return real, nil
}

// ---- related folders: context from outside, read-only -----------------------

type relatedRow struct {
	CWD     string   `json:"cwd"`
	Folders []string `json:"folders"`
	At      float64  `json:"at"`
}

func relatedTable() map[string]relatedRow {
	data, err := os.ReadFile(relatedPath())
	if err != nil {
		return map[string]relatedRow{}
	}
	var t map[string]relatedRow
	if json.Unmarshal(data, &t) != nil || t == nil {
		return map[string]relatedRow{}
	}
	return t
}

func relatedRowFor(ctx context.Context) *relatedRow {
	session := ctxSession(ctx)
	if session == "" {
		return nil
	}
	root, err := WorkingDir(ctx)
	if err != nil {
		return nil
	}
	root, _ = realPath(root)
	row, ok := relatedTable()[session]
	if !ok {
		return nil
	}
	if r, err := realPath(row.CWD); err != nil || r != root {
		return nil
	}
	return &row
}

func saveRelated(session, cwd string, folders []string) error {
	t := relatedTable()
	t[session] = relatedRow{CWD: cwd, Folders: folders, At: float64(time.Now().UnixMicro()) / 1e6}
	target := relatedPath()
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.%d.tmp", target, os.Getpid())
	data, err := json.MarshalIndent(t, "", " ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, target); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// RelatedFolders is the extra roots this thread may read.
func RelatedFolders(ctx context.Context) []string {
	row := relatedRowFor(ctx)
	if row == nil {
		return nil
	}
	out := []string{}
	for _, f := range row.Folders {
		if st, err := os.Stat(f); err == nil && st.IsDir() {
			out = append(out, f)
		}
	}
	return out
}

// ResolveRead is a path this thread may read: inside the project, or inside
// a related folder.
func ResolveRead(ctx context.Context, path string) (string, error) {
	root, err := WorkingDir(ctx)
	if err != nil {
		return "", err
	}
	root, _ = realPath(root)
	if path == "" {
		return root, nil
	}
	p := expandUser(path)
	candidate := p
	if !filepath.IsAbs(candidate) {
		candidate = filepath.Join(root, candidate)
	}
	real, err := realPath(candidate)
	if err != nil {
		return "", err
	}
	if isWithin(root, real) {
		return real, nil
	}
	for _, folder := range RelatedFolders(ctx) {
		if isWithin(folder, real) {
			return real, nil
		}
	}
	return "", &OutsideFolder{Msg: fmt.Sprintf("%q is outside the session directory %s and every related folder", path, root)}
}

// AddRelatedFolder lets this thread read one folder outside its project.
// Never writable, never a parent of the project.
func AddRelatedFolder(ctx context.Context, path, why string) map[string]any {
	raw := strings.TrimSpace(path)
	fail := func(msg string) map[string]any { return map[string]any{"ok": false, "error": msg} }
	session := ctxSession(ctx)
	if session == "" {
		return fail("no active session; cannot add a related folder")
	}
	if raw == "" {
		return fail("name the folder to add in `path`")
	}
	full, err := realPath(expandUser(raw))
	if err != nil {
		return fail(fmt.Sprintf("not a folder: %s", raw))
	}
	if st, err := os.Stat(full); err != nil || !st.IsDir() {
		return fail(fmt.Sprintf("not a folder: %s", raw))
	}
	root, err := WorkingDir(ctx)
	if err != nil {
		return fail(err.Error())
	}
	root, _ = realPath(root)
	switch {
	case full == root:
		return fail("that is the project folder itself, which is already readable; related folders are the places that are not")
	case isWithin(root, full):
		return fail(fmt.Sprintf("%s is inside the project folder, so it is already readable and needs no entry", raw))
	case isWithin(full, root):
		return fail(fmt.Sprintf("%s contains the project folder, so adding it would make everything under it readable. Name the folder you actually need", raw))
	}
	folders := RelatedFolders(ctx)
	for _, f := range folders {
		if f == full {
			return map[string]any{"ok": true, "path": full, "already": true, "folders": folders}
		}
	}
	if len(folders) >= RelatedMax {
		return fail(fmt.Sprintf("already %d related folders; drop one before adding another", RelatedMax))
	}
	folders = append(folders, full)
	if err := saveRelated(session, root, folders); err != nil {
		return fail(fmt.Sprintf("could not save related folders: %v", err))
	}
	logLine("related: +" + full)
	return map[string]any{"ok": true, "path": full, "why": truncateRunes(why, 200), "folders": folders, "read_only": true}
}

// DropRelatedFolder removes one related folder from this thread.
func DropRelatedFolder(ctx context.Context, path string) map[string]any {
	raw := strings.TrimSpace(path)
	if raw == "" {
		return map[string]any{"ok": false, "error": "name the folder to drop in `path`"}
	}
	full, err := realPath(expandUser(raw))
	if err != nil {
		full = expandUser(raw)
	}
	folders := RelatedFolders(ctx)
	found := false
	kept := []string{}
	for _, f := range folders {
		if f == full {
			found = true
			continue
		}
		kept = append(kept, f)
	}
	if !found {
		return map[string]any{"ok": false, "error": fmt.Sprintf("%s is not one of this thread's related folders", raw), "folders": folders}
	}
	root, err := WorkingDir(ctx)
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}
	}
	root, _ = realPath(root)
	if err := saveRelated(ctxSession(ctx), root, kept); err != nil {
		return map[string]any{"ok": false, "error": fmt.Sprintf("could not save related folders: %v", err)}
	}
	logLine("related: -" + full)
	return map[string]any{"ok": true, "path": full, "folders": kept}
}

// Related lists what this thread may read outside its project.
func Related(ctx context.Context) map[string]any {
	root, err := WorkingDir(ctx)
	if err != nil {
		return map[string]any{"ok": false, "error": err.Error()}
	}
	root, _ = realPath(root)
	return map[string]any{"ok": true, "project": root, "folders": RelatedFolders(ctx), "read_only": true, "max": RelatedMax}
}

// AllowGrants is what a fresh tunnel grant unlocks, or nothing. Fails
// closed: missing, unreadable, expired or other-folder grants grant nil.
func AllowGrants(ctx context.Context) map[string]bool {
	data, err := os.ReadFile(AllowPath())
	if err != nil {
		return nil
	}
	var g struct {
		CWD     string   `json:"cwd"`
		Expires float64  `json:"expires"`
		Allow   []string `json:"allow"`
	}
	if json.Unmarshal(data, &g) != nil {
		return nil
	}
	if g.Expires < float64(time.Now().UnixMicro())/1e6 {
		return nil
	}
	if strings.TrimSpace(g.CWD) == "" {
		return nil
	}
	named, err := realPath(g.CWD)
	if err != nil {
		return nil
	}
	root, err := WorkingDir(ctx)
	if err != nil {
		return nil
	}
	root, err = realPath(root)
	if err != nil {
		return nil
	}
	if named != root {
		return nil
	}
	out := map[string]bool{}
	for _, a := range g.Allow {
		out[a] = true
	}
	return out
}

// ---- which folder needs no click --------------------------------------------

// BuildFolders are the suffixes Jay named for builds (29 Nov 2026): inside
// one, a write or a Mac command needs no click; everything else does.
var BuildFolders = []string{"Projects/Games/zombie-city"}

func buildRoots(ctx context.Context) []string {
	base, err := WorkingDir(ctx)
	if err != nil {
		return nil
	}
	base, _ = realPath(base)
	roots := []string{}
	for _, rel := range BuildFolders {
		roots = append(roots, filepath.Join(base, rel))
		if strings.HasSuffix(base, string(filepath.Separator)+rel) {
			roots = append(roots, base)
		}
	}
	return roots
}

// InBuildFolder is true when the path is inside a named build folder.
func InBuildFolder(ctx context.Context, path string) bool {
	full, err := Resolve(ctx, path)
	if err != nil {
		return false
	}
	for _, root := range buildRoots(ctx) {
		if isWithin(root, full) {
			return true
		}
	}
	return false
}

func commandStaysHere(ctx context.Context, command string) bool {
	wd, err := WorkingDir(ctx)
	if err != nil || !InBuildFolder(ctx, wd) {
		return false
	}
	tok := tokenizeShell(command)
	if tok.unclosedQuote || tok.trailingEsc || tok.hasRedirect || tok.hasExpansion || len(tok.segments) == 0 {
		return false
	}
	for _, words := range tok.segments {
		for _, w := range words {
			for _, cand := range tokenPathCandidates(w) {
				if strings.HasPrefix(cand, "/") || strings.HasPrefix(cand, "~") || strings.Contains(cand, "..") {
					return false
				}
				if looksLikePath(cand) && !InBuildFolder(ctx, cand) {
					return false
				}
			}
		}
	}
	return true
}

// AutoOK is whether this call needs no click: a write inside a build
// folder, or a run_command that cannot name a path outside it. A box
// command always asks; a write anywhere else always asks.
func AutoOK(ctx context.Context, name, kind string, args map[string]any) bool {
	if kind == "edit" && (name == "write_file" || name == "edit_file") {
		p, _ := args["path"].(string)
		return p != "" && InBuildFolder(ctx, p)
	}
	if kind == "execute" && name == "run_command" {
		c, _ := args["command"].(string)
		return c != "" && commandStaysHere(ctx, c)
	}
	return false
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}

// Clip caps text at MaxText with a cut note, exactly as Python's clip.
func Clip(text string) string {
	r := []rune(text)
	if len(r) <= MaxText {
		return text
	}
	return string(r[:MaxText]) + fmt.Sprintf("\n\n[cut at %d characters of %d]", MaxText, len(r))
}

var secretName = regexp.MustCompile(`(?i)(KEY|TOKEN|SECRET|PASSW|PASSPHRASE|CREDENTIAL|AUTH|COOKIE|SESSION|BEARER)`)

var keepNames = map[string]bool{
	"PATH": true, "HOME": true, "LANG": true, "TERM": true, "TMPDIR": true,
	"SHELL": true, "USER": true, "LOGNAME": true, "PWD": true, "SHLVL": true,
	"TZ": true, "HOSTNAME": true, "MallocNanoZone": true, "XPC_FLAGS": true,
	"XPC_SERVICE_NAME": true,
}

// ChildEnv is the environment a command runs in: harmless names kept, live
// credentials and DIA_* dropped.
func ChildEnv() []string {
	env := []string{}
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		switch {
		case keepNames[name] || strings.HasPrefix(name, "LC_") || strings.HasPrefix(name, "XDG_"):
			env = append(env, kv)
		case secretName.MatchString(name) || strings.HasPrefix(name, "DIA_"):
			continue
		default:
			env = append(env, kv)
		}
	}
	return env
}

type shellTokens struct {
	segments      [][]string
	unclosedQuote bool
	trailingEsc   bool
	hasRedirect   bool
	hasExpansion  bool
}

// tokenizeShell splits a shell command into unquoted word segments while
// tracking syntax constructs that security gates must fail closed on.
func tokenizeShell(command string) shellTokens {
	var res shellTokens
	var cur strings.Builder
	var curSeg []string
	hasToken := false
	inSingle := false
	inDouble := false

	flushToken := func() {
		if hasToken {
			curSeg = append(curSeg, cur.String())
			cur.Reset()
			hasToken = false
		}
	}
	flushSeg := func() {
		flushToken()
		if len(curSeg) > 0 {
			res.segments = append(res.segments, curSeg)
			curSeg = nil
		}
	}

	runes := []rune(command)
	for i := 0; i < len(runes); i++ {
		r := runes[i]
		switch {
		case inSingle:
			if r == '\'' {
				inSingle = false
			} else {
				cur.WriteRune(r)
			}
		case inDouble:
			switch r {
			case '"':
				inDouble = false
			case '\\':
				if i+1 >= len(runes) {
					res.trailingEsc = true
				} else {
					next := runes[i+1]
					switch next {
					case '"', '\\', '$', '`':
						cur.WriteRune(next)
						i++
					case '\n':
						i++
					default:
						cur.WriteRune('\\')
					}
				}
			case '$', '`':
				res.hasExpansion = true
				cur.WriteRune(r)
			default:
				cur.WriteRune(r)
			}
		default:
			switch r {
			case '\'':
				inSingle = true
				hasToken = true
			case '"':
				inDouble = true
				hasToken = true
			case '\\':
				if i+1 >= len(runes) {
					res.trailingEsc = true
				} else {
					next := runes[i+1]
					i++
					if next != '\n' {
						cur.WriteRune(next)
						hasToken = true
					}
				}
			case '|', ';', '&', '\n':
				flushSeg()
			case '<', '>':
				res.hasRedirect = true
				flushToken()
			case '$', '`':
				res.hasExpansion = true
				cur.WriteRune(r)
				hasToken = true
			case ' ', '\t', '\r':
				flushToken()
			default:
				cur.WriteRune(r)
				hasToken = true
			}
		}
	}
	if inSingle || inDouble {
		res.unclosedQuote = true
	}
	flushSeg()
	return res
}

// tokenPathCandidates returns the token itself plus any flag-attached value
// (e.g. --file=/etc/passwd or -f/etc/passwd) that could carry a file path.
func tokenPathCandidates(word string) []string {
	cands := []string{word}
	if idx := strings.IndexByte(word, '='); idx >= 0 && idx+1 < len(word) {
		cands = append(cands, word[idx+1:])
	}
	if strings.HasPrefix(word, "-") && !strings.HasPrefix(word, "--") && len(word) > 2 {
		cands = append(cands, word[2:])
	}
	return cands
}

// Segments cuts a chained command into the pieces a shell would run.
func Segments(command string) [][]string {
	return tokenizeShell(command).segments
}

func baseVerb(words []string) (verb, next string) {
	if len(words) == 0 {
		return "", ""
	}
	verb = filepath.Base(words[0])
	if len(words) > 1 {
		next = words[1]
	}
	return verb, next
}

func looksLikePath(word string) bool {
	return strings.HasPrefix(word, "/") || strings.HasPrefix(word, "~") ||
		strings.Contains(word, "/") || word == "." || word == ".." || strings.HasPrefix(word, "../")
}

// ---- what a command is allowed to be ----------------------------------------

var safeVerbs = map[string]bool{
	"ls": true, "cat": true, "head": true, "tail": true, "wc": true, "grep": true,
	"rg": true, "find": true, "echo": true, "pwd": true, "date": true, "which": true,
	"file": true, "du": true, "df": true, "sort": true, "uniq": true, "cut": true,
	"tr": true, "jq": true, "tree": true, "stat": true, "basename": true,
	"dirname": true, "realpath": true, "diff": true, "comm": true, "nl": true,
}

var safeGit = map[string]bool{
	"status": true, "diff": true, "log": true, "show": true, "branch": true,
	"remote": true, "rev-parse": true, "ls-files": true, "blame": true,
	"describe": true, "shortlog": true, "config": true,
}

// Refused in every mode but dangerous, matched on the verb a chained piece
// actually runs.
var denyVerbs = map[string]bool{
	"rm": true, "rmdir": true, "mv": true, "truncate": true, "shred": true,
	"sudo": true, "su": true, "chmod": true, "chown": true, "chgrp": true,
	"mkfs": true, "dd": true, "fdisk": true, "diskutil": true, "shutdown": true,
	"reboot": true, "launchctl": true, "killall": true, "pkill": true,
	"kill": true, "brew": true, "security": true, "open": true, "osascript": true,
	"crontab": true, "at": true, "ssh": true, "scp": true, "rsync": true,
	"tee": true, "install": true,
}

var denyGit = map[string]bool{
	"push": true, "commit": true, "add": true, "merge": true, "rebase": true,
	"reset": true, "clean": true, "checkout": true, "switch": true, "stash": true,
	"tag": true, "config": true,
}

var denyPairs = map[[2]string]bool{
	{"pip", "install"}: true, {"pip3", "install"}: true, {"npm", "i"}: true,
	{"npm", "install"}: true, {"yarn", "add"}: true, {"cargo", "install"}: true,
	{"go", "install"}: true, {"gem", "install"}: true, {"defaults", "write"}: true,
	{"curl", "-o"}: true, {"curl", "-O"}: true,
}

// In safe mode a redirect or substitution is arbitrary execution. awk and
// sed are absent from safeVerbs on purpose: both can write/run.
var safeForbidden = []string{
	">", "<(", "$(", "`", "-delete", "-exec", "-execdir", "-ok", "| sh",
	"| bash", "| zsh", "xargs", "sed -i", "perl -i", "tee ",
	"-fprint", "-fls", "-fprintf", "--output",
}

// MacBuildVerbs run on a compute box, never this Mac (rule 23), in every
// mode including dangerous.
var macBuildVerbs = map[string]bool{
	"godot": true, "godot4": true, "flutter": true, "dart": true,
	"xcodebuild": true, "gradle": true, "gradlew": true, "pod": true,
	"swift": true, "clang": true, "gcc": true, "g++": true, "make": true,
	"cmake": true, "pytest": true, "javac": true, "tsc": true,
}

var macBuildPairs = map[[2]string]bool{
	{"cargo", "build"}: true, {"cargo", "test"}: true, {"cargo", "run"}: true,
	{"cargo", "check"}: true, {"bun", "install"}: true, {"bun", "add"}: true,
	{"bun", "run"}: true, {"bun", "test"}: true, {"bun", "build"}: true,
	{"npm", "install"}: true, {"npm", "i"}: true, {"npm", "test"}: true,
	{"npm", "run"}: true, {"npm", "ci"}: true, {"yarn", "install"}: true,
	{"yarn", "add"}: true, {"yarn", "build"}: true, {"pnpm", "install"}: true,
	{"go", "build"}: true, {"go", "test"}: true, {"pip", "install"}: true,
	{"pip3", "install"}: true,
}

// Boxes is the fixed list the one door to a compute box accepts.
var Boxes = []string{"mini-arm", "compute-mini", "agents"}

var boxAllow = map[string]bool{
	"ls": true, "cat": true, "head": true, "tail": true, "wc": true, "grep": true,
	"find": true, "ps": true, "df": true, "du": true, "uname": true, "nproc": true,
	"free": true, "uptime": true, "which": true, "pwd": true, "date": true,
	"echo": true, "cd": true, "test": true, "sleep": true, "mkdir": true,
	"cp": true, "tar": true, "unzip": true, "git": true, "godot": true,
	"godot4": true, "python3": true, "bun": true, "node": true,
}

// Gate is why this command may not run in this mode, or "" when it may.
func Gate(ctx context.Context, command string) string {
	if Mode == "dangerous" {
		return ""
	}
	tok := tokenizeShell(command)
	for _, words := range tok.segments {
		verb, nxt := baseVerb(words)
		if denyVerbs[verb] {
			return fmt.Sprintf("%q is refused in %s mode", verb, Mode)
		}
		if denyPairs[[2]string{verb, nxt}] {
			return fmt.Sprintf("%s %s is refused in %s mode", verb, nxt, Mode)
		}
		if verb == "git" && denyGit[nxt] {
			return fmt.Sprintf("'git %s' is refused in %s mode", nxt, Mode)
		}
	}
	if Mode != "safe" {
		return ""
	}
	if tok.unclosedQuote || tok.trailingEsc {
		return "unclosed quote or trailing escape is refused in safe mode"
	}
	if tok.hasRedirect {
		return "redirection is refused in safe mode: it reads or writes outside normal arguments"
	}
	if tok.hasExpansion {
		return "shell expansion is refused in safe mode: it can expand to arbitrary paths or commands"
	}
	for _, bad := range safeForbidden {
		if strings.Contains(command, bad) {
			return fmt.Sprintf("%q is refused in safe mode: it writes or runs something else", bad)
		}
	}
	for _, words := range tok.segments {
		verb, nxt := baseVerb(words)
		if verb == "git" {
			if !safeGit[nxt] {
				return fmt.Sprintf("'git %s' is not a read-only git command", nxt)
			}
		} else if !safeVerbs[verb] {
			return fmt.Sprintf("%q is not a read-only verb", verb)
		}
		for _, word := range words[1:] {
			for _, cand := range tokenPathCandidates(word) {
				if !looksLikePath(cand) {
					continue
				}
				if _, err := Resolve(ctx, cand); err != nil {
					if _, ok := err.(*OutsideFolder); ok {
						return fmt.Sprintf("%q is outside the session directory", cand)
					}
				}
			}
		}
	}
	return ""
}

// MacBuildWhy is why this command is compute, or "" when it is not.
func MacBuildWhy(command string) string {
	for _, words := range Segments(command) {
		verb, nxt := baseVerb(words)
		if macBuildVerbs[verb] {
			return verb
		}
		if macBuildPairs[[2]string{verb, nxt}] {
			return verb + " " + nxt
		}
	}
	return ""
}

// BoxGate is why this command may not run on a box, or "" when it may.
func BoxGate(command string) string {
	for _, bad := range []string{"$(", "`", ">", "<"} {
		if strings.Contains(command, bad) {
			return fmt.Sprintf("%q is not allowed in a box command; one verb per segment", bad)
		}
	}
	for _, words := range Segments(command) {
		verb, nxt := baseVerb(words)
		if denyVerbs[verb] {
			return fmt.Sprintf("%q is refused on a box too", verb)
		}
		if denyPairs[[2]string{verb, nxt}] {
			return fmt.Sprintf("%s %s is refused on a box too", verb, nxt)
		}
		if verb == "git" && denyGit[nxt] {
			return fmt.Sprintf("'git %s' is refused on a box too", nxt)
		}
		if !boxAllow[verb] {
			return fmt.Sprintf("%q is not one of the allowed box verbs", verb)
		}
	}
	return ""
}
