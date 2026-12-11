package plainenglish

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/jayptl-me/handcium/internal/bridgecommand"
)

// ModelAnswer is a model's pick, normalized to ref/role/name.
type ModelAnswer struct {
	Ref  string
	Role string
	Name string
}

// ModelFunc is the injected model callable (third rung only). Returning nil
// or panicking both mean "no answer", exactly as Python's wrapper does.
type ModelFunc func(intent string, candidates []Candidate) *ModelAnswer

func callModel(model ModelFunc, intent string, candidates []Candidate) (answer *ModelAnswer) {
	if model == nil {
		return nil
	}
	defer func() {
		if recover() != nil {
			answer = nil
		}
	}()
	return model(intent, candidates)
}

// ResolveOptions carries the ladder's knobs. NoCache inverts Python's
// use_cache=True default; Threshold/Margin zero means the defaults.
type ResolveOptions struct {
	Model     ModelFunc
	Threshold float64
	Margin    float64
	NoCache   bool
	Cache     *Cache
}

func (o ResolveOptions) cache() *Cache {
	if o.Cache != nil {
		return o.Cache
	}
	return DefaultCache()
}

func (o ResolveOptions) explainOptions() ExplainOptions {
	return ExplainOptions{Threshold: o.Threshold, Margin: o.Margin}
}

// Resolution is resolve's rung-tagged answer. Score is set only on "match".
type Resolution struct {
	OK         bool        `json:"ok"`
	Via        string      `json:"via"`
	Ref        string      `json:"ref"`
	Role       string      `json:"role"`
	Name       string      `json:"name"`
	Score      *float64    `json:"score,omitempty"`
	Why        []string    `json:"why,omitempty"`
	Alternates []string    `json:"alternates,omitempty"`
	Candidates []Candidate `json:"candidates"`
	Intent     string      `json:"intent"`
	Reason     string      `json:"reason,omitempty"`
}

// Resolve runs cache -> scorer -> model -> nothing and says which rung
// answered. A cache hit counts only while its ref is still live with the same
// name and role.
func Resolve(intent string, elements []Element, site string, opts ResolveOptions) (Resolution, error) {
	liveByRef := map[string]Element{}
	for _, e := range elements {
		if e.Ref != "" {
			liveByRef[e.Ref] = e
		}
	}

	if !opts.NoCache && len(liveByRef) > 0 {
		hit := opts.cache().Recall(site, intent)
		if hit != nil && hit.Ref != "" {
			if live, ok := liveByRef[hit.Ref]; ok &&
				live.Name == hit.Name &&
				strings.EqualFold(strings.TrimSpace(live.Role), strings.TrimSpace(hit.Role)) {
				return Resolution{
					OK: true, Via: "cache", Ref: live.Ref, Role: live.Role,
					Name: live.Name, Candidates: []Candidate{}, Intent: intent,
				}, nil
			}
		}
	}

	ranked, err := ExplainOpts(intent, elements, opts.explainOptions())
	if err != nil {
		return Resolution{}, err
	}
	if ranked.OK {
		top := ranked.Top
		return Resolution{
			OK: true, Via: "match", Ref: top.Ref, Role: top.Role,
			Name: top.Name, Score: &top.Score, Why: top.Why,
			Alternates: top.Alternates, Candidates: ranked.Candidates,
			Intent: intent,
		}, nil
	}

	if answer := callModel(opts.Model, intent, ranked.Candidates); answer != nil && answer.Ref != "" {
		return Resolution{
			OK: true, Via: "model", Ref: answer.Ref, Role: answer.Role,
			Name: answer.Name, Candidates: ranked.Candidates, Intent: intent,
		}, nil
	}

	return Resolution{
		OK: false, Via: "none", Reason: ranked.Reason,
		Candidates: ranked.Candidates, Intent: intent,
	}, nil
}

// modelPrompt mirrors Python's MODEL_PROMPT exactly.
const modelPrompt = "You pick one element from a web page for a plain-English instruction.\n" +
	"Reply with the number only, or the word none.\n\n" +
	"Instruction: %s\n\nElements:\n%s\n"

func promptFor(intent string, candidates []Candidate) string {
	lines := make([]string, len(candidates))
	for i, c := range candidates {
		role := c.Role
		if role == "" {
			role = "generic"
		}
		lines[i] = fmt.Sprintf("%d. role=%s name=%s", i+1, role, strings.TrimSpace(c.Name))
	}
	return fmt.Sprintf(modelPrompt, intent, strings.Join(lines, "\n"))
}

func fromText(text string, candidates []Candidate) *ModelAnswer {
	lowered := strings.ToLower(strings.TrimSpace(text))
	if lowered == "" || strings.Contains(lowered, "none") {
		return nil
	}
	match := digitRe.FindString(lowered)
	if match == "" {
		return nil
	}
	n, err := strconv.Atoi(match)
	if err != nil {
		return nil
	}
	index := n - 1
	if index < 0 || index >= len(candidates) {
		return nil
	}
	chosen := candidates[index]
	return &ModelAnswer{Ref: chosen.Ref, Role: chosen.Role, Name: chosen.Name}
}

// ModelClient is the only place that could touch a model network, and never
// in tests unless injected. Configured from PLAINENGLISH_BASE_URL,
// PLAINENGLISH_API_KEY and PLAINENGLISH_MODEL. The key is never logged,
// echoed, or put in an error message.
type ModelClient struct {
	Model   string
	Timeout time.Duration

	baseURL string
	apiKey  string
	client  *http.Client
}

var modelEnvNames = []string{"PLAINENGLISH_BASE_URL", "PLAINENGLISH_API_KEY", "PLAINENGLISH_MODEL"}

// NewModelClient mirrors Python's constructor: empty arguments fall back to
// the environment, and missing values name themselves in the error.
func NewModelClient(baseURL, apiKey, model string, timeoutSeconds float64) (*ModelClient, error) {
	resolved := []string{
		orEnv(baseURL, "PLAINENGLISH_BASE_URL"),
		orEnv(apiKey, "PLAINENGLISH_API_KEY"),
		orEnv(model, "PLAINENGLISH_MODEL"),
	}
	var missing []string
	for i, name := range modelEnvNames {
		if resolved[i] == "" {
			missing = append(missing, name)
		}
	}
	if len(missing) > 0 {
		return nil, PlainEnglishError("no model configured: set " + strings.Join(missing, ", "))
	}
	timeout := 20 * time.Second
	if timeoutSeconds > 0 {
		timeout = time.Duration(timeoutSeconds * float64(time.Second))
	}
	return &ModelClient{
		Model: resolved[2], Timeout: timeout,
		baseURL: resolved[0], apiKey: resolved[1],
		client: bridgecommand.Client(),
	}, nil
}

func orEnv(v, name string) string {
	if v != "" {
		return v
	}
	return os.Getenv(name)
}

// Configured reports whether all three environment variables are set.
func Configured() bool {
	for _, name := range modelEnvNames {
		if os.Getenv(name) == "" {
			return false
		}
	}
	return true
}

func (c *ModelClient) String() string {
	return fmt.Sprintf("ModelClient(base_url=%q, model=%q, key=***)", c.baseURL, c.Model)
}

// Prompt lists the candidates the model must number.
func (c *ModelClient) Prompt(intent string, candidates []Candidate) string {
	return promptFor(intent, candidates)
}

// ModelFunc returns the callable form for ResolveOptions.Model. HTTP
// failures become nil (rung "none"), never a crash, as in Python's wrapper.
func (c *ModelClient) ModelFunc() ModelFunc {
	return func(intent string, candidates []Candidate) *ModelAnswer {
		return c.Call(intent, candidates)
	}
}

// Call makes one OpenAI-compatible /chat/completions request.
func (c *ModelClient) Call(intent string, candidates []Candidate) *ModelAnswer {
	if len(candidates) == 0 {
		return nil
	}
	body := map[string]any{
		"model": c.Model,
		"messages": []map[string]any{
			{"role": "system", "content": "Reply with one number, or the word none."},
			{"role": "user", "content": c.Prompt(intent, candidates)},
		},
		"temperature": 0,
		"max_tokens":  8,
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return nil
	}
	url := strings.TrimRight(c.baseURL, "/") + "/chat/completions"
	// This request carries a model key, so the no-proxy client is load-bearing.
	req, err := http.NewRequest("POST", url, bytes.NewReader(raw))
	if err != nil {
		return nil
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	client := *c.client
	client.Timeout = c.Timeout
	resp, err := client.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	payloadRaw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 400 {
		return nil
	}
	var payload struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(payloadRaw, &payload); err != nil {
		return nil
	}
	if len(payload.Choices) == 0 {
		return nil
	}
	return fromText(payload.Choices[0].Message.Content, candidates)
}

// BridgeFunc posts one command and returns the bridge reply dict. Tests
// inject fakes; production uses BridgeCall.
type BridgeFunc func(cmd map[string]any) map[string]any

// BRIDGE is the local bridge base URL. A var so tests can point it at a
// fake, mirroring the Python module attribute.
var BRIDGE = "http://127.0.0.1:9777"

// TokenPath is the bridge token file. A var for tests, as in Python.
var TokenPath = defaultTokenPath()

func defaultTokenPath() string {
	if exe, err := os.Executable(); err == nil {
		return filepath.Join(filepath.Dir(exe), ".bridge-token")
	}
	return ".bridge-token"
}

// BridgeCall POSTs one command to the local bridge and returns its reply.
// Token problems and transport failures come back as {ok:false,error:...},
// never as Go errors, exactly as Python's bridge_call does.
func BridgeCall(cmd map[string]any, timeoutSeconds float64) map[string]any {
	if timeoutSeconds <= 0 {
		timeoutSeconds = 60
	}
	rawToken, err := os.ReadFile(TokenPath)
	if err != nil {
		return map[string]any{"ok": false, "error": fmt.Sprintf("bridge token file missing: %s", TokenPath)}
	}
	token := strings.TrimSpace(string(rawToken))
	if token == "" {
		return map[string]any{"ok": false, "error": "bridge token file empty"}
	}
	body, err := json.Marshal(map[string]any{"cmd": cmd, "timeout": timeoutSeconds})
	if err != nil {
		return map[string]any{"ok": false, "error": fmt.Sprintf("bridge unreachable (%s)", errTypeName(err))}
	}
	// The request carries x-bridge-token, so no proxy may see it.
	req, err := bridgecommand.NewRequestWithToken("POST", BRIDGE+"/request", bytes.NewReader(body), token)
	if err != nil {
		return map[string]any{"ok": false, "error": fmt.Sprintf("bridge unreachable (%s)", errTypeName(err))}
	}
	client := bridgecommand.Client()
	client.Timeout = time.Duration((timeoutSeconds + 10) * float64(time.Second))
	resp, err := client.Do(req)
	if err != nil {
		return map[string]any{"ok": false, "error": fmt.Sprintf("bridge unreachable (%s)", errTypeName(err))}
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 400 {
		return map[string]any{"ok": false, "error": "bridge unreachable (HTTPError)"}
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return map[string]any{"ok": false, "error": fmt.Sprintf("bridge unreachable (%s)", errTypeName(err))}
	}
	if out == nil {
		out = map[string]any{}
	}
	return out
}

func defaultBridge(cmd map[string]any) map[string]any { return BridgeCall(cmd, 60) }

func errTypeName(err error) string {
	return strings.TrimPrefix(fmt.Sprintf("%T", err), "*")
}

func resultOf(reply map[string]any) map[string]any {
	if reply == nil || !truthyValue(reply["ok"]) {
		return map[string]any{}
	}
	if result, ok := reply["result"].(map[string]any); ok && result != nil {
		return result
	}
	return map[string]any{}
}

func truthyValue(v any) bool {
	switch t := v.(type) {
	case nil:
		return false
	case bool:
		return t
	case string:
		return t != ""
	case float64:
		return t != 0
	case int:
		return t != 0
	}
	return true
}

func elementsOf(reply map[string]any) []Element {
	raw, ok := resultOf(reply)["elements"].([]any)
	if !ok {
		return []Element{}
	}
	out := []Element{}
	for _, item := range raw {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		out = append(out, Element{
			Ref: stringValue(m["ref"]), Role: stringValue(m["role"]),
			Name: stringValue(m["name"]),
		})
	}
	return out
}

func stringValue(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	}
	return fmt.Sprint(v)
}

func currentSite(bridge BridgeFunc) string {
	reply := bridge(map[string]any{"type": "eval", "expression": "location.href"})
	value := resultOf(reply)["value"]
	if s, ok := value.(string); ok {
		return SiteKey(s)
	}
	return ""
}

func pageURL(bridge BridgeFunc) (url *string) {
	defer func() {
		if recover() != nil {
			url = nil
		}
	}()
	reply := bridge(map[string]any{"type": "eval", "expression": "location.href"})
	if reply == nil {
		return nil
	}
	value := resultOf(reply)["value"]
	if s, ok := value.(string); ok {
		return &s
	}
	return nil
}

// EvaluateFunc evaluates one JS expression and returns its raw value
// (a JSON string or an object), as Python's injected evaluate does.
type EvaluateFunc func(expression string) (any, error)

// Field is one observe() field: a CSS selector, optionally an attribute.
// Nil Attr reads trimmed innerText. Order is preserved for the result.
type Field struct {
	Name     string
	Selector string
	Attr     *string
}

// ObserveResult mirrors observe's dicts.
type ObserveResult struct {
	OK     bool           `json:"ok"`
	URL    string         `json:"url"`
	Site   string         `json:"site,omitempty"`
	Data   map[string]any `json:"data"`
	Fields []string       `json:"fields,omitempty"`
	Error  string         `json:"error,omitempty"`
	Raw    any            `json:"raw,omitempty"`
}

func jsonString(s *string) string {
	if s == nil {
		return "null"
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(*s)
	return strings.TrimRight(buf.String(), "\n")
}

// Observe reads named fields off the open page in one JS evaluation.
// Bad field specs are Go errors; eval/parse failures are result errors.
func Observe(rawURL string, fields []Field, evaluate EvaluateFunc) (ObserveResult, error) {
	if len(fields) == 0 {
		return ObserveResult{}, PlainEnglishError("observe needs a non-empty fields mapping")
	}
	for _, f := range fields {
		if f.Selector == "" {
			return ObserveResult{}, PlainEnglishError(
				fmt.Sprintf("field %s needs a selector string or {'selector': ...}", pyRepr(f.Name)))
		}
	}
	if evaluate == nil {
		evaluate = func(expression string) (any, error) {
			reply := BridgeCall(map[string]any{"type": "eval", "expression": expression}, 60)
			return resultOf(reply)["value"], nil
		}
	}

	var expr strings.Builder
	expr.WriteString("(() => {const out = {};const g = (s, a) => {" +
		"const el = document.querySelector(s);if (!el) return null;" +
		"return a ? el.getAttribute(a) : (el.innerText || el.textContent || '').trim();};")
	for _, f := range fields {
		expr.WriteString(fmt.Sprintf("out[%s] = g(%s, %s);",
			jsonString(&f.Name), jsonString(&f.Selector), jsonString(f.Attr)))
	}
	expr.WriteString("return JSON.stringify(out);})()")

	raw, err := evaluate(expr.String())
	if err != nil {
		return ObserveResult{
			OK: false, URL: rawURL, Data: map[string]any{},
			Error: fmt.Sprintf("eval failed (%s)", errTypeName(err)),
		}, nil
	}

	var data map[string]any
	switch v := raw.(type) {
	case string:
		var parsed any
		if json.Unmarshal([]byte(v), &parsed) == nil {
			if m, ok := parsed.(map[string]any); ok {
				data = m
			}
		}
	case map[string]any:
		data = v
	}
	if data == nil {
		return ObserveResult{
			OK: false, URL: rawURL, Error: "page returned no JSON object", Raw: raw,
		}, nil
	}
	names := make([]string, len(fields))
	for i, f := range fields {
		names[i] = f.Name
	}
	return ObserveResult{
		OK: true, URL: rawURL, Site: SiteKey(rawURL), Data: data, Fields: names,
	}, nil
}

var actHows = map[string]bool{
	"click": true, "dblclick": true, "rightclick": true, "hover": true,
	"focus": true, "scroll": true, "select": true, "check": true,
	"uncheck": true,
}

// RunOptions carries run's injected collaborators. Nil Bridge means the real
// local bridge; nil Cache means the default cache (unless NoCache).
type RunOptions struct {
	Site         string
	Bridge       BridgeFunc
	Model        ModelFunc
	NoCache      bool
	Cache        *Cache
	AllowOutward string
}

// RunResult mirrors run's dict. Ref/Role/Name are "" when unresolved.
type RunResult struct {
	OK             bool        `json:"ok"`
	Via            string      `json:"via"`
	Ref            string      `json:"ref,omitempty"`
	Role           string      `json:"role,omitempty"`
	Name           string      `json:"name,omitempty"`
	Acted          bool        `json:"acted"`
	Action         string      `json:"action"`
	Value          *string     `json:"value"`
	Site           string      `json:"site,omitempty"`
	Reason         string      `json:"reason,omitempty"`
	Message        string      `json:"message,omitempty"`
	OutwardHits    []string    `json:"outward_hits,omitempty"`
	Refused        bool        `json:"refused,omitempty"`
	OutwardAllowed string      `json:"outward_allowed,omitempty"`
	Intent         string      `json:"intent,omitempty"`
	TargetName     *string     `json:"target_name"`
	Candidates     []Candidate `json:"candidates,omitempty"`
	Error          string      `json:"error,omitempty"`
	Verified       string      `json:"verified,omitempty"`
	Note           string      `json:"note,omitempty"`
}

func valueOr(p *string) string {
	if p == nil {
		return ""
	}
	return *p
}

func replyError(reply map[string]any) string {
	if reply != nil {
		if v, present := reply["error"]; present && v != nil {
			return stringValue(v)
		}
	}
	return "bridge rejected the action"
}

func applyGuard(out *RunResult, g GuardResult) {
	out.OK = g.OK
	out.Reason = g.Reason
	out.Message = g.Message
	out.OutwardHits = g.OutwardHits
	out.Refused = g.Refused
	out.Intent = g.Intent
	out.TargetName = g.TargetName
	if g.Action != "" {
		out.Action = g.Action
	}
}

// Run is snapshot -> resolve -> act/fill/type -> remember. action is one of
// the bridge act verbs or "fill"/"type" ("" means "click"). value overrides
// whatever was parsed (nil means use the parsed value). Unknown actions
// error only once a ref resolved, as in Python.
func Run(intent, action string, value *string, opts RunOptions) (RunResult, error) {
	if action == "" {
		action = "click"
	}
	// The guard runs before any snapshot: a refusal costs no page work.
	early := Guard(intent, GuardOptions{Action: action, AllowOutward: opts.AllowOutward})
	if !early.OK {
		out := RunResult{Via: "guard", Acted: false, Action: action, Value: value}
		applyGuard(&out, early)
		out.OK = false
		return out, nil
	}

	bridge := opts.Bridge
	if bridge == nil {
		bridge = defaultBridge
	}
	site := ""
	if opts.Site != "" {
		site = SiteKey(opts.Site)
	} else {
		site = currentSite(bridge)
	}
	parsed, err := Parse(intent)
	if err != nil {
		return RunResult{}, err
	}
	if value == nil {
		value = parsed.Value
	}

	outcome := RunResult{
		OK: false, Via: "none", Acted: false, Action: action,
		Value: value, Site: site,
	}
	var resolved Resolution
	var elements []Element

	// First pass at 400, one retry at 1500 when nothing cleared the bar.
	for _, maxElements := range []int{400, 1500} {
		elements = elementsOf(bridge(map[string]any{"type": "snapshot", "max": maxElements}))
		resolved, err = Resolve(intent, elements, site, ResolveOptions{
			Model: opts.Model, NoCache: opts.NoCache, Cache: opts.Cache,
		})
		if err != nil {
			return RunResult{}, err
		}
		if resolved.OK {
			break
		}
	}

	outcome.OK = resolved.OK
	outcome.Via = resolved.Via
	if outcome.Via == "" {
		outcome.Via = "none"
	}
	outcome.Ref = resolved.Ref
	outcome.Role = resolved.Role
	outcome.Name = resolved.Name
	if !resolved.OK || resolved.Ref == "" {
		reason := resolved.Reason
		if reason == "" {
			reason = "not resolved"
		}
		outcome.Reason = reason
		outcome.Candidates = resolved.Candidates
		return outcome, nil
	}
	ref := resolved.Ref

	// Second gate: the control's own name ("click it" on a Like button).
	named := Guard(intent, GuardOptions{
		Action: action, TargetName: resolved.Name, AllowOutward: opts.AllowOutward,
	})
	if !named.OK {
		applyGuard(&outcome, named)
		outcome.Ref = ref
		outcome.Role = resolved.Role
		outcome.Name = resolved.Name
		return outcome, nil
	}
	if named.OutwardAllowed != "" {
		outcome.OutwardAllowed = named.OutwardAllowed
	}

	refs := []string{ref}
	for _, r := range resolved.Alternates {
		if r != "" && r != ref {
			refs = append(refs, r)
		}
	}
	beforeURL := pageURL(bridge)
	var reply map[string]any
	for _, tryRef := range refs {
		switch {
		case actHows[action]:
			actCmd := map[string]any{"type": "act", "how": action, "ref": tryRef}
			if value != nil {
				actCmd["value"] = *value
				actCmd["label"] = *value
			}
			reply = bridge(actCmd)
		case action == "fill":
			reply = bridge(map[string]any{"type": "fill", "ref": tryRef, "value": valueOr(value)})
		case action == "type":
			focus := bridge(map[string]any{"type": "act", "how": "focus", "ref": tryRef})
			if !truthyValue(focus["ok"]) {
				reply = focus
			} else {
				reply = bridge(map[string]any{"type": "type", "text": valueOr(value), "wpm": 53})
			}
		default:
			return RunResult{}, PlainEnglishError(fmt.Sprintf("unknown action %s", pyRepr(action)))
		}
		if truthyValue(reply["ok"]) {
			outcome.Ref = tryRef
			break
		}
	}

	acted := truthyValue(reply["ok"])
	if !acted {
		// A click that navigates can lose its reply; a moved page proves
		// the act, and retrying would click twice.
		afterURL := pageURL(bridge)
		if beforeURL != nil && afterURL != nil && *afterURL != *beforeURL {
			acted = true
			outcome.Verified = "url changed"
			outcome.Note = fmt.Sprintf("the reply was lost in a page change; the URL moved from %s to %s, so the action took effect and was not retried",
				*beforeURL, *afterURL)
		}
	}
	outcome.Acted = acted
	if !acted {
		outcome.OK = false
		outcome.Error = replyError(reply)
		return outcome, nil
	}

	if !opts.NoCache && site != "" {
		// A cache we cannot write must never fail the action.
		_ = opts.cache().Remember(site, intent, ref, resolved.Role, resolved.Name)
	}
	return outcome, nil
}

func (o RunOptions) cache() *Cache {
	if o.Cache != nil {
		return o.Cache
	}
	return DefaultCache()
}
