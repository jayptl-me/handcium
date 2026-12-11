// Package plainenglish turns a plain-English instruction into one concrete
// browser action, with no model in the common case: a deterministic scorer
// ranks snapshot elements, a learned cache makes repeats free, and an
// injected model callable (third rung only) is tried solely when scoring
// fails. Ported from plainenglish.py; scoring rules are faithful.
package plainenglish

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
)

// Threshold and Margin are the bars a winner must clear: absolute score
// floor and gap to the runner-up. A single-token typo match (9.0) resolves;
// two equally good candidates never do.
const (
	Threshold = 8.0
	Margin    = 2.0
)

// CacheCap bounds learned entries; newest win.
const CacheCap = 500

// CacheVersion is the on-disk cache format version.
const CacheVersion = 1

// PlainEnglishError mirrors Python's exception for configuration/usage
// problems. It never carries a secret.
type PlainEnglishError string

func (e PlainEnglishError) Error() string { return string(e) }

// Element is one snapshot element as the bridge returns it.
type Element struct {
	Ref  string `json:"ref"`
	Role string `json:"role"`
	Name string `json:"name"`
}

// Candidate is one scored element with its reasons.
type Candidate struct {
	Ref        string   `json:"ref"`
	Role       string   `json:"role"`
	Name       string   `json:"name"`
	Score      float64  `json:"score"`
	Why        []string `json:"why"`
	Alternates []string `json:"alternates,omitempty"`
}

// Hint is a position hint: ("second", 1). Last and bottom are -1.
type Hint struct {
	Word  string
	Index int
}

// MarshalJSON keeps Python's tuple shape: [word, index].
func (h Hint) MarshalJSON() ([]byte, error) {
	return json.Marshal([]any{h.Word, h.Index})
}

// UnmarshalJSON reads the [word, index] tuple shape.
func (h *Hint) UnmarshalJSON(data []byte) error {
	var pair []json.RawMessage
	if err := json.Unmarshal(data, &pair); err != nil {
		return err
	}
	if len(pair) != 2 {
		return fmt.Errorf("hint needs [word, index]")
	}
	if err := json.Unmarshal(pair[0], &h.Word); err != nil {
		return err
	}
	return json.Unmarshal(pair[1], &h.Index)
}

// Parsed is the shallow phrase split of an instruction.
type Parsed struct {
	Raw          string
	Verb         string
	Target       string
	TargetTokens []string
	Value        *string
	Hint         *Hint
	Negatives    []string
}

// Explanation is explain's ranked answer.
type Explanation struct {
	OK         bool        `json:"ok"`
	Reason     string      `json:"reason"`
	Verb       string      `json:"verb"`
	Target     string      `json:"target"`
	Value      *string     `json:"value"`
	Hint       *Hint       `json:"hint"`
	Negatives  []string    `json:"negatives"`
	Top        *Candidate  `json:"top"`
	Candidates []Candidate `json:"candidates"`
	Threshold  float64     `json:"threshold"`
	Margin     float64     `json:"margin"`
}

// ExplainOptions carries explain's knobs; zero means the defaults.
type ExplainOptions struct {
	Threshold float64
	Margin    float64
	Limit     int
}

func (o ExplainOptions) normalized() (threshold, margin float64, limit int) {
	threshold, margin, limit = o.Threshold, o.Margin, o.Limit
	if threshold == 0 {
		threshold = Threshold
	}
	if margin == 0 {
		margin = Margin
	}
	if limit == 0 {
		limit = 5
	}
	return threshold, margin, limit
}

// Words that describe the widget rather than name it; dropped from the
// target phrase so "click the Continue button" targets "continue".
var roleWords = map[string]bool{
	"button": true, "link": true, "box": true, "field": true, "input": true,
	"tab": true, "checkbox": true, "check": true, "radio": true, "menu": true,
	"item": true, "element": true, "area": true, "textbox": true,
	"textfield": true, "dropdown": true, "select": true, "option": true,
	"control": true, "widget": true, "form": true, "clickable": true,
	"thing": true,
}

// Role words that name an actual control. Deliberately short: only words
// that cannot mean anything else ("box", "field", "check", "menu" stay out).
var roleWordToRole = map[string]string{
	"button": "button", "link": "link", "tab": "tab", "checkbox": "checkbox",
	"radio": "radio", "textbox": "textbox", "textfield": "textbox",
	"dropdown": "combobox",
}

var stopwords = map[string]bool{
	"the": true, "a": true, "an": true, "on": true, "in": true, "into": true,
	"to": true, "of": true, "for": true, "with": true, "my": true,
	"please": true, "now": true, "that": true, "this": true, "is": true,
	"it": true, "and": true, "or": true, "then": true, "just": true,
	"you": true, "your": true, "its": true, "at": true, "by": true,
	"there": true, "here": true,
}

var positionWords = map[string]int{
	"first": 0, "1st": 0, "second": 1, "2nd": 1, "third": 2, "3rd": 2,
	"fourth": 3, "4th": 3, "fifth": 4, "5th": 4, "last": -1, "top": 0,
	"bottom": -1,
}

var dropdownWords = map[string]bool{
	"dropdown": true, "drop-down": true, "select": true, "selection": true,
	"combobox": true, "combo": true, "option": true, "list": true,
	"menu": true, "from": true,
}

var verbSynonyms = map[string]string{
	"click": "click", "tap": "click", "hit": "click", "press": "click",
	"submit": "click", "choose": "select", "pick": "select",
	"open": "open", "visit": "open", "close": "close", "dismiss": "close",
	"fill": "fill", "enter": "fill", "type": "fill", "write": "fill",
	"input": "fill", "set": "fill", "put": "fill", "check": "check",
	"tick": "check", "enable": "check", "uncheck": "uncheck",
	"untick": "uncheck", "disable": "uncheck", "hover": "hover",
	"scroll": "scroll", "select": "select", "focus": "hover",
}

var (
	clickableRoles = []string{"button", "link", "menuitem", "tab", "option", "treeitem", "tab"}
	textRoles      = []string{"textbox", "searchbox", "combobox", "spinbutton", "textfield"}
	toggleRoles    = []string{"checkbox", "switch", "radio"}
	scrollRoles    = []string{"document", "main", "region", "list", "listbox", "grid", "table", "generic"}
	verbRoleScores = buildVerbRoleScores()
)

func buildVerbRoleScores() map[string]map[string]float64 {
	put := func(m map[string]float64, roles []string, score float64) {
		for _, r := range roles {
			m[r] = score
		}
	}
	click := map[string]float64{}
	put(click, clickableRoles, 6.0)
	put(click, toggleRoles, 4.0)
	click["img"] = 2.0
	click["textbox"] = -2.0
	click["searchbox"] = -2.0

	open := map[string]float64{"button": 5.0, "treeitem": 4.0}
	put(open, []string{"link", "menuitem", "tab"}, 6.0)

	closeM := map[string]float64{}
	put(closeM, []string{"button", "link", "menuitem"}, 6.0)

	fill := map[string]float64{"button": -2.0, "link": -3.0}
	put(fill, textRoles, 6.0)
	fill["combobox"] = 5.0
	fill["spinbutton"] = 4.0

	check := map[string]float64{"menuitemcheckbox": 5.0, "button": -1.0}
	put(check, toggleRoles, 6.0)
	check["checkbox"] = 7.0

	uncheck := map[string]float64{"menuitemcheckbox": 5.0, "button": -1.0}
	put(uncheck, toggleRoles, 6.0)
	uncheck["checkbox"] = 7.0

	hover := map[string]float64{"img": 3.0, "generic": 0.0}
	put(hover, clickableRoles, 5.0)

	scroll := map[string]float64{}
	put(scroll, scrollRoles, 4.0)

	// An option is a choice inside the control, not the control itself.
	sel := map[string]float64{"option": -3.0, "treeitem": 4.0}
	put(sel, []string{"combobox", "listbox", "menuitem"}, 6.0)

	return map[string]map[string]float64{
		"click": click, "open": open, "close": closeM, "fill": fill,
		"check": check, "uncheck": uncheck, "hover": hover,
		"scroll": scroll, "select": sel,
	}
}

// VerbRoleScores exposes the verb/role affinity table.
func VerbRoleScores() map[string]map[string]float64 { return verbRoleScores }

var (
	valuePatternFill = regexp.MustCompile(`^(?:fill|put)\s+(?:in\s+|out\s+)?(.+?)\s+(?:with|using)\s+(.+)$`)
	valuePatternType = regexp.MustCompile(`^(?:type|enter|write)\s+(.+?)\s+(?:in|into)\s+(.+)$`)
	valuePatternSet  = regexp.MustCompile(`^set\s+(.+?)\s+to\s+(.+)$`)
	negationRe       = regexp.MustCompile(`\b(?:but\s+not|except\s+for|except|not)\b`)
	wordRe           = regexp.MustCompile(`[a-z0-9@._+'-]+`)
	digitRe          = regexp.MustCompile(`\d+`)
)

func stem(word string) string {
	if len(word) > 3 && strings.HasSuffix(word, "s") &&
		!strings.HasSuffix(word, "ss") && !strings.HasSuffix(word, "us") &&
		!strings.HasSuffix(word, "is") && !strings.HasSuffix(word, "as") {
		return word[:len(word)-1]
	}
	return word
}

func tokens(text string, keepRoleWords bool) []string {
	words := wordRe.FindAllString(strings.ToLower(text), -1)
	var out []string
	for _, w := range words {
		if stopwords[w] {
			continue
		}
		if !keepRoleWords && roleWords[w] {
			continue
		}
		out = append(out, stem(w))
	}
	return out
}

func norm(text string) string {
	return strings.Join(wordRe.FindAllString(strings.ToLower(text), -1), " ")
}

func wordsOf(text string) []string {
	return wordRe.FindAllString(strings.ToLower(text), -1)
}

// Parse splits an instruction into verb, target, value and hints. It is
// deliberately shallow: a phrase splitter, not a parser.
func Parse(intent string) (Parsed, error) {
	raw := strings.TrimSpace(intent)
	if raw == "" {
		return Parsed{}, PlainEnglishError("empty intent")
	}
	lowered := strings.ToLower(raw)
	var value *string
	targetPhrase := lowered

	type pattern struct {
		re          *regexp.Regexp
		targetGroup int
		valueGroup  int
	}
	for _, p := range []pattern{
		{valuePatternFill, 1, 2},
		{valuePatternType, 2, 1},
		{valuePatternSet, 1, 2},
	} {
		m := p.re.FindStringSubmatch(lowered)
		if m != nil {
			v := strings.Trim(strings.TrimSpace(m[p.valueGroup]), "\"'")
			value = &v
			targetPhrase = strings.TrimSpace(m[p.targetGroup])
			break
		}
	}

	verb := "click"
	head := wordRe.FindAllString(lowered, -1)
	for _, word := range head[:minInt(6, len(head))] {
		mapped, ok := verbSynonyms[word]
		if !ok {
			continue
		}
		verb = mapped
		if (word == "choose" || word == "pick") && verb == "select" {
			// "choose"/"pick" are a dropdown action only when named so.
			hasDropdown := false
			for _, w := range head {
				if dropdownWords[w] {
					hasDropdown = true
					break
				}
			}
			if !hasDropdown {
				verb = "click"
			}
		}
		re := regexp.MustCompile(`\b` + regexp.QuoteMeta(word) + `\b`)
		if loc := re.FindStringIndex(targetPhrase); loc != nil {
			targetPhrase = targetPhrase[:loc[0]] + " " + targetPhrase[loc[1]:]
		}
		break
	}

	var hint *Hint
	for _, word := range wordRe.FindAllString(targetPhrase, -1) {
		if idx, ok := positionWords[word]; ok {
			hint = &Hint{Word: word, Index: idx}
			targetPhrase = strings.Replace(targetPhrase, word, " ", 1)
		}
	}

	var negatives []string
	if parts := negationRe.Split(targetPhrase, -1); len(parts) > 1 {
		targetPhrase = parts[0]
		for _, part := range parts[1:] {
			negatives = append(negatives, tokens(part, false)...)
		}
	}
	if negatives == nil {
		negatives = []string{}
	}

	targetTokens := tokens(targetPhrase, false)
	if targetTokens == nil {
		targetTokens = []string{}
	}
	return Parsed{
		Raw: raw, Verb: verb, Target: strings.Join(targetTokens, " "),
		TargetTokens: targetTokens, Value: value, Hint: hint,
		Negatives: negatives,
	}, nil
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// Outward action words: reaching another person, or changing the account in
// public. Ambiguous nouns (text, email, save, post...) count only as the
// leading verb; the rest count anywhere.
var outwardActions = map[string]bool{
	"like": true, "liking": true, "favourite": true, "favorite": true,
	"unlike": true, "heart": true, "upvote": true, "downvote": true,
	"reply": true, "respond": true, "comment": true, "repost": true,
	"retweet": true, "quote": true, "share": true, "send": true,
	"message": true, "dm": true, "text": true, "email": true, "call": true,
	"follow": true, "unfollow": true, "subscribe": true, "unsubscribe": true,
	"block": true, "unblock": true, "mute": true, "unmute": true,
	"report": true, "post": true, "tweet": true, "publish": true,
	"upload": true, "broadcast": true, "bookmark": true, "save": true,
	"pin": true, "delete": true, "remove": true, "destroy": true,
	"purchase": true, "buy": true, "pay": true, "checkout": true,
	"order": true,
}

var outwardAmbiguous = map[string]bool{
	"text": true, "email": true, "call": true, "message": true,
	"save": true, "post": true, "comment": true, "share": true,
	"heart": true, "pin": true,
}

var readLeads = map[string]bool{
	"open": true, "show": true, "view": true, "read": true, "list": true,
	"go": true, "navigate": true, "see": true, "browse": true, "find": true,
	"check": true, "look": true, "scroll": true, "count": true,
	"which": true, "where": true, "what": true,
}

var outwardControlNames = map[string]bool{
	"like": true, "unlike": true, "reply": true, "repost": true,
	"retweet": true, "quote": true, "share": true, "send": true,
	"follow": true, "unfollow": true, "post": true, "tweet": true,
	"comment": true, "message": true, "dm": true, "bookmark": true,
	"save": true, "report": true, "block": true, "mute": true,
	"subscribe": true, "delete": true, "remove": true, "destroy": true,
	"purchase": true, "buy": true, "pay": true, "checkout": true,
	"order": true,
}

// GuardOptions carries guard's inputs. AllowOutward is the only way past,
// and must carry the reason in words.
type GuardOptions struct {
	Action       string
	TargetName   string
	AllowOutward string
}

// GuardResult mirrors guard's dict. TargetName nil means "" (Python None).
type GuardResult struct {
	OK             bool     `json:"ok"`
	Reason         string   `json:"reason,omitempty"`
	OutwardHits    []string `json:"outward_hits,omitempty"`
	Refused        bool     `json:"refused,omitempty"`
	Message        string   `json:"message,omitempty"`
	Intent         string   `json:"intent,omitempty"`
	TargetName     *string  `json:"target_name"`
	Action         string   `json:"action,omitempty"`
	OutwardAllowed string   `json:"outward_allowed,omitempty"`
}

// Guard decides whether an instruction is an outward act, before anything
// happens. explain/resolve stay open on purpose; only acting enforces this.
func Guard(intent string, opts GuardOptions) GuardResult {
	action := opts.Action
	if action == "" {
		action = "click"
	}
	words := wordsOf(intent)
	var hits []string
	for _, w := range words {
		if outwardActions[w] && !outwardAmbiguous[w] {
			hits = append(hits, w)
		}
	}
	if len(words) > 0 && outwardAmbiguous[words[0]] {
		hits = append(hits, words[0])
	}
	var namedHits []string
	for _, w := range wordsOf(opts.TargetName) {
		if outwardControlNames[w] {
			namedHits = append(namedHits, w)
		}
	}
	// Reading a collection is not writing to it.
	if len(hits) > 0 && len(words) > 0 && readLeads[words[0]] {
		nouns := map[string]bool{"bookmark": true, "save": true, "post": true, "message": true}
		allNouns := true
		for _, h := range hits {
			if !nouns[h] {
				allNouns = false
				break
			}
		}
		if allNouns {
			hits = nil
		}
	}
	if len(namedHits) > 0 && len(hits) == 0 {
		for _, w := range namedHits {
			hits = append(hits, "control:"+w)
		}
	}
	if len(hits) == 0 {
		return GuardResult{OK: true}
	}
	if reason := strings.TrimSpace(opts.AllowOutward); reason != "" {
		return GuardResult{OK: true, OutwardAllowed: reason, OutwardHits: hits}
	}
	seen := map[string]bool{}
	var whats []string
	for _, h := range hits {
		what := h[strings.Index(h, ":")+1:]
		if !seen[what] {
			seen[what] = true
			whats = append(whats, what)
		}
	}
	sort.Strings(whats)
	what := strings.Join(whats, ", ")
	var targetName *string
	if opts.TargetName != "" {
		targetName = &opts.TargetName
	}
	return GuardResult{
		OK: false, Reason: "outward", OutwardHits: hits, Refused: true,
		Message: fmt.Sprintf("refused: %s would reach another person or change Jay's account in public. "+
			"This tool does not do that without Jay saying yes in the moment. "+
			"Reading is fine; pass allow_outward with his reason if he has said yes.", pyRepr(what)),
		Intent: intent, TargetName: targetName, Action: action,
	}
}

// Levenshtein is edit distance with an early exit at cutoff 3; farther
// answers return 4. Enough for typo tolerance.
func Levenshtein(a, b string) int { return levenshteinCutoff(a, b, 3) }

func levenshteinCutoff(a, b string, cutoff int) int {
	if a == b {
		return 0
	}
	ar, br := []byte(a), []byte(b)
	if absInt(len(ar)-len(br)) > cutoff {
		return cutoff + 1
	}
	prev := make([]int, len(br)+1)
	for j := range prev {
		prev[j] = j
	}
	for i, ca := range ar {
		cur := make([]int, len(br)+1)
		cur[0] = i + 1
		best := i + 1
		for j, cb := range br {
			cost := 0
			if ca != cb {
				cost = 1
			}
			cur[j+1] = min3(cur[j]+1, prev[j+1]+1, prev[j]+cost)
			if cur[j+1] < best {
				best = cur[j+1]
			}
		}
		if best > cutoff {
			return cutoff + 1
		}
		prev = cur
	}
	return prev[len(br)]
}

func absInt(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func min3(a, b, c int) int {
	if a < b {
		if a < c {
			return a
		}
		return c
	}
	if b < c {
		return b
	}
	return c
}

func signalRole(verb, role string) (float64, string) {
	table, ok := verbRoleScores[verb]
	if !ok || len(table) == 0 {
		return 0, ""
	}
	score, found := table[strings.ToLower(role)]
	if !found {
		return -3, fmt.Sprintf("role %s is unusual for %s", pyRepr(role), verb)
	}
	if score > 0 {
		return score, fmt.Sprintf("%s fits %s", role, verb)
	}
	return score, fmt.Sprintf("%s is a poor fit for %s", role, verb)
}

func signalRoleWord(rawWords []string, role, preferred string) (float64, string) {
	if preferred == "" {
		return 0, ""
	}
	for _, word := range rawWords {
		if roleWordToRole[word] == preferred {
			if role == preferred {
				return 7, "you asked for a " + preferred
			}
			return -5, "not a " + preferred
		}
	}
	return 0, ""
}

func signalTokenOverlap(targetTokens []string, name string) (float64, []string) {
	nameSet := map[string]bool{}
	for _, t := range tokens(name, true) {
		nameSet[t] = true
	}
	if len(targetTokens) == 0 || len(nameSet) == 0 {
		return 0, nil
	}
	var matched []string
	for _, t := range targetTokens {
		if nameSet[t] {
			matched = append(matched, t)
		}
	}
	if len(matched) == 0 {
		return 0, nil
	}
	reprs := make([]string, len(matched))
	for i, m := range matched {
		reprs[i] = pyRepr(m)
	}
	return 6 * float64(len(matched)) / float64(len(targetTokens)),
		[]string{"name contains " + strings.Join(reprs, ", ")}
}

func signalExact(target, name string) (float64, string) {
	t, n := norm(target), norm(name)
	if t == "" {
		return 0, ""
	}
	if t == n {
		return 6, "name is an exact match"
	}
	if strings.Contains(n, t) {
		return 4, "name contains the phrase"
	}
	return 0, ""
}

func signalTypo(targetTokens []string, name string) (float64, string) {
	nameTokens := tokens(name, true)
	nameSet := map[string]bool{}
	for _, n := range nameTokens {
		nameSet[n] = true
	}
	if len(targetTokens) == 0 || len(nameTokens) == 0 {
		return 0, ""
	}
	var hits []string
	for _, t := range targetTokens {
		if nameSet[t] || len(t) < 4 {
			continue
		}
		limit := 1
		if len(t) >= 7 {
			limit = 2
		}
		for _, n := range nameTokens {
			if absInt(len(n)-len(t)) <= limit && levenshteinCutoff(t, n, limit) <= limit {
				hits = append(hits, fmt.Sprintf("%s~%s", pyRepr(t), pyRepr(n)))
				break
			}
		}
	}
	if len(hits) == 0 {
		return 0, ""
	}
	score := math.Min(6, 3*float64(len(hits)))
	return score, "near spelling of " + strings.Join(hits, ", ")
}

func signalPosition(hint *Hint, index, count int) (float64, string) {
	if hint == nil || count <= 1 {
		return 0, ""
	}
	targetIndex := hint.Index
	if targetIndex < 0 {
		targetIndex = count - 1
	}
	if index == targetIndex {
		return 4, fmt.Sprintf("%s in page order (position %d)", hint.Word, index+1)
	}
	return -1.5, ""
}

func signalNegative(negatives []string, name string) (float64, string) {
	if len(negatives) == 0 {
		return 0, ""
	}
	nameSet := map[string]bool{}
	for _, t := range tokens(name, true) {
		nameSet[t] = true
	}
	var hit []string
	for _, n := range negatives {
		if nameSet[n] {
			hit = append(hit, n)
		}
	}
	if len(hit) == 0 {
		return 0, ""
	}
	reprs := make([]string, len(hit))
	for i, h := range hit {
		reprs[i] = pyRepr(h)
	}
	return -8, "ruled out by " + strings.Join(reprs, ", ")
}

// ScoreElement sums every signal for one element; returns (score, reasons).
func ScoreElement(parsed Parsed, element Element, index, count int, preferredRole string) (float64, []string) {
	role := strings.ToLower(element.Role)
	name := element.Name
	var why []string
	total := 0.0

	score, reason := signalRole(parsed.Verb, role)
	total += score
	if reason != "" {
		why = append(why, reason)
	}

	score, reasons := signalTokenOverlap(parsed.TargetTokens, name)
	total += score
	why = append(why, reasons...)

	score, reason = signalExact(parsed.Target, name)
	total += score
	if reason != "" {
		why = append(why, reason)
	}

	score, reason = signalTypo(parsed.TargetTokens, name)
	total += score
	if reason != "" {
		why = append(why, reason)
	}

	// The role word is a tie-breaker only: it speaks when the name already
	// matched, else "click the Continue button" would pick any button.
	namedSoFar := 0
	for _, r := range why {
		if strings.HasPrefix(r, "name ") {
			namedSoFar++
		}
	}
	if namedSoFar > 0 {
		score, reason = signalRoleWord(wordsOf(parsed.Raw), role, preferredRole)
		total += score
		if reason != "" {
			why = append(why, reason)
		}
	}

	score, reason = signalPosition(parsed.Hint, index, count)
	total += score
	if reason != "" {
		why = append(why, reason)
	}

	score, reason = signalNegative(parsed.Negatives, name)
	total += score
	if reason != "" {
		why = append(why, reason)
	}

	if why == nil {
		why = []string{}
	}
	return total, why
}

// Roles that are a label, not a control. Two identical labels collapse to
// one answer; two identical buttons stay a genuine fork.
var passiveRoles = map[string]bool{
	"statictext": true, "text": true, "inlinetextbox": true,
}

func isPassiveRole(role string) bool {
	return passiveRoles[strings.ToLower(strings.TrimSpace(role))]
}

func round2(x float64) float64 { return math.Round(x*100) / 100 }

// Explain ranks snapshot elements for an intent and says whether the winner
// is clear. It never consults a model.
func Explain(intent string, elements []Element) (Explanation, error) {
	return ExplainOpts(intent, elements, ExplainOptions{})
}

// ExplainOpts is Explain with explicit threshold, margin and limit.
func ExplainOpts(intent string, elements []Element, opts ExplainOptions) (Explanation, error) {
	parsed, err := Parse(intent)
	if err != nil {
		return Explanation{}, err
	}
	threshold, margin, limit := opts.normalized()
	out := Explanation{
		OK: false, Reason: "no elements", Verb: parsed.Verb,
		Target: parsed.Target, Value: parsed.Value, Hint: parsed.Hint,
		Negatives: parsed.Negatives, Top: nil, Candidates: []Candidate{},
		Threshold: threshold, Margin: margin,
	}
	if parsed.Negatives == nil {
		out.Negatives = []string{}
	}
	if len(elements) == 0 {
		return out, nil
	}

	// Which kind of control did the instruction name, and does the page
	// have one? (Tabs exposed as StaticText must not be punished.)
	presentRoles := map[string]bool{}
	for _, e := range elements {
		presentRoles[strings.ToLower(e.Role)] = true
	}
	preferredRole := ""
	for _, word := range wordsOf(parsed.Raw) {
		if wanted, ok := roleWordToRole[word]; ok && presentRoles[wanted] {
			preferredRole = wanted
			break
		}
	}

	scored := make([]Candidate, 0, len(elements))
	for i, el := range elements {
		total, why := ScoreElement(parsed, el, i, len(elements), preferredRole)
		scored = append(scored, Candidate{
			Ref: el.Ref, Role: el.Role, Name: el.Name,
			Score: round2(total), Why: why,
		})
	}
	sort.SliceStable(scored, func(i, j int) bool { return scored[i].Score > scored[j].Score })

	// One label listed twice is one label; keep the twin's ref as alternate.
	unique := make([]Candidate, 0, len(scored))
	for _, cand := range scored {
		twin := -1
		if isPassiveRole(cand.Role) {
			for k := range unique {
				kept := unique[k]
				if isPassiveRole(kept.Role) && kept.Score == cand.Score &&
					kept.Role == cand.Role && strings.TrimSpace(kept.Name) == strings.TrimSpace(cand.Name) {
					twin = k
					break
				}
			}
		}
		if twin < 0 {
			unique = append(unique, cand)
		} else {
			unique[twin].Alternates = append(unique[twin].Alternates, cand.Ref)
		}
	}
	scored = unique

	n := len(scored)
	if limit < 1 {
		limit = 1
	}
	if n > limit {
		n = limit
	}
	out.Candidates = scored[:n]
	if len(scored) == 0 {
		return out, nil
	}
	top := scored[0]
	out.Top = &top
	var runnerUp *float64
	if len(scored) > 1 {
		runnerUp = &scored[1].Score
	}
	if top.Score < threshold {
		out.Reason = "ambiguous"
		return out, nil
	}
	if runnerUp != nil && top.Score-*runnerUp < margin {
		out.Reason = "ambiguous"
		return out, nil
	}
	out.OK = true
	out.Reason = "ok"
	return out, nil
}

// pyRepr renders s as Python's repr would, so reasons match byte for byte
// on the simple tokens scoring produces.
func pyRepr(s string) string {
	quote := byte('\'')
	if strings.Contains(s, "'") && !strings.Contains(s, "\"") {
		quote = '"'
	}
	var b strings.Builder
	b.WriteByte(quote)
	for _, r := range s {
		switch {
		case r == rune(quote):
			b.WriteByte('\\')
			b.WriteRune(r)
		case r == '\\':
			b.WriteString("\\\\")
		case r == '\n':
			b.WriteString("\\n")
		case r == '\r':
			b.WriteString("\\r")
		case r == '\t':
			b.WriteString("\\t")
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte(quote)
	return b.String()
}
