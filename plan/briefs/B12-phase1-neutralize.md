# B12 — Phase 1: neutralize the Dia-named touch points (2026-12-18)

Parent: /root (Vibe, T3 Code acpRegistry). Mode: CODING assignment on a lane worktree (T3
`isolation:'worktree'` from dj/features `08fa86f`). Jay approved this phase in the picker,
18 Dec 2026. No other phase starts before its own review.

Plan: `plan/2026-12-18-every-browser-adapter-plan.md` (read it first; phase 1 is its step 1,
audit source is `docs/research/audit/14-agent-adapter-browser-assumptions.md` §1 and §5).

Goal: remove/neutralize every browser-brand assumption named by the audit, with behaviour
unchanged on Dia/Ardia, tests first.

Owned files (disjoint, do not touch anything else):
- `internal/mcpserver/server.go` — wakeDia -> per-browser wake table, `HANDCIUM_WAKE` gate kept
- `extension/manifest.json` — description line only
- `internal/bridge/bridge.go` — header/startup copy only (no protocol change)
- `handcium/tabdriver/tabdriver.go` — package comment and asleep/health copy only
- `cmd/handcium/models.go` — operator copy only
- `internal/setuptools/register.go` — operator/setup copy only
- `internal/mcpserver/tools2.go` — capability/diagnostic wording only
- `handcium/agent/prompt.go` — recovery copy only

Rules for the work:
- Tests first: add/adjust tests asserting the new neutral copy and the wake-table selection
  BEFORE the edits; show the failing-then-passing runs in the report.
- `DIA_*` env fallbacks in `internal/envcompat` are KEPT ON PURPOSE (backward compat) — no
  change there; the report lists them as kept.
- Behaviour unchanged: same defaults (Dia wake only when HANDCIUM_WAKE=1; same port 9777).
- Run `gofmt` and `go test ./...` on the touched packages; quote the exit lines.
- Grade note: the merge-unit grade on a VM/box happens after review, separate from this pass.
- Commit on your lane worktree branch with a clear message; do not land, do not push.

Report: reply DONE with the branch name, commit sha, test exit lines and a LANE-SELF-REVIEW
line (what you checked against the goal, what you could not); or STUCK with the exact failing
command, error text and exit code — never a summary. Budget: one working pass, DONE even if
partial with the remaining gaps listed.
