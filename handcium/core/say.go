package core

import (
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Say archives one batched message where the web reads it, and says only
// what can be proved. It never claims delivery: the archive copy's digest
// is the proof here; delivery receipt is the thread send's runId, elsewhere.
// --answers is required and names the request this message replies to.

func sayLedgerPath() string { return filepath.Join(RequestsDir, "OUTGOING.md") }

// SayMain runs the say filter. args exclude the program name; output goes
// to out. Returns 1 on any refusal, 0 when archived.
func SayMain(args []string, out io.Writer) int {
	answers := ""
	rest := []string{}
	for i := 0; i < len(args); i++ {
		if args[i] == "--answers" && i+1 < len(args) {
			answers = args[i+1]
			i++
			continue
		}
		rest = append(rest, args[i])
	}
	if len(rest) == 0 {
		fmt.Fprintln(out, "usage: say.py <message.md> --answers <request-file.json>")
		return 1
	}
	if answers == "" {
		fmt.Fprintln(out, "REFUSED no --answers: a reply must name the request it answers, never guess the newest one")
		return 1
	}
	if _, err := os.Stat(filepath.Join(RequestsDir, answers)); err != nil {
		fmt.Fprintf(out, "REFUSED --answers %s is not a request in requests/\n", answers)
		return 1
	}
	src := rest[0]
	if !filepath.IsAbs(src) {
		src = filepath.Join(HereDir, src)
	}
	text, err := os.ReadFile(src)
	if err != nil {
		fmt.Fprintf(out, "REFUSED %s is not a file\n", src)
		return 1
	}
	if len(strings.TrimSpace(string(text))) == 0 {
		fmt.Fprintf(out, "REFUSED %s is empty\n", src)
		return 1
	}

	name := filepath.Base(src)
	if !strings.HasPrefix(name, "outgoing-") {
		// The web's pick-up rule is the name.
		name = "outgoing-" + name
	}
	dst := filepath.Join(RequestsDir, name)
	if err := os.MkdirAll(RequestsDir, 0o755); err != nil {
		fmt.Fprintf(out, "REFUSED could not create %s\n", RequestsDir)
		return 1
	}
	// A message written straight into requests/ is already home; copying it
	// onto itself would fail, so skip the copy when paths match.
	if absSrc, err1 := filepath.Abs(src); err1 != nil || absSrc != mustAbs(dst) {
		if err := copyFileBytes(src, dst); err != nil {
			fmt.Fprintf(out, "REFUSED could not copy to %s\n", dst)
			return 1
		}
	}
	copied, err := os.ReadFile(dst)
	if err != nil {
		fmt.Fprintf(out, "REFUSED could not read back %s\n", dst)
		return 1
	}
	digest := sha256.Sum256(copied)
	srcDigest := sha256.Sum256(text)
	if digest != srcDigest {
		fmt.Fprintf(out, "REFUSED the copy does not match the source (%s)\n", dst)
		return 1
	}
	digestHex := fmt.Sprintf("%x", digest)

	ledger, err := os.OpenFile(sayLedgerPath(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return 1
	}
	_, _ = fmt.Fprintf(ledger, "| %s | %s | %d chars | sha256 %s | answers %s |\n",
		time.Now().Format("2006-01-02 15:04"), name, len(text), digestHex[:16], answers)
	_ = ledger.Close()

	fmt.Fprintf(out, "DROPPED %s\n", dst)
	fmt.Fprintf(out, "        %d chars, sha256 %s\n", len(text), digestHex[:16])
	fmt.Fprintln(out, "        ARCHIVED, not delivered: delivery is a t3_thread_send to the game thread and its runId ordinal is the proof. `python3 status.py` says whether the web has written since.")
	return 0
}

func mustAbs(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		return p
	}
	return abs
}

func copyFileBytes(src, dst string) error {
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return os.WriteFile(dst, data, 0o644)
}

// NewestRequestName is the most recent request name on disk (lexical max,
// as Python's say.newest_request, kept for ledger talk).
func NewestRequestName() string {
	entries, err := os.ReadDir(RequestsDir)
	if err != nil {
		return ""
	}
	best := ""
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".json") {
			if entry.Name() > best {
				best = entry.Name()
			}
		}
	}
	return best
}
