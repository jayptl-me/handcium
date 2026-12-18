# B6 — jayguard to Gatepost: what is done, what is pending, what was to be deleted

MODE: research only. Read-only. You write exactly one file and touch nothing else. Delete nothing.

## Why
Jay asked directly: "This jayguard it won't Gatepost. So why haven't we converted it? What is pending?
What is supposed to be migrated? And what was supposed to be deleted about it?" He wants the real state, not a
summary. Two earlier lanes already found fragments, quoted below — verify each, correct what is wrong.

## Known fragments (verify, do not trust)
- The live tree `~/.agents/hooks/go/jayguard` **cannot build**: `cmd/` is empty and `replace hookkit => ../hookkit`
  points at a directory that does not exist. The complete tree is said to be `/Users/jay/a3-work/go/`.
- A Gatepost desk build is said to be `agent/gatepost-desk-20261215` at `2b7e753`, with 85 checks, adding
  `gatepost` and `turn-end-check`.
- `DECISIONS.md` 15 Dec 06:14 IST records GATE E yeses to install that desk build and arm three checks.
  `DECISIONS.md` 15 Dec 06:15 IST says the UI-change hook was "built as Gatepost change 7 by lane 9ee19b0c".
- Neuron `N-0824` describes a "gatepost guard" that blocks branch deletes.

## Answer, as a table: item | what it is today | what it should be | state | evidence file:line
State is one of DONE / PENDING / MIGRATE / DELETE-CANDIDATE / KEEP.

Cover at least:
1. **Naming**: is jayguard a module inside Gatepost, or the old name of the whole thing? Find the commit or line
   where the rename was decided. If it was never decided, say that.
2. **The build gap**: why `~/.agents/hooks/go/jayguard` has no `cmd/` and no `hookkit/`, whether `a3-work/go` is
   the real source, and which one is installed where.
3. **The installed binary**: `which jayguard`, its sha, its build date, its `list` output check count, and every
   copy on the machine (`~/.local/bin`, `.bak` files, backups).
4. **Registrations**: for every harness (`~/.claude/settings.json`, `~/.codex/hooks.json`, `~/.vibe`, grok, and
   any other on this Mac), the exact hook lines that call jayguard or gatepost, with `file:line` and the check name.
5. **Pending migration**: every check, script or config that lives in one tree but not the other, or that is
   registered but has no implementation (the earlier lane reported `presence` registered in Codex with no check).
6. **Deletion list**: what was supposed to go — old `.bak` binaries, superseded trees, duplicate hookkit copies,
   dead scripts. Give the exact paths and sizes. **Do not delete anything.** This is a list for Jay's gate.
7. **What actually blocks calling jayguard converted**, in one sentence at the top.

## Output
`/Users/jay/Development/Projects/PersonalProjects/handcium/research/gatepost/06-jayguard-to-gatepost.md`

Open with a three-line verdict. Then the table. Then evidence.

## Rules
- Read and measure only. Never run an installer, never `git checkout`, never delete, never edit a config.
- Every claim is `file:line` or a command with its exact output quoted.
- If something is unknowable from this machine, write NOT DETERMINED and say what would determine it.

## Stop
Reply with: the one-sentence blocker, the count per state, and the deletion list total.
