# B15 — Selftest claim-first fix (2026-12-18)

Parent: /root (Vibe, T3 Code acpRegistry). Mode: CODING on a lane worktree
(T3 isolation:'worktree' from dj/features at 6e90324). Small, one file.

Evidence (18 Dec): `bin/handcium selftest` with the extension live in Ardia
still reports "no tab of our own is open — use claim, or attach with a tabId
and force:true" and skips 17 of 18 checks, while `bridge cmd claim` works and
a manual claim→navigate→eval round-trip is green. The selftest
(`internal/setuptools/selftest.go:386`) runs a plain `attach` first and panics
on the refusal before reaching its scoped claim path (selftest.go:508-528).
A standalone selftest should claim its own shell tab first, like the scoped
path at :508 already does.

Goal: selftest, run standalone with the extension live, passes all 18 checks
(or skips only what genuinely needs a human-facing site), exit 0.

Rules: tests-first (a test pinning the claim-first order in selftest_test.go);
touch only `internal/setuptools/selftest.go` + `selftest_test.go`; behaviour
when an extension is absent stays a clean SKIP, never a panic-with-skip.
Do not push. Grade on a VM comes after review (the parity suite plus go test).

Report: reply DONE with branch, commit sha, test names + exit lines, and a
LANE-SELF-REVIEW line; or STUCK with the exact failing command, error text and
exit code. Budget: one working pass.
