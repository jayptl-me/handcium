// Package bridge is the local half of the browser bridge: an HTTP server on
// 127.0.0.1:9777 between the extension's long-poll and local callers.
//
//	GET  /health          token required; names pollers, inflight and leases
//	GET  /cmd?ack=1       extension long-poll (token required)
//	POST /ack             extension confirms it started a handed-out command
//	POST /result          extension answers a command
//	POST /report          extension event note
//	POST /request         caller sends a command and blocks for its result
//	POST /scoped-v1/request  named, versioned command; scoped ACK pollers only
//	GET  /events          recent /report payloads (token required)
//
// Every command path requires the x-bridge-token header matching the
// .bridge-token file; no CORS headers are sent. One ticker goroutine owns
// the stale checks (unacked re-queue and the lease sweep); callers never
// spawn watchers of their own.
//
// Scope here isolates cooperating local MCP processes from accidental
// cross-tab actions. A shared-token client can supply another owner's label
// or act as the poller. Labels do not authenticate mutually untrusted clients.
package bridge

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jayptl-me/handcium/internal/bridgecommand"
	"github.com/jayptl-me/handcium/internal/envcompat"
	"github.com/jayptl-me/handcium/internal/lease"
	"github.com/jayptl-me/handcium/internal/sysutil"
)

const (
	Host              = "127.0.0.1"
	Port              = 9777
	Base              = "http://127.0.0.1:9777"
	QueueWait         = 25 * time.Second
	AckWait           = 3 * time.Second
	CallWait          = 90 * time.Second
	ResultTTL         = 120 * time.Second
	SweepEvery        = 30 * time.Second
	ReadHeaderTimeout = 5 * time.Second
	// WorkerGrace is how long a worker counts as connected after its last sign
	// of life. It covers the longest normal silence in extension/background.js:
	// a command still running after its caller timed out (45 s limit), and a
	// suspended worker waiting for its one-minute keepalive alarm.
	WorkerGrace = 75 * time.Second
	// IdleStop is how long the bridge stays up with no agent call, no open lease
	// and nothing queued. Polling browsers do not count.
	IdleStop = 15 * time.Minute
	// WakeWait is how long after a start a profile may still be on its way: a
	// suspended worker wakes on a one-minute alarm, then polls.
	WakeWait = 65 * time.Second
	// PollGap is the longest a live, idle worker goes without a poll parked: it
	// pauses 0.5 s after an empty poll and 1 s after a failed one.
	PollGap = 3 * time.Second
	// ForgetAfter is when a silent worker, or a cleanup nobody collected, is
	// dropped from memory.
	ForgetAfter = 5 * time.Minute
	// PinTTL is when an unused session-to-profile pin is dropped.
	PinTTL = 24 * time.Hour
	// DrainWait is how long a stopping bridge lets running commands finish.
	DrainWait = 10 * time.Second
)

// Config controls a Server. Zero durations take the constants above.
type Config struct {
	Token     string // else read from TokenPath (fails closed when empty)
	TokenPath string // else $HANDCIUM_BRIDGE_TOKEN_PATH (legacy $DIA_BRIDGE_TOKEN_PATH), else .bridge-token in the cwd
	Addr      string // listen address, default 127.0.0.1:9777
	BaseURL   string // client/already-serving base, default http://127.0.0.1:9777

	QueueWait  time.Duration
	AckWait    time.Duration
	CallWait   time.Duration
	ResultTTL  time.Duration
	SweepEvery time.Duration

	WorkerGrace time.Duration
	IdleStop    time.Duration
	WakeWait    time.Duration
	PollGap     time.Duration
	ForgetAfter time.Duration
	DrainWait   time.Duration

	Out        io.Writer // serve and event logs, default os.Stdout
	HTTPClient *http.Client
	Poster     func(path string, payload map[string]any, timeout time.Duration) map[string]any
	OnEvent    func(payload map[string]any)
}

type inflightEntry struct {
	conn        net.Conn
	at          time.Time
	scopedLease int64  // nonzero only for a versioned dispatch
	workerID    string // poller worker that took this command, "" for legacy
	profile     string // that poller's profile, "" when none
}

// pollerEntry is one worker as last heard from. Only routing metadata is kept:
// never tab URLs, titles or secrets.
type pollerEntry struct {
	workerID   string // "" for a legacy poller (no worker query param)
	profile    string
	lastPollAt time.Time
}

// targetRoute pins a queued scoped command to one worker/profile.
type targetRoute struct {
	workerID string // empty means only a poller without a worker id
	profile  string // empty means any profile of that worker
}

type unackedEntry struct {
	at    time.Time
	cmd   map[string]any
	lease int64
}

type connKey struct{}

// Server holds all bridge state for one instance.
type Server struct {
	cfg Config

	mu           sync.Mutex
	notify       chan struct{}
	queue        []map[string]any
	results      map[string]map[string]any
	resultAt     map[string]time.Time
	events       []map[string]any
	inflight     map[string]inflightEntry
	unacked      map[string]unackedEntry
	acked        map[string]bool
	leases       map[string]float64
	active       map[string]int
	expiring     map[string]string // owner -> automatic release command ID
	pollerConns  map[net.Conn]struct{}
	lastPollAt   time.Time
	lastPollSet  bool
	pollCount    int
	pollOpen     int
	refusedCount int
	refusedAt    time.Time
	refusedSet   bool
	leaseSeq     int64
	seenNonces   map[string]time.Time
	workers      map[string]*pollerEntry // workerID -> last heard from, parked or not
	agentPin     map[string]string       // agent -> workerID it was routed to
	routeByCID   map[string]*targetRoute // queued/inflight scoped command routing
	pinAt        map[string]time.Time    // agent -> last use of its pin
	expiringAt   map[string]time.Time    // owner -> when its automatic release was queued
	anonPollAt   time.Time               // last scoped poll that carried no worker id
	startedAt    time.Time               // when ServeContext began listening, zero in tests
	lastCallAt   time.Time               // last agent command, begun or finished
	calls        int                     // agent commands being answered now
	stopping     bool                    // take no new agent command
	giveUp       bool                    // answer waiting callers with what is known
	closing      bool                    // send pollers away

	tickOnce  sync.Once
	tickStop  chan struct{}
	tickDone  chan struct{}
	closeOnce sync.Once
}

const handciumModule = "github.com/jayptl-me/handcium"

var (
	osExecutable = os.Executable
	osGetwd      = os.Getwd
)

func resolvedExecutable() (string, error) {
	exe, err := osExecutable()
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	return exe, nil
}

func isHandciumGoMod(path string) bool {
	if filepath.Base(path) != "go.mod" {
		return false
	}
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return false
	}
	defer root.Close()
	data, err := root.ReadFile("go.mod")
	if err != nil {
		return false
	}
	for _, line := range strings.Split(string(data), "\n") {
		if i := strings.Index(line, "//"); i >= 0 {
			line = line[:i]
		}
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		if fields[0] == "module" {
			if len(fields) != 2 {
				return false
			}
			return strings.Trim(fields[1], "\"`") == handciumModule
		}
	}
	return false
}

func walkUpHandciumRoot(start string) (string, bool) {
	dir := start
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	for {
		modPath := filepath.Join(dir, "go.mod")
		if info, err := os.Stat(modPath); err == nil && !info.IsDir() {
			if isHandciumGoMod(modPath) {
				return dir, true
			}
			return "", false
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", false
		}
		dir = parent
	}
}

// DefaultTokenPath is where the token lives without an override: the
// checkout's .bridge-token, found by walking up from the executable's
// directory (then the cwd when inside a verified Handcium checkout),
// else .bridge-token next to the executable.
func DefaultTokenPath() string {
	// The same names in the same order as tabdriver.defaultTokenPath: a machine
	// that exports only HANDCIUM_TOKEN_FILE must not have the bridge fall back to
	// .bridge-token in the cwd while the tab driver finds the token.
	for _, suffix := range []string{"TOKEN_FILE", "BRIDGE_TOKEN_PATH"} {
		if p := envcompat.Get(suffix); p != "" {
			return p
		}
	}
	exe, exeErr := resolvedExecutable()
	if exeErr == nil {
		if found, ok := walkUpFor(filepath.Dir(exe), ".bridge-token"); ok {
			return found
		}
	}
	if cwd, err := osGetwd(); err == nil {
		if root, ok := walkUpHandciumRoot(cwd); ok {
			if found, ok := walkUpForWithin(cwd, root, ".bridge-token"); ok {
				return found
			}
		}
	}
	if exeErr == nil {
		return filepath.Join(filepath.Dir(exe), ".bridge-token")
	}
	return ".bridge-token"
}

// Config returns the resolved configuration.
func (s *Server) Config() Config { return s.cfg }

func walkUpFor(start, name string) (string, bool) {
	return walkUpForWithin(start, "", name)
}

func walkUpForWithin(start, stopAt, name string) (string, bool) {
	dir := start
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	if stopAt != "" {
		if abs, err := filepath.Abs(stopAt); err == nil {
			stopAt = abs
		}
	}
	for {
		cand := filepath.Join(dir, name)
		if info, err := os.Stat(cand); err == nil && !info.IsDir() {
			return cand, true
		}
		if stopAt != "" && dir == stopAt {
			return "", false
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", false
		}
		dir = parent
	}
}

// LoadToken reads and trims the token at path, failing closed when empty.
func LoadToken(path string) (string, error) {
	tok, err := bridgecommand.ReadTokenFile(path)
	if err != nil || tok == "" {
		return "", fmt.Errorf("bridge token missing or empty: %s "+
			"(create both copies with: handcium rotate-token --apply)", path)
	}
	return tok, nil
}

func resolveToken(cfg Config) (string, string, error) {
	if cfg.Token != "" {
		return cfg.Token, cfg.TokenPath, nil
	}
	path := cfg.TokenPath
	if path == "" {
		path = DefaultTokenPath()
	}
	tok, err := LoadToken(path)
	return tok, path, err
}

func (c Config) withDefaults() Config {
	// BRIDGE_PORT lets a second bridge (e.g. a parallel parity suite) own a
	// distinct port instead of no-opping against the first bridge on 9777 via
	// alreadyServing. Explicit Addr/BaseURL always win; an unset or invalid
	// value keeps the 9777 default.
	port := Port
	if v := envcompat.Get("BRIDGE_PORT"); v != "" {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n > 0 && n <= 65535 {
			port = n
		}
	}
	if c.Addr == "" {
		if v := strings.TrimSpace(envcompat.Get("BRIDGE_ADDR")); v != "" {
			c.Addr = v
		} else {
			c.Addr = Host + ":" + strconv.Itoa(port)
		}
	}
	if c.BaseURL == "" {
		addr := c.Addr
		if strings.HasPrefix(addr, ":") {
			addr = Host + addr
		}
		c.BaseURL = "http://" + addr
	}
	if c.QueueWait == 0 {
		c.QueueWait = QueueWait
	}
	if c.AckWait == 0 {
		c.AckWait = AckWait
	}
	if c.CallWait == 0 {
		c.CallWait = CallWait
	}
	if c.ResultTTL == 0 {
		c.ResultTTL = ResultTTL
	}
	if c.SweepEvery == 0 {
		c.SweepEvery = SweepEvery
	}
	if c.WorkerGrace == 0 {
		c.WorkerGrace = WorkerGrace
	}
	if c.IdleStop == 0 {
		c.IdleStop = IdleStop
	}
	if c.WakeWait == 0 {
		c.WakeWait = WakeWait
	}
	if c.PollGap == 0 {
		c.PollGap = PollGap
	}
	if c.ForgetAfter == 0 {
		c.ForgetAfter = ForgetAfter
	}
	if c.DrainWait == 0 {
		c.DrainWait = DrainWait
	}
	if c.Out == nil {
		c.Out = os.Stdout
	}
	return c
}

// New builds a Server, reading the bridge token (fail closed when missing).
func New(cfg Config) (*Server, error) {
	tok, path, err := resolveToken(cfg)
	if err != nil {
		return nil, err
	}
	cfg = cfg.withDefaults()
	cfg.Token = tok
	cfg.TokenPath = path
	return &Server{
		cfg:         cfg,
		notify:      make(chan struct{}),
		results:     map[string]map[string]any{},
		resultAt:    map[string]time.Time{},
		inflight:    map[string]inflightEntry{},
		unacked:     map[string]unackedEntry{},
		acked:       map[string]bool{},
		leases:      map[string]float64{},
		active:      map[string]int{},
		expiring:    map[string]string{},
		pollerConns: map[net.Conn]struct{}{},
		seenNonces:  map[string]time.Time{},
		workers:     map[string]*pollerEntry{},
		agentPin:    map[string]string{},
		routeByCID:  map[string]*targetRoute{},
		pinAt:       map[string]time.Time{},
		expiringAt:  map[string]time.Time{},
	}, nil
}

// ConnContext remembers each connection so a poll handler can tell a dead
// poller from a parked one and close stalled pollers.
func (s *Server) ConnContext(ctx context.Context, c net.Conn) context.Context {
	return context.WithValue(ctx, connKey{}, c)
}

func connFrom(r *http.Request) net.Conn {
	c, _ := r.Context().Value(connKey{}).(net.Conn)
	return c
}

// Handler is the bridge HTTP handler. It starts the one ticker goroutine.
func (s *Server) Handler() http.Handler {
	s.startTicker()
	return http.HandlerFunc(s.serveHTTP)
}

// HTTPServer is a ready http.Server with connection tracking and header timeout wired in.
func (s *Server) HTTPServer() *http.Server {
	return &http.Server{
		Addr:              s.cfg.Addr,
		Handler:           s.Handler(),
		ConnContext:       s.ConnContext,
		ReadHeaderTimeout: ReadHeaderTimeout,
	}
}

// Close stops the ticker goroutine.
func (s *Server) Close() {
	s.closeOnce.Do(func() {
		if s.tickStop != nil {
			close(s.tickStop)
			<-s.tickDone
		}
	})
}

func (s *Server) startTicker() {
	s.tickOnce.Do(func() {
		s.tickStop = make(chan struct{})
		s.tickDone = make(chan struct{})
		go s.tickLoop()
	})
}

// tickLoop is the single stale-check goroutine: unacked commands go back on
// the queue once AckWait passes, and quiet leases are swept on schedule.
func (s *Server) tickLoop() {
	defer close(s.tickDone)
	interval := 250 * time.Millisecond
	if half := s.cfg.AckWait / 2; half > 0 && half < interval {
		interval = half
	}
	if half := s.cfg.CallWait / 2; half > 0 && half < interval {
		interval = half
	}
	if interval < 10*time.Millisecond {
		interval = 10 * time.Millisecond
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	lastSweep := time.Now()
	for {
		select {
		case <-s.tickStop:
			return
		case now := <-ticker.C:
			conns, _ := s.requeueAll(now)
			dropConns(conns)
			s.expireStaleReleases(now)
			if s.cfg.SweepEvery > 0 && now.Sub(lastSweep) >= s.cfg.SweepEvery {
				lastSweep = now
				s.Sweep()
				s.forget(now)
			}
		}
	}
}

func (s *Server) broadcastLocked() {
	close(s.notify)
	s.notify = make(chan struct{})
}

func newID() string {
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Sprintf("%012x", time.Now().UnixNano()&0xffffffffffff)
	}
	return hex.EncodeToString(b[:])
}

// Enqueue queues cmd under a fresh id and returns the id. A caller-chosen
// id is always overwritten: it could match an old result or a live command.
func (s *Server) Enqueue(cmd map[string]any) string {
	return s.enqueueRouted(cmd, nil)
}

// enqueueRouted queues cmd with an optional worker route in the same critical
// section as the append, so a concurrent poll can never take it unrouted.
func (s *Server) enqueueRouted(cmd map[string]any, route *targetRoute) string {
	cid := newID()
	cmd["id"] = cid
	s.mu.Lock()
	s.queue = append(s.queue, cmd)
	if route != nil {
		s.routeByCID[cid] = route
	}
	s.broadcastLocked()
	s.mu.Unlock()
	return cid
}

// workersWithProfileLocked returns the distinct connected worker ids matching
// profile (case-insensitive); an empty profile matches every worker.
func (s *Server) workersWithProfileLocked(profile string) []string {
	var out []string
	for id, w := range s.workers {
		if s.workerConnectedLocked(id) && (profile == "" || strings.EqualFold(w.profile, profile)) {
			out = append(out, id)
		}
	}
	sort.Strings(out)
	return out
}

// workerConnectedLocked reports whether workerID was heard from within
// WorkerGrace or is running a command now. A worker polls only between
// commands, so a missing poll alone does not mean it is gone.
func (s *Server) workerConnectedLocked(workerID string) bool {
	w := s.workers[workerID]
	if w == nil {
		return false
	}
	if time.Since(w.lastPollAt) < s.cfg.WorkerGrace {
		return true
	}
	return s.runningLocked(workerID)
}

// runningLocked reports whether workerID has a command in hand.
func (s *Server) runningLocked(workerID string) bool {
	for _, e := range s.inflight {
		if e.workerID == workerID {
			return true
		}
	}
	return false
}

// answeringLocked reports whether workerID is polling or running a command
// now, as opposed to merely not yet given up on.
func (s *Server) answeringLocked(workerID string) bool {
	if w := s.workers[workerID]; w != nil && time.Since(w.lastPollAt) < s.cfg.PollGap {
		return true
	}
	return s.runningLocked(workerID)
}

// takeOverLocked hands a profile to its newest worker id. An extension whose
// storage was reset comes back under a new id; the old id has then missed its
// poll and will not return. Two ids that both still answer are left alone.
func (s *Server) takeOverLocked() {
	for id, w := range s.workers {
		if w.profile == "" || !s.answeringLocked(id) {
			continue
		}
		for old, o := range s.workers {
			if old == id || !strings.EqualFold(o.profile, w.profile) || s.answeringLocked(old) {
				continue
			}
			delete(s.workers, old)
			for agent, pinned := range s.agentPin {
				if pinned == old {
					s.agentPin[agent] = id
				}
			}
			for _, route := range s.routeByCID {
				if route.workerID == old {
					route.workerID = id
				}
			}
		}
	}
}

func (s *Server) pinLocked(agent, workerID string) {
	if lease.ValidOwner(agent) {
		s.agentPin[agent] = workerID
		s.pinAt[agent] = time.Now()
	}
}

func (s *Server) startingLocked() bool {
	return time.Since(s.startedAt) < s.cfg.WakeWait
}

const tryAgain = "Open a browser window in that profile, check the Handcium extension is on there, then try again"

// awaitTarget is resolveTargetLocked with patience. Just after a start a
// profile may still be on its way, and for a few seconds after its worker id
// changed two ids stand for one profile; both settle by themselves.
func (s *Server) awaitTarget(caller net.Conn, agent, worker, profile string, patience time.Duration) (*targetRoute, string, string) {
	began := time.Now()
	for {
		s.mu.Lock()
		s.takeOverLocked()
		route, code, msg := s.resolveTargetLocked(agent, worker, profile)
		wait := false
		switch code {
		case "ERR_TARGET_UNAVAILABLE":
			wait = s.startingLocked()
		case "ERR_TARGET_REQUIRED":
			wait = s.startingLocked() && len(s.workersWithProfileLocked("")) < 2
		case "ERR_TARGET_AMBIGUOUS":
			wait = time.Since(began) < s.cfg.PollGap+time.Second
		}
		if s.stopping {
			route, code, msg, wait = nil, codeStopping, stoppingText, false
		}
		s.mu.Unlock()
		if !wait || time.Since(began) >= patience {
			return route, code, msg
		}
		time.Sleep(100 * time.Millisecond)
		// Not the request context: connAlive on a reused poll connection cancels it.
		if !connAlive(caller) {
			return nil, "ERR_TARGET_UNAVAILABLE", "the caller left before its profile connected"
		}
	}
}

// resolveTargetLocked picks the route for a scoped command using the currently
// connected workers. It returns a refusal code/message when routing cannot be
// settled safely; callers must not dispatch in that case.
func (s *Server) resolveTargetLocked(agent, targetWorker, targetProfile string) (*targetRoute, string, string) {
	if targetWorker != "" {
		if !s.workerConnectedLocked(targetWorker) {
			return nil, "ERR_TARGET_UNAVAILABLE", "the named browser worker is not connected. " + tryAgain
		}
		if targetProfile != "" && !strings.EqualFold(s.workers[targetWorker].profile, targetProfile) {
			return nil, "ERR_TARGET_MISMATCH", "target worker is connected with a different profile"
		}
		s.pinLocked(agent, targetWorker)
		return &targetRoute{workerID: targetWorker, profile: targetProfile}, "", ""
	}
	if targetProfile != "" {
		matches := s.workersWithProfileLocked(targetProfile)
		if len(matches) == 0 {
			return nil, "ERR_TARGET_UNAVAILABLE", "the " + targetProfile + " browser profile is not connected. " + tryAgain
		}
		if pinned := s.agentPin[agent]; len(matches) > 1 && slices.Contains(matches, pinned) {
			matches = []string{pinned}
		}
		if len(matches) > 1 {
			return nil, "ERR_TARGET_AMBIGUOUS", "multiple connected workers match the requested profile; set targetWorker"
		}
		s.pinLocked(agent, matches[0])
		return &targetRoute{workerID: matches[0], profile: targetProfile}, "", ""
	}
	if lease.ValidOwner(agent) {
		if pinned := s.agentPin[agent]; pinned != "" {
			// Its tabs live in that profile: never move it to another silently.
			if !s.workerConnectedLocked(pinned) {
				return nil, "ERR_TARGET_UNAVAILABLE", "this session's browser profile is not connected. " + tryAgain
			}
			s.pinLocked(agent, pinned)
			return &targetRoute{workerID: pinned}, "", ""
		}
	}
	workers := s.workersWithProfileLocked("")
	if len(workers) > 1 {
		return nil, "ERR_TARGET_REQUIRED", "multiple browser workers are connected; set targetWorker or targetProfile"
	}
	if len(workers) == 1 {
		if s.startingLocked() {
			return nil, "ERR_TARGET_REQUIRED", "the bridge has just started and another browser profile may still be connecting. " +
				"Name the profile with HANDCIUM_TARGET_PROFILE, or try again in a minute"
		}
		s.pinLocked(agent, workers[0])
		return &targetRoute{workerID: workers[0]}, "", ""
	}
	if !s.anonPollAt.IsZero() && time.Since(s.anonPollAt) < s.cfg.WorkerGrace {
		return &targetRoute{}, "", "" // an older extension that sends no worker id
	}
	return nil, "ERR_TARGET_UNAVAILABLE", "no browser profile is connected. " +
		"Open the browser profile you want, check the Handcium extension is on there, then try again"
}

// routeAllowsPoller reports whether p may receive cmd under route. A legacy
// poller (empty workerID) never matches a routed command.
func routeAllowsPoller(route *targetRoute, p *pollerEntry) bool {
	if route == nil || p == nil {
		return route == nil
	}
	if p.workerID != route.workerID {
		return false
	}
	return route.profile == "" || strings.EqualFold(p.profile, route.profile)
}

func targetField(op map[string]any, key string) (string, string) {
	raw, present := op[key]
	if !present || raw == nil {
		return "", ""
	}
	str, ok := raw.(string)
	if !ok {
		return "", key + " must be a string"
	}
	return strings.TrimSpace(str), ""
}

// QueueSnapshot copies the queued commands, oldest first.
func (s *Server) QueueSnapshot() []map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]map[string]any, len(s.queue))
	copy(out, s.queue)
	return out
}

// TouchLease records that agent was heard from at time at (unix seconds
// when at is zero). An empty agent is not a lease.
func (s *Server) TouchLease(agent string, at time.Time) {
	if !lease.ValidOwner(agent) {
		return
	}
	ts := float64(at.UnixNano()) / 1e9
	if at.IsZero() {
		ts = float64(time.Now().UnixNano()) / 1e9
	}
	s.mu.Lock()
	bridgecommand.TouchLease(s.leases, agent, ts)
	s.mu.Unlock()
}

// LeasesSnapshot copies the lease book (agent to last-heard unix seconds).
func (s *Server) LeasesSnapshot() map[string]float64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]float64, len(s.leases))
	for k, v := range s.leases {
		out[k] = v
	}
	return out
}

// A resumed request may withdraw only its own idle release, never an explicit
// release. The same lock serializes withdrawal with dispatch and /ack.
func (s *Server) beginRequest(agent string) bool {
	if agent == "" {
		return true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if cid, pending := s.expiring[agent]; pending {
		if _, dispatched := s.inflight[cid]; dispatched {
			if _, waiting := s.unacked[cid]; !waiting {
				return false // already started, or a legacy poller without ACKs
			}
			delete(s.unacked, cid)
			delete(s.inflight, cid)
			delete(s.routeByCID, cid)
		} else {
			for i, cmd := range s.queue {
				if cmd["id"] == cid {
					s.queue = append(s.queue[:i], s.queue[i+1:]...)
					break
				}
			}
			delete(s.routeByCID, cid)
		}
		s.doneExpiringLocked(agent)
	}
	s.active[agent]++
	bridgecommand.TouchLease(s.leases, agent, float64(time.Now().UnixNano())/1e9)
	return true
}

func (s *Server) endRequest(agent string, released bool) {
	if agent == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.active[agent]--
	if s.active[agent] == 0 {
		delete(s.active, agent)
		if released {
			// A confirmed exit is not a fresh heartbeat. Never manufacture
			// another idle release for an owner that finished cleanup.
			delete(s.leases, agent)
			return
		}
		bridgecommand.TouchLease(s.leases, agent, float64(time.Now().UnixNano())/1e9)
	}
}

func cleanupComplete(kind string, result map[string]any) bool {
	fields := []string{"detached", "failedToDetach"}
	if kind == "release" {
		fields = append(fields, "closed", "failedToClose")
	}
	for _, key := range fields {
		ids, valid := result[key].([]any)
		if !valid || (strings.HasPrefix(key, "failed") && len(ids) != 0) {
			return false
		}
	}
	return true
}

func (s *Server) doneExpiringLocked(agent string) {
	delete(s.expiring, agent)
	delete(s.expiringAt, agent)
}

// queueReleaseLocked ends agent's lease and asks its own profile, and no
// other, to close its tabs.
func (s *Server) queueReleaseLocked(agent, why string) {
	delete(s.leases, agent)
	cid := newID()
	s.expiring[agent] = cid
	s.expiringAt[agent] = time.Now()
	cmd := lease.ScopedCommand(map[string]any{"type": "release", "agent": agent, "why": why})
	cmd["id"] = cid
	s.routeByCID[cid] = &targetRoute{workerID: s.agentPin[agent]}
	s.queue = append(s.queue, cmd)
}

// forget drops what nobody will come back for: workers silent for ForgetAfter,
// automatic releases uncollected for as long, and pins unused for PinTTL.
func (s *Server) forget(now time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, w := range s.workers {
		if now.Sub(w.lastPollAt) >= s.cfg.ForgetAfter && !s.runningLocked(id) {
			delete(s.workers, id)
		}
	}
	for agent, cid := range s.expiring {
		if now.Sub(s.expiringAt[agent]) < s.cfg.ForgetAfter {
			continue
		}
		for i, cmd := range s.queue {
			if cmd["id"] == cid {
				s.queue = append(s.queue[:i], s.queue[i+1:]...)
				delete(s.routeByCID, cid)
				s.doneExpiringLocked(agent)
				break
			}
		}
	}
	for agent, at := range s.pinAt {
		if _, open := s.leases[agent]; !open && s.expiring[agent] == "" && now.Sub(at) >= PinTTL {
			delete(s.agentPin, agent)
			delete(s.pinAt, agent)
		}
	}
}

// Keep the existing idle limit. A command awaiting its result is not idle.
// Queue the release in the same critical section as the expiry decision.
func (s *Server) Sweep() []string {
	now := float64(time.Now().UnixNano()) / 1e9
	s.mu.Lock()
	var gone []string
	for _, agent := range bridgecommand.ExpiredLeases(s.leases, now) {
		if s.active[agent] > 0 || s.expiring[agent] != "" {
			continue
		}
		gone = append(gone, agent)
		s.queueReleaseLocked(agent, "lease expired: no command from this server for 10 minutes")
	}
	if len(gone) > 0 {
		s.broadcastLocked()
	}
	s.mu.Unlock()
	if len(gone) > 0 {
		fmt.Fprintf(s.cfg.Out, "[sweep] queued %d idle releases\n", len(gone))
	}
	return gone
}

// requeueAll puts back every unacked command whose AckWait has passed.
// The returned connections belong to the dead pollers and must be closed
// after unlocking.
func (s *Server) requeueAll(now time.Time) ([]net.Conn, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var expired []string
	for cid, e := range s.unacked {
		if now.Sub(e.at) >= s.cfg.AckWait {
			expired = append(expired, cid)
		}
	}
	if len(expired) == 0 {
		return nil, false
	}
	sort.Slice(expired, func(i, j int) bool { return s.unacked[expired[i]].at.Before(s.unacked[expired[j]].at) })
	var conns []net.Conn
	front := make([]map[string]any, 0, len(expired))
	for _, cid := range expired {
		entry := s.unacked[cid]
		delete(s.unacked, cid)
		if dead, ok := s.inflight[cid]; ok {
			delete(s.inflight, cid)
			if dead.scopedLease == 0 {
				conns = append(conns, dead.conn)
			}
		}
		front = append(front, entry.cmd)
	}
	s.queue = append(front, s.queue...)
	s.broadcastLocked()
	return conns, true
}

// requeueOne is requeueAll for a single caller-waited command.
func (s *Server) requeueOne(cid string, now time.Time) (net.Conn, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.unacked[cid]
	if !ok || now.Sub(entry.at) < s.cfg.AckWait {
		return nil, false
	}
	delete(s.unacked, cid)
	var conn net.Conn
	if dead, ok := s.inflight[cid]; ok {
		delete(s.inflight, cid)
		if dead.scopedLease == 0 {
			conn = dead.conn
		}
	}
	s.queue = append([]map[string]any{entry.cmd}, s.queue...)
	s.broadcastLocked()
	return conn, true
}

// expireStaleReleases drops automatic idle-release leases whose ACKed
// command never received a /result within CallWait, so a lost result does
// not wedge the owner forever.
func (s *Server) expireStaleReleases(now time.Time) {
	if s.cfg.CallWait <= 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for agent, cid := range s.expiring {
		if !s.acked[cid] {
			continue
		}
		flight, live := s.inflight[cid]
		if live && now.Sub(flight.at) < s.cfg.CallWait {
			continue
		}
		delete(s.inflight, cid)
		delete(s.acked, cid)
		s.doneExpiringLocked(agent)
		delete(s.routeByCID, cid)
	}
}

func dropConns(conns []net.Conn) int {
	n := 0
	for _, c := range conns {
		if c == nil {
			continue
		}
		if err := c.Close(); err == nil {
			n++
		}
	}
	return n
}

// dropStalled closes the connection that swallowed cid, plus every waiting poller.
func (s *Server) dropStalled(cid string) int {
	s.mu.Lock()
	var conns []net.Conn
	if cid != "" {
		if dead, ok := s.inflight[cid]; ok {
			delete(s.inflight, cid)
			conns = append(conns, dead.conn)
		}
	}
	for c := range s.pollerConns {
		conns = append(conns, c)
	}
	s.pollerConns = map[net.Conn]struct{}{}
	s.mu.Unlock()
	return dropConns(conns)
}

// WaitResult blocks until cid's result arrives or timeout passes. On
// timeout the command is withdrawn when it never started, and the stalled
// pollers are dropped so the extension re-polls. Commands are never replayed.
func (s *Server) WaitResult(cid string, timeout time.Duration) map[string]any {
	return s.waitResult(cid, timeout, false)
}

func (s *Server) waitResult(cid string, timeout time.Duration, scoped bool) map[string]any {
	deadline := time.Now().Add(timeout)
	for {
		s.mu.Lock()
		if res, ok := s.results[cid]; ok {
			delete(s.results, cid)
			delete(s.resultAt, cid)
			s.mu.Unlock()
			return res
		}
		ch := s.notify
		left := time.Until(deadline)
		if s.giveUp {
			left = 0
		}
		s.mu.Unlock()

		conn, _ := s.requeueOne(cid, time.Now())
		if conn != nil {
			dropConns([]net.Conn{conn})
		}

		if left <= 0 {
			s.mu.Lock()
			if res, ok := s.results[cid]; ok {
				delete(s.results, cid)
				delete(s.resultAt, cid)
				s.mu.Unlock()
				return res
			}
			withdrawn := false
			for i, c := range s.queue {
				if asString(c["id"]) == cid {
					s.queue = append(s.queue[:i], s.queue[i+1:]...)
					withdrawn = true
					break
				}
			}
			started := s.acked[cid]
			delete(s.acked, cid)
			delete(s.routeByCID, cid)
			if _, ok := s.unacked[cid]; ok {
				delete(s.unacked, cid)
				withdrawn = true
			}
			if scoped {
				// A worker can be perfectly healthy but incompatible. Revoke
				// only this dispatch; leave unrelated long polls and ACKs alone.
				delete(s.inflight, cid)
			}
			s.mu.Unlock()
			dropped := 0
			if !scoped {
				dropped = s.dropStalled(cid)
			}
			return map[string]any{
				"ok":              false,
				"error":           "timeout waiting for extension",
				"dropped_pollers": dropped,
				"started":         started,
				"withdrawn":       withdrawn,
			}
		}
		wait := left
		if wait > 500*time.Millisecond {
			wait = 500 * time.Millisecond
		}
		select {
		case <-ch:
		case <-time.After(wait):
		}
	}
}

// connAlive reports whether the client is still there. A long-poll client
// sends nothing more until answered, so a zero-deadline read either times
// out (alive) or returns EOF (gone); a byte read here can only be a client
// that is already talking, which is alive by definition.
func connAlive(c net.Conn) bool {
	if c == nil {
		return true
	}
	// A deadline already in the past can report timeout before the poller
	// notices a FIN that has already arrived, so give the read a few ms:
	// a closed peer answers EOF at once, a live one times out.
	_ = c.SetReadDeadline(time.Now().Add(25 * time.Millisecond))
	var b [1]byte
	n, err := c.Read(b[:])
	_ = c.SetReadDeadline(time.Time{})
	if n > 0 {
		return true
	}
	if err != nil {
		if ne, ok := err.(net.Error); ok && ne.Timeout() {
			return true
		}
		return false
	}
	return true
}

func asString(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case json.Number:
		return t.String()
	default:
		return fmt.Sprint(t)
	}
}

func marshalJSON(v any) []byte {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return []byte("{}")
	}
	return bytes.TrimRight(buf.Bytes(), "\n")
}

func readJSONObject(r *http.Request) map[string]any {
	var m map[string]any
	if r.ContentLength == 0 {
		return map[string]any{}
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<22))
	dec.UseNumber()
	if err := dec.Decode(&m); err != nil || m == nil {
		return map[string]any{}
	}
	return m
}

func writeJSON(w http.ResponseWriter, code int, payload any) {
	body := marshalJSON(payload)
	w.Header().Set("content-type", "application/json")
	w.Header().Set("content-length", fmt.Sprint(len(body)))
	w.WriteHeader(code)
	_, _ = w.Write(body)
}

func (s *Server) authed(r *http.Request) bool {
	if got := r.Header.Get("x-bridge-token"); got != "" {
		return subtle.ConstantTimeCompare([]byte(got), []byte(s.cfg.Token)) == 1
	}
	return s.verifyHMACRequest(r)
}

func (s *Server) forbidden(w http.ResponseWriter) {
	writeJSON(w, http.StatusForbidden, map[string]any{
		"ok":    false,
		"error": bridgecommand.TokenRefusal("forbidden: missing or bad x-bridge-token"),
	})
}

func isValidPort(port string) bool {
	if port == "" {
		return false
	}
	n, err := strconv.Atoi(port)
	return err == nil && n >= 1 && n <= 65535
}

// isLoopbackHostHeader reports whether an HTTP Host header names only a
// loopback host (127.0.0.1, [::1], or localhost) with an optional valid port.
func isLoopbackHostHeader(raw string) bool {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return false
	}
	var host string
	if strings.HasPrefix(raw, "[") {
		if strings.HasSuffix(raw, "]") {
			host = raw[1 : len(raw)-1]
		} else {
			h, port, err := net.SplitHostPort(raw)
			if err != nil || !isValidPort(port) {
				return false
			}
			host = h
		}
	} else if strings.Contains(raw, ":") {
		h, port, err := net.SplitHostPort(raw)
		if err != nil || !isValidPort(port) {
			return false
		}
		host = h
	} else {
		host = raw
	}
	return bridgecommand.LoopbackHosts[strings.ToLower(host)]
}

// isAllowedOrigin allows requests with no Origin header (local CLI/Go clients)
// or a chrome-extension://<id> origin (the browser extension).
func isAllowedOrigin(origin string) bool {
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	return strings.EqualFold(u.Scheme, "chrome-extension") &&
		u.Host != "" &&
		(u.Path == "" || u.Path == "/") &&
		u.RawQuery == "" &&
		u.Fragment == ""
}

// serveHTTP mirrors the Python handler: GET health/events/cmd, POST
// ack/result/report/request, everything else 404, other methods 501 (which
// is also what refuses cross-origin preflights).
func (s *Server) serveHTTP(w http.ResponseWriter, r *http.Request) {
	if !isLoopbackHostHeader(r.Host) {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"ok":    false,
			"error": "forbidden: invalid Host header",
		})
		return
	}
	if !isAllowedOrigin(r.Header.Get("Origin")) {
		writeJSON(w, http.StatusForbidden, map[string]any{
			"ok":    false,
			"error": "forbidden: untrusted Origin header",
		})
		return
	}
	switch r.Method {
	case http.MethodGet:
		s.doGet(w, r)
	case http.MethodPost:
		s.doPost(w, r)
	default:
		w.WriteHeader(http.StatusNotImplemented)
	}
}

func (s *Server) doGet(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	if strings.HasPrefix(path, "/health") {
		if !s.authed(r) {
			s.forbidden(w)
			return
		}
		s.mu.Lock()
		if s.stopping {
			s.mu.Unlock()
			s.writeAuthedJSON(w, r, http.StatusServiceUnavailable, stoppingReply())
			return
		}
		now := time.Now()
		var age, rage, oldestAge, leasedAge any
		if s.lastPollSet {
			age = sysutil.Round1(now.Sub(s.lastPollAt).Seconds())
		}
		if s.refusedSet {
			rage = sysutil.Round1(now.Sub(s.refusedAt).Seconds())
		}
		var oldest *time.Time
		for _, e := range s.inflight {
			if oldest == nil || e.at.Before(*oldest) {
				t := e.at
				oldest = &t
			}
		}
		if oldest != nil {
			oldestAge = sysutil.Round1(now.Sub(*oldest).Seconds())
		}
		if len(s.leases) > 0 {
			min := math.Inf(1)
			for _, t := range s.leases {
				if t < min {
					min = t
				}
			}
			leasedAge = sysutil.Round1(float64(now.UnixNano())/1e9 - min)
		}
		lastPollUnix := 0.0
		if s.lastPollSet {
			lastPollUnix = float64(s.lastPollAt.UnixNano()) / 1e9
		}
		refusedUnix := 0.0
		if s.refusedSet {
			refusedUnix = float64(s.refusedAt.UnixNano()) / 1e9
		}
		workerIDs := s.workersWithProfileLocked("")
		inflightByWorker := map[string]int{}
		for _, e := range s.inflight {
			if e.workerID != "" {
				inflightByWorker[e.workerID]++
			}
		}
		workers := make([]map[string]any, 0, len(workerIDs))
		for _, id := range workerIDs {
			p := s.workers[id]
			workers = append(workers, map[string]any{
				"workerId":   id,
				"profile":    p.profile,
				"lastPollAt": float64(p.lastPollAt.UnixNano()) / 1e9,
				"inflight":   inflightByWorker[id],
			})
		}
		payload := map[string]any{
			"ok":                       true,
			"workers":                  workers,
			"queued":                   len(s.queue),
			"pollers":                  s.pollOpen,
			"polls":                    s.pollCount,
			"last_poll_seconds_ago":    age,
			"inflight":                 len(s.inflight),
			"inflight_oldest_seconds":  oldestAge,
			"leases":                   len(s.leases),
			"leased_oldest_seconds":    leasedAge,
			"refused_polls":            s.refusedCount,
			"last_refused_seconds_ago": rage,
			"refused_since_poll":       s.refusedSet && refusedUnix > lastPollUnix,
		}
		s.mu.Unlock()
		s.writeAuthedJSON(w, r, http.StatusOK, payload)
		return
	}
	if strings.HasPrefix(path, "/events") {
		if !s.authed(r) {
			s.forbidden(w)
			return
		}
		s.mu.Lock()
		ev := s.events
		if len(ev) > 50 {
			ev = ev[len(ev)-50:]
		}
		out := make([]map[string]any, len(ev))
		copy(out, ev)
		s.mu.Unlock()
		s.writeAuthedJSON(w, r, http.StatusOK, map[string]any{"events": out})
		return
	}
	if strings.HasPrefix(path, "/cmd") {
		s.doCmd(w, r)
		return
	}
	writeJSON(w, http.StatusNotFound, map[string]any{"error": "not found"})
}

// doCmd is the extension's long-poll: hand it one command, or 204 after
// QueueWait. A poller whose connection is gone never takes a command; a
// confirming poller (ack=1) must POST /ack before running what it took.
func (s *Server) doCmd(w http.ResponseWriter, r *http.Request) {
	if !s.authed(r) {
		// Only a request that carried an auth credential counts as the extension being
		// refused: a bare GET is not the extension, and nothing local may
		// fake the stale-token state /health reports.
		if r.Header.Get("x-bridge-token") != "" || r.Header.Get(HeaderBridgeSig) != "" {
			s.mu.Lock()
			s.refusedCount++
			s.refusedAt = time.Now()
			s.refusedSet = true
			s.mu.Unlock()
		}
		s.forbidden(w)
		return
	}
	conn := connFrom(r)
	query := r.URL.Query()
	workerParam := strings.TrimSpace(query.Get("worker"))
	profileParam := strings.TrimSpace(query.Get("profile"))
	s.mu.Lock()
	nowPoll := time.Now()
	s.lastPollAt = nowPoll
	s.lastPollSet = true
	s.pollCount++
	s.pollOpen++
	if conn != nil {
		s.pollerConns[conn] = struct{}{}
	}
	poll := &pollerEntry{workerID: workerParam, profile: profileParam, lastPollAt: nowPoll}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.pollOpen--
		if conn != nil {
			delete(s.pollerConns, conn)
		}
		s.mu.Unlock()
	}()

	deadline := time.Now().Add(s.cfg.QueueWait)
	acks := query.Get("ack") == "1"
	scopedPoll := r.URL.Path == "/cmd" && acks && len(query["ack"]) == 1 &&
		query.Get("scoped") == "1" && len(query["scoped"]) == 1
	for {
		s.mu.Lock()
		ch := s.notify
		if !connAlive(conn) {
			s.mu.Unlock()
			return // client gone: write nothing, take nothing
		}
		if poll.workerID != "" {
			poll.lastPollAt = time.Now()
			s.workers[poll.workerID] = poll
			s.takeOverLocked()
		} else if scopedPoll {
			s.anonPollAt = time.Now()
		}
		// A status reply from one worker says nothing about the next
		// poller. Never reveal even the body to an incompatible worker.
		// Skip rather than remove a scoped command on a legacy poll, and
		// skip a scoped command routed to a different worker/profile.
		next := -1
		for i, cand := range s.queue {
			typ, _ := cand["type"].(string)
			isScoped := typ == lease.ScopedProtocol
			if !scopedPoll && isScoped {
				continue
			}
			if isScoped {
				if route := s.routeByCID[asString(cand["id"])]; route != nil && !routeAllowsPoller(route, poll) {
					continue
				}
			}
			next = i
			break
		}
		if next >= 0 {
			cmd := s.queue[next]
			s.queue = append(s.queue[:next], s.queue[next+1:]...)
			cid := asString(cmd["id"])
			now := time.Now()
			flight := inflightEntry{conn: conn, at: now, workerID: poll.workerID, profile: poll.profile}
			out := cmd
			if acks {
				s.leaseSeq++
				if cmd["type"] == lease.ScopedProtocol {
					flight.scopedLease = s.leaseSeq
				}
				out = make(map[string]any, len(cmd)+1)
				for k, v := range cmd {
					out[k] = v
				}
				out["lease"] = s.leaseSeq
				stored := make(map[string]any, len(cmd))
				for k, v := range cmd {
					if k != "lease" {
						stored[k] = v
					}
				}
				s.unacked[cid] = unackedEntry{at: now, cmd: stored, lease: s.leaseSeq}
			}
			s.inflight[cid] = flight
			s.mu.Unlock()
			s.writeAuthedJSON(w, r, http.StatusOK, out)
			return
		}
		left := time.Until(deadline)
		if s.closing {
			left = 0
		}
		s.mu.Unlock()
		if left <= 0 {
			s.signResponseIfHMAC(w, r, nil)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		wait := left
		if wait > 500*time.Millisecond {
			wait = 500 * time.Millisecond
		}
		select {
		case <-ch:
		case <-time.After(wait):
		}
	}
}

func scopedFailure(reason string) map[string]any {
	return map[string]any{
		"ok": false, "scopedProtocol": lease.ScopedProtocol,
		"code": "ERR_SCOPED_CAPABILITY", "error": reason,
	}
}

// A result from a previous dispatch of the same command ID is not proof of
// this dispatch. Require the exact integer, not a rounded floating-point ID.
func scopedMatch(payload map[string]any, id string, sequence int64) bool {
	n, ok := payload["lease"].(json.Number)
	if !ok || payload["id"] != id || payload["scopedProtocol"] != lease.ScopedProtocol {
		return false
	}
	got, err := n.Int64()
	return err == nil && got == sequence
}

// An operation that could outlive its caller, target a scoped lease, or
// tear it down may never reach an unversioned worker. Check batches too.
func needsScopedWire(cmd map[string]any) bool {
	kind, _ := cmd["type"].(string)
	_, nested := cmd["command"]
	_, marker := cmd["scopedProtocol"]
	if nested || marker || strings.HasPrefix(kind, "handcium.scoped.") {
		return true
	}
	switch kind {
	case "release", "detach", "close_tab", "close_window", "tidy_windows":
		return true
	case "batch":
		children, _ := cmd["cmds"].([]any)
		for _, child := range children {
			step, _ := child.(map[string]any)
			if _, named := step["agent"]; named || needsScopedWire(step) {
				return true
			}
		}
	}
	return cmd["requireOwner"] == true
}

func matchPostRoute(path string) string {
	for _, p := range []string{"/ack", "/result", "/report", lease.ScopedPath, "/request"} {
		if strings.HasPrefix(path, p) {
			return p
		}
	}
	return ""
}

func (s *Server) doPost(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	route := matchPostRoute(path)
	if route == "" {
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "not found"})
		return
	}
	if !s.authed(r) {
		s.forbidden(w)
		return
	}
	payload := readJSONObject(r)

	if route == "/ack" {
		cid := asString(payload["id"])
		if cid == "" {
			s.writeAuthedJSON(w, r, http.StatusBadRequest, map[string]any{"ok": false, "error": "ack needs an id"})
			return
		}
		leaseID, hasLease := sysutil.AsFloat(payload["lease"])
		s.mu.Lock()
		entry, ok := s.unacked[cid]
		if !ok || !hasLease || float64(entry.lease) != leaseID {
			s.mu.Unlock()
			s.writeAuthedJSON(w, r, http.StatusConflict, map[string]any{"ok": false, "error": "lease is no longer live"})
			return
		}
		reply := map[string]any{"ok": true}
		if seq := s.inflight[cid].scopedLease; seq != 0 {
			if path != "/ack" || !scopedMatch(payload, cid, seq) {
				s.mu.Unlock()
				s.writeAuthedJSON(w, r, http.StatusConflict, scopedFailure("worker did not acknowledge scoped commands"))
				return
			}
			reply["id"], reply["lease"], reply["scopedProtocol"] = cid, entry.lease, lease.ScopedProtocol
		}
		delete(s.unacked, cid)
		s.acked[cid] = true
		s.mu.Unlock()
		s.writeAuthedJSON(w, r, http.StatusOK, reply)
		return
	}
	if route == "/result" {
		cid := asString(payload["id"])
		s.mu.Lock()
		// Ignore stale replies, including replies from a canceled or
		// requeued lease. A result cannot replace a required ACK.
		flight, live := s.inflight[cid]
		ok, validOK := payload["ok"].(bool)
		_, hasResult := payload["result"]
		why, _ := payload["error"].(string)
		validReceipt := validOK && ((ok && hasResult && payload["error"] == nil && payload["code"] == nil) ||
			(!ok && why != "" && !hasResult))
		if !live || (flight.scopedLease != 0 && (path != "/result" || !s.acked[cid] ||
			!validReceipt || !scopedMatch(payload, cid, flight.scopedLease))) {
			s.mu.Unlock()
			s.writeAuthedJSON(w, r, http.StatusConflict, map[string]any{"ok": false, "error": "no matching acknowledged command"})
			return
		}
		for agent, pending := range s.expiring {
			if pending == cid {
				s.doneExpiringLocked(agent)
				break
			}
		}
		delete(s.inflight, cid)
		delete(s.unacked, cid)
		delete(s.acked, cid)
		delete(s.routeByCID, cid)
		now := time.Now()
		if w := s.workers[flight.workerID]; w != nil {
			w.lastPollAt = now // finished its command, about to poll again
		}
		for old, t := range s.resultAt {
			if now.Sub(t) > s.cfg.ResultTTL {
				delete(s.resultAt, old)
				delete(s.results, old)
				delete(s.acked, old)
			}
		}
		if flight.scopedLease != 0 {
			// The bridge's own record of who ran it, never the worker's word.
			payload["profile"] = flight.profile
		}
		s.results[cid] = payload
		s.resultAt[cid] = now
		s.broadcastLocked()
		s.mu.Unlock()
		s.writeAuthedJSON(w, r, http.StatusOK, map[string]any{"ok": true})
		return
	}
	if route == "/report" {
		s.mu.Lock()
		s.events = append(s.events, payload)
		if len(s.events) > 50 {
			copy(s.events, s.events[len(s.events)-50:])
			for i := 50; i < len(s.events); i++ {
				s.events[i] = nil
			}
			s.events = s.events[:50]
		}
		s.mu.Unlock()
		if s.cfg.OnEvent != nil {
			s.cfg.OnEvent(payload)
		} else {
			text := truncate(string(marshalJSON(payload)), 200)
			fmt.Fprintf(s.cfg.Out, "[event] %s\n", text)
		}
		s.writeAuthedJSON(w, r, http.StatusOK, map[string]any{"ok": true})
		return
	}
	scoped := path == lease.ScopedPath
	if scoped || route == "/request" {
		if !s.beginCall() {
			s.writeAuthedJSON(w, r, http.StatusServiceUnavailable, stoppingReply())
			return
		}
		defer s.endCall()
		cmd, _ := payload["cmd"].(map[string]any)
		op := cmd
		if scoped {
			op, _ = cmd["command"].(map[string]any)
			owner, _ := op["agent"].(string)
			kind, _ := op["type"].(string)
			_, clientID := op["id"]
			_, clientLease := op["lease"]
			_, nested := op["command"]
			if len(cmd) != 2 || cmd["type"] != lease.ScopedProtocol || !lease.ValidOwner(owner) ||
				kind == "" || strings.HasPrefix(kind, "handcium.scoped.") || kind == "batch" || nested || clientID || clientLease {
				writeJSON(w, http.StatusBadRequest, scopedFailure("invalid scoped browser command or owner"))
				return
			}
		} else if needsScopedWire(cmd) {
			writeJSON(w, http.StatusConflict, scopedFailure("scoped browser command requires the versioned request route"))
			return
		} else if cmd == nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"ok": false, "error": "command required"})
			return
		}
		// Target fields are optional and preserved inside the scoped envelope.
		var targetWorker, targetProfile string
		if scoped {
			var errMsg string
			if targetWorker, errMsg = targetField(op, lease.TargetWorkerField); errMsg != "" {
				writeJSON(w, http.StatusBadRequest, scopedFailure(errMsg))
				return
			}
			if targetProfile, errMsg = targetField(op, lease.TargetProfileField); errMsg != "" {
				writeJSON(w, http.StatusBadRequest, scopedFailure(errMsg))
				return
			}
		}
		s.mu.Lock()
		inflightN := len(s.inflight)
		s.mu.Unlock()
		force, _ := op["force"].(bool)
		if refusal := bridgecommand.ReloadRefusal(op, inflightN, force); refusal != "" {
			s.writeAuthedJSON(w, r, http.StatusConflict, map[string]any{"ok": false, "error": refusal})
			return
		}
		timeout := s.cfg.CallWait
		if raw, present := payload["timeout"]; present {
			f, ok := sysutil.AsFloat(raw)
			if scoped && (!ok || f < 1e-9 || f > s.cfg.CallWait.Seconds()) {
				writeJSON(w, http.StatusBadRequest, scopedFailure("scoped timeout outside the bridge deadline"))
				return
			}
			if ok && f > 0 {
				timeout = time.Duration(f * float64(time.Second))
			}
		}
		agent, _ := op["agent"].(string)
		if !lease.ValidOwner(agent) {
			agent = ""
		}
		var route *targetRoute
		if scoped {
			// A caller that can wait for a waking profile says for how long;
			// any other gets its refusal within its own timeout.
			patience := timeout
			if f, ok := sysutil.AsFloat(payload["wake"]); ok && f > 0 && f <= WakeWait.Seconds() {
				patience = time.Duration(f * float64(time.Second))
			}
			var code, msg string
			route, code, msg = s.awaitTarget(connFrom(r), agent, targetWorker, targetProfile, patience)
			if code == codeStopping {
				s.writeAuthedJSON(w, r, http.StatusServiceUnavailable, stoppingReply())
				return
			}
			if code != "" {
				s.writeAuthedJSON(w, r, http.StatusConflict, map[string]any{
					"ok": false, "scopedProtocol": lease.ScopedProtocol,
					"code": code, "error": msg,
				})
				return
			}
		}
		if !s.beginRequest(agent) {
			refusal := map[string]any{"ok": false, "error": "session cleanup is already in progress"}
			if scoped {
				refusal["scopedProtocol"] = lease.ScopedProtocol
			}
			writeJSON(w, http.StatusConflict, refusal)
			return
		}
		released := false
		defer func() { s.endRequest(agent, released) }()
		cid := s.enqueueRouted(cmd, route)
		res := s.waitResult(cid, timeout, scoped)
		if scoped && op["type"] == "release" && res["scopedProtocol"] == lease.ScopedProtocol && res["ok"] == true {
			result, _ := res["result"].(map[string]any)
			released = cleanupComplete("release", result)
		}
		if scoped && res["scopedProtocol"] != lease.ScopedProtocol {
			// No compatible poller answered, or execution started but the
			// receipt was lost. The latter must not be replayed.
			if res["started"] == false && res["withdrawn"] == true {
				res = scopedFailure("no compatible worker acknowledged the scoped command before the deadline")
				res["started"], res["withdrawn"] = false, true
			} else {
				res = map[string]any{
					"ok": false, "scopedProtocol": lease.ScopedProtocol,
					"code": "ERR_SCOPED_UNCONFIRMED", "error": "scoped command outcome unconfirmed; do not replay",
					"started": true, "withdrawn": false,
				}
			}
		}
		if _, ok := res["id"]; !ok {
			res["id"] = cid
		}
		s.writeAuthedJSON(w, r, http.StatusOK, res)
		return
	}
	writeJSON(w, http.StatusNotFound, map[string]any{"error": "not found"})
}

func (s *Server) alreadyServing() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	res := bridgecommand.ProbeHealth(ctx, s.httpClient(), strings.TrimRight(s.cfg.BaseURL, "/")+"/health", s.cfg.Token)
	if res.Status != bridgecommand.HealthOK {
		return false
	}
	ok, _ := res.Data["ok"].(bool)
	return ok
}

const (
	codeStopping = "ERR_BRIDGE_STOPPING"
	stoppingText = "the browser bridge is stopping and did not take this command; try again in a few seconds"
)

func stoppingReply() map[string]any {
	return map[string]any{"ok": false, "scopedProtocol": lease.ScopedProtocol,
		"code": codeStopping, "error": stoppingText}
}

// beginCall counts one agent command in, or refuses it once the bridge is
// stopping. The same lock decides idleness, so no command slips in between.
func (s *Server) beginCall() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopping {
		return false
	}
	s.calls++
	s.lastCallAt = time.Now()
	return true
}

func (s *Server) endCall() {
	s.mu.Lock()
	s.calls--
	s.lastCallAt = time.Now()
	s.mu.Unlock()
}

// stopIfIdle begins the stop when no agent has called for IdleStop and nothing
// is open or queued. Polls and health checks do not count as use.
func (s *Server) stopIfIdle() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.calls > 0 || len(s.leases)+len(s.expiring)+len(s.queue)+len(s.inflight) > 0 ||
		time.Since(s.lastCallAt) < s.cfg.IdleStop {
		return false
	}
	s.stopping = true
	return true
}

func (s *Server) waitFor(limit time.Duration, done func() bool) {
	for end := time.Now().Add(limit); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		s.mu.Lock()
		ok := done()
		s.mu.Unlock()
		if ok {
			return
		}
	}
}

// drain takes no new command, lets running ones finish, tells the callers of
// the rest what is known, and hands every open session's tabs back.
func (s *Server) drain() {
	s.mu.Lock()
	s.stopping = true
	s.mu.Unlock()
	noCalls := func() bool { return s.calls == 0 }
	s.waitFor(s.cfg.DrainWait, noCalls)
	s.mu.Lock()
	s.giveUp = true
	s.broadcastLocked()
	s.mu.Unlock()
	s.waitFor(time.Second, noCalls)
	s.mu.Lock()
	for agent := range s.leases {
		if s.expiring[agent] == "" {
			s.queueReleaseLocked(agent, "the bridge is stopping")
		}
	}
	s.broadcastLocked()
	s.mu.Unlock()
	s.waitFor(s.cfg.DrainWait/2, func() bool {
		for _, cid := range s.expiring {
			heard, id := s.anonPollAt, ""
			if route := s.routeByCID[cid]; route != nil && route.workerID != "" {
				id = route.workerID
				if w := s.workers[id]; w != nil {
					heard = w.lastPollAt
				} else {
					heard = time.Time{}
				}
			}
			// A browser that is there polls again within a second or so.
			if _, taken := s.inflight[cid]; taken || s.runningLocked(id) || time.Since(heard) < 1500*time.Millisecond {
				return false
			}
		}
		return true
	})
	s.mu.Lock()
	s.closing = true
	s.broadcastLocked()
	s.mu.Unlock()
}

// Serve runs the bridge until killed or idle for IdleStop. A healthy bridge already on the port
// makes this a quiet no-op; a bind failure is reported, not panicked.
func (s *Server) Serve() error { return s.ServeContext(context.Background()) }

// ServeContext is Serve with cancellation: ctx done drains and stops it.
func (s *Server) ServeContext(ctx context.Context) error {
	s.startTicker()
	defer s.Close()
	if s.alreadyServing() {
		fmt.Fprintf(s.cfg.Out, "bridge already running on %s, nothing to do\n", s.cfg.BaseURL)
		return nil
	}
	ln, err := net.Listen("tcp", s.cfg.Addr)
	if err != nil {
		fmt.Fprintf(s.cfg.Out, "bridge could not bind %s: %v (is another copy running? check %s/health)\n",
			s.cfg.BaseURL, err, s.cfg.BaseURL)
		return err
	}
	fmt.Fprintf(s.cfg.Out, "bridge on %s  (extension must be loaded in the browser)\n", s.cfg.BaseURL)
	s.mu.Lock()
	s.startedAt = time.Now()
	s.lastCallAt = s.startedAt
	s.mu.Unlock()
	srv := s.HTTPServer()
	failed, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		tick := time.NewTicker(min(s.cfg.IdleStop/4, 5*time.Second))
		defer tick.Stop()
		for idle := false; !idle; {
			select {
			case <-failed:
				return
			case <-ctx.Done():
				idle = true
			case <-tick.C:
				idle = s.stopIfIdle()
			}
		}
		s.drain()
		last, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		if srv.Shutdown(last) != nil {
			_ = srv.Close()
		}
		fmt.Fprintf(s.cfg.Out, "bridge on %s stopped\n", s.cfg.BaseURL)
	}()
	err = srv.Serve(ln)
	if errors.Is(err, http.ErrServerClosed) {
		<-stopped
		return nil
	}
	close(failed)
	return err
}

// Serve is the cmd/handcium entry point: `bridge [serve|cmd|shot|eval ...]`.
// With no mode (or "serve") it runs the bridge server until ctx is done.
func Serve(ctx context.Context, args []string) error {
	mode := "serve"
	if len(args) > 0 {
		mode = args[0]
	}
	if mode == "serve" {
		srv, err := New(Config{})
		if err != nil {
			return err
		}
		return srv.ServeContext(ctx)
	}
	code := Main(append([]string{"bridge"}, args...), Config{}, os.Stdout, os.Stderr)
	if code == 0 {
		return nil
	}
	return fmt.Errorf("bridge %s exited with code %d", mode, code)
}

func (s *Server) httpClient() *http.Client {
	if s.cfg.HTTPClient != nil {
		return s.cfg.HTTPClient
	}
	return bridgecommand.Client()
}
