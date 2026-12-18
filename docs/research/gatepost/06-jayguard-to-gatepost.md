# B6 — jayguard to Gatepost: what is done, what is pending, what was to be deleted

**The one thing that blocks calling jayguard "converted": nothing technical — Jay himself ordered Gatepost kept off
(16 Dec "I did it, keep it off", reconfirmed 17 Dec by picking "keep Gatepost disabled until he re-enables the guard class"),
so the hook work was pointed back at jayguard and the Gatepost build sits on disk, disabled, waiting for his re-enable.**

Verdict, three lines:

1. **The rename is real and landed**: `jayguard` is the *old name of the whole multiplexer*, renamed to `gatepost` at
   commit `6c38c24` (15 Dec 05:00:07 IST), and `main` carries the Gatepost source (597 files under `hooks/go`).
2. **The live machine never took the rename**: the running binary is still `~/.agents/hooks/go/jayguard/jayguard`
   (sha `52fc14bb…`, rebuilt 17 Dec 17:32 UTC, 80 checks), its source tree cannot build (`cmd/` empty, no `hookkit`),
   and every Gatepost binary on disk is either a `.bak`, the `DISABLED` file, or a copy in `state/backups`.
3. **Four checks exist only in Gatepost and were armed on 15 Dec** (`presence`, `pending-done-check`,
   `pending-served-check`, `ui-seen-check`), so their `enforcing` switches are armed and read by nothing live;
   two harness registrations now call `presence` on jayguard, which does not implement it.

## Table

| # | Item | What it is today | What it should be | State | Evidence |
|---|---|---|---|---|---|
| 1 | Naming decision | Module + binary renamed `jayguard` → `gatepost`, "recovered from guard-fix", no behaviour change | one name, one tree | **DONE** | `~/.agents` `git log -1 6c38c24`: 2026-12-15 05:00:07 IST, author "gatepost recover lane", 484 files |
| 2 | Rename on the integration branch | `main` (tip `2b49275`) contains `6c38c24`; 597 files under `hooks/go` | same | **DONE** | `git branch -a --contains 6c38c24` lists `main`; `git ls-tree -r --name-only main -- hooks/go \| wc -l` → `597` |
| 3 | Desk build | `agent/gatepost-desk-20261215` tip `2b7e753` (15 Dec 06:11:22 IST); every executable Gatepost build prints **85 registry rows / 65 names**; never installed on top of the 17 Dec jayguard | installed, once Jay re-enables | **PENDING** | `git log -1 2b7e753`; `./gatepost.bak-20261216-branchdel list \| wc -l` → `85` |
| 4 | Jay's install + arm decision | GATE E 15 Dec 06:14 IST: install `2b7e753`, arm `pending-done-check`, `pending-served-check`, `ui-seen-check` + Fleet landing call | the three arms live | **DONE** | `YardA/yarda/DECISIONS.md:774`; `DECISIONS.md:770` (UI hook = "Gatepost change 7 by lane 9ee19b0c") |
| 5 | Gatepost's current status | disabled by Jay's order; reconfirmed 17 Dec | re-enable only when Jay says | **DONE** | `DECISIONS.md:1355` ("I did it, keep it off"), `:1537`, `six-sessions/ASKS.md:58` (answered, pick "2") |
| 6 | Live binary | `~/.agents/hooks/go/jayguard/jayguard`, sha256 `52fc14bb0207d04e3c8acc7fdb9590eca5243635ddf97f08b9c7bd83eabec9d2`, 19,053,010 B, mtime **2026-12-17 17:32:46 UTC**, go1.27.3, arm64, 80 rows / 61 names | the Gatepost build, when Jay re-enables | **KEEP** | `go version -m` → `path jayguard/cmd/jayguard`; `jayguard list \| wc -l` → `80` |
| 7 | Live source tree | `~/.agents/hooks/go/jayguard`: `cmd/` **empty**, no sibling `hookkit/`, `go.mod` still `replace hookkit => ../hookkit` | build from the tracked Gatepost tree | **PENDING** | `ls -la …/jayguard/cmd/` → `total 0`; `ls ~/.agents/hooks/go/` has no `hookkit`; `go.mod:24` |
| 8 | The one buildable jayguard tree | `/Users/jay/a3-work/go/` holds `jayguard/cmd/jayguard/main.go` (3,416 B) + `hookkit/` + `shellparse/`; not a git repo; nothing in it newer than 13 Dec | folded into the tracked tree | **KEEP** | `ls -la /Users/jay/a3-work/go/`; `ls -d /Users/jay/a3-work/.git` → not found |
| 9 | Live path name | every harness calls `…/hooks/go/jayguard/jayguard` | `…/hooks/go/gatepost/gatepost` | **PENDING** | `.claude/settings.json:27…257` (19 lines); `.codex/hooks.json:297,418,443` |
| 10 | Codex `presence` ×2 | registered against jayguard, which has **no** `presence` check → `check.Get` nil → usage, exit 64 | port `presence`, or drop the lines | **PENDING (broken)** | `.codex/hooks.json:297`, `:418`; `~/…/check/check.go:59-75`; `jayguard list \| grep -c presence` → `0` |
| 11 | Kiro stop adapter | `jay-gatepost-stop.py` calls `…/hooks/go/gatepost/gatepost` (absent), fails closed | repoint at the live binary | **PENDING (broken)** | `.kiro/hooks/jay-gatepost-stop.py:19`; `ls .kiro/hooks/jay-gatepost.json` → `{"version":"v1","hooks":[]}` (37 B) |
| 12 | `presence.py` shim | forwards to `~/.agents/hooks/go/gatepost/gatepost`, which does not exist | delete, or repoint | **PENDING (dead)** | `/Users/jay/.agents/hooks/presence.py:11-15` |
| 13 | Three armed switches | `state/pending-done-check/enforcing`, `state/pending-served-check/enforcing`, `state/ui-seen-check/enforcing` exist; the live binary has none of these checks | read by a live runtime | **PENDING** | the three files under `~/.agents/state/`; `comm` of the two `list` outputs |
| 14 | Branch-delete guard (N-0824) | guard code exists in Gatepost only; review says 12 delete forms get past it, 1 false block; not live | fixed, then live | **PENDING** | `DECISIONS.md:1385`; neuron `N-0824-never-delete-others-branches.md:19` |
| 15 | `presence` check | Gatepost only (SessionStart + UserPromptSubmit) | in the live binary | **MIGRATE** | `comm -13` of the two `list` outputs |
| 16 | `pending-done-check` | Gatepost only | in the live binary | **MIGRATE** | same |
| 17 | `pending-served-check` | Gatepost only | in the live binary | **MIGRATE** | same |
| 18 | `ui-seen-check` | Gatepost only (added at `2b7e753`) | in the live binary | **MIGRATE** | same; `git show --stat 2b7e753` adds `checks/uiseen/uiseen.go` |
| 19 | Python gate arm | 84 `~/.agents/hooks/*.py`; Vibe, Grok, Gemini, Cursor, CommandCode and Kiro run the Python gates, not the Go mux | one Go mux when Gatepost returns | **MIGRATE** | `.vibe/hooks.toml` (0 jayguard lines), `.grok/config.toml:37-60`, `.gemini/settings.json:89-129`, `.cursor/hooks.json:4-21`, `.commandcode/settings.json:16-46` |
| 20 | `gatepost.DISABLED-20261216-jay-order` | sha `dd8e75c8…`, 19,308,882 B, mode `644`, go1.27.5 | stays until Jay re-enables | **KEEP** | `ls -la ~/.agents/hooks/go/gatepost/`; `go version -m` |
| 21 | Gatepost source on `main` | 597 files, `hooks/go/{gatepost,hookkit,shellparse}` | the one source of truth | **KEEP** | `git ls-tree -r --name-only main -- hooks/go \| wc -l` → `597` |
| 22 | Gate logs | `state/gatepost/log.jsonl` 267,645 B (last write 16 Dec 12:26), `state/jayguard/log.jsonl` 252,085 B (15 Dec 04:34) | archived as receipts | **KEEP** | `ls -la ~/.agents/state/gatepost/log.jsonl ~/.agents/state/jayguard/log.jsonl` |
| 23 | `turn-end-check` | separate module, live: sha `6166e61a…`, 4,053,394 B, go1.26.0, source buildable in place | unchanged | **KEEP** | `go version -m ~/.agents/hooks/go/turn-end-check/turn-end-check`; `.claude/settings.json:223,271`, `.codex/hooks.json:438` |
| 24 | Jayguard binaries past their use | `jayguard.bak-20261217-g3pre`, `jayguard.next` | gone | **DELETE-CANDIDATE** | §Deletion list items 1-2 |
| 25 | Gatepost binary backups | four `.bak` builds in `hooks/go/gatepost/` | gone | **DELETE-CANDIDATE** | items 3-6 |
| 26 | `state/backups` copies | `gatepost.bak-20261215-desk`, `turn-end-check.bak-20261215-desk` | gone | **DELETE-CANDIDATE** | items 7-8 |
| 27 | Duplicate Gatepost source in YardA | `law/hooks/go/gatepost` 38,656 KB + `law/hooks/go/hookkit` 1,568 KB, untracked there (`?? law/hooks/go/`) | one copy, in `~/.agents` git | **DELETE-CANDIDATE** | `git -C YardA/yarda status --short law/hooks/go` → `?? law/hooks/go/`, `D law/hooks/go/free-only-guard/main.go` |
| 28 | Archived stale jayguard source | `yarda/archive/2026-12-11-jayguard-stale-source` 40 KB | gone | **DELETE-CANDIDATE** | `du -sk` |
| 29 | Dead shims | `presence.py`, `jay-gatepost-stop.py`, empty `jay-gatepost.json` | gone | **DELETE-CANDIDATE** | items 12-14 |
| 30 | Harness config backups | 7 files, 50,697 B (codex ×2, claude, vibe, cursor, kiro ×2) | gone once the wiring settles | **DELETE-CANDIDATE** | item 15 |
| 31 | Memory-profile artifacts | `jayguard/peaks/` 16 KB (4 Stop dumps), `peaks.log` 1,177 B | gone | **DELETE-CANDIDATE** | `ls -la ~/.agents/hooks/go/jayguard/peaks/` |

**Count per state: DONE 4 · PENDING 8 · MIGRATE 5 · KEEP 6 · DELETE-CANDIDATE 8 (31 rows).**

## Corrections to the fragments this brief carried

| Fragment | Verdict | The measured truth |
|---|---|---|
| live tree cannot build: `cmd/` empty, `replace hookkit => ../hookkit` points nowhere | **TRUE** | `ls -la ~/.agents/hooks/go/jayguard/cmd/` → `total 0`, no `jayguard/` subdir; `~/.agents/hooks/go/` has no `hookkit` (only `shellparse`). `go.mod:24` `replace hookkit => ../hookkit` |
| complete tree is `/Users/jay/a3-work/go/` | **PARTLY** | complete **for the jayguard module** — `jayguard/cmd/jayguard/main.go` (3,416 B) plus `hookkit/` and `shellparse/` siblings. It is *not* the Gatepost tree (no `desk` checks) and is not in git |
| desk build `2b7e753`, 85 checks, "adding `gatepost` and `turn-end-check`" | **TRUE on the numbers, wrong on the shape** | `2b7e753` = 15 Dec 06:11:22 IST; 85 rows measured on all four executable builds; "gatepost + turn-end-check" names **two different binaries**, not two checks in one build (`turn-end-check` is its own module, sha `6166e61a…`) |
| `DECISIONS.md` 15 Dec 06:14/06:15 = install + arm three checks; UI hook = "Gatepost change 7" | **TRUE** | `DECISIONS.md:774` and `:770` say exactly that |
| neuron `N-0824` describes a "gatepost guard" that blocks branch deletes | **PARTLY — the text overstates** | the neuron says "a gatepost guard blocks … and it fails closed" (file:19), but Gatepost is off and its own review found 12 delete forms getting past it (`DECISIONS.md:1385`) |

## Evidence, by the brief's questions

### 1. Naming — old name of the whole thing, not a module inside it

```
$ cd /Users/jay/.agents && git log -1 --format='%H%n%an%n%ad%n%s' --date='format-local:%Y-%m-%d %H:%M:%S %Z' 6c38c24
6c38c247da34870253e84b6c9c4b936de571701c
gatepost recover lane <noreply@anthropic.com>
2026-12-15 05:00:07 IST
Recover the guard multiplexer source as Gatepost: cmd and hookkit restored from guard-fix, module and binary renamed gatepost, no behaviour change
```

`git show --stat 6c38c24` — 484 files, every path `hooks/go/jayguard/… → hooks/go/gatepost/…`, `go.mod` "2 +-" (module line),
`cmd/{jayguard → gatepost}/main.go` 28 lines changed.

Landed: `git branch -a --contains 6c38c24` lists `main`; `git ls-tree -r --name-only main -- hooks/go | wc -l` → `597`;
`main` tip `2b49275` "Land agent/fleet-push-grant-20261215 into main".

Not applied live: the working tree sits on `agent/guard-probe-cap-20261205` with `hooks/go` **untracked**
(`git ls-files hooks/go` → `0`; `.gitignore:3` `/*` ignores it), and every harness path still says `jayguard`.
The 17 Dec decision sends the hook work back to jayguard on purpose: `DECISIONS.md:1537` — "the hook work he ordered the
same morning … goes to jayguard while Gatepost stays off."

### 2. The build gap

```
$ ls -la /Users/jay/.agents/hooks/go/jayguard/cmd/
total 0
drwxr-xr-x@  2 jay  staff   64 Dec 13 15:43 .
drwxr-xr-x@ 17 jay  staff  544 Dec 17 23:09 ..
```

```
$ ls /Users/jay/.agents/hooks/go/
blocker-to-asks-guard  capture-before-handoff-guard  consulted-check  dirty-file-guard  free-only-guard
gatepost               guard-file-lock  jayguard  look-score-guard  no-early-done-guard  no-mac-compute
picker-omission-guard  prompt-match  rsync-guard  secret-guard  shellparse  turn-end-check
```

No `hookkit`. `go.mod` (both copies, identical, 611 B):

```
replace (
	hookkit => ../hookkit
	shellparse => ../shellparse
)
```

`../shellparse` resolves; `../hookkit` does not. **Why**: the 15 Dec recovery commit copied `cmd/` and `hookkit/` into
`hooks/go/gatepost/` on a lane branch, and that branch was never checked out at `~/.agents`; the working tree kept the
old `jayguard/` layout with its `cmd/` emptied. `DECISIONS.md:945` already booked this on 15 Dec:
"the Go guard source is NOT in ~/.agents git (git ls-files hooks/go = 0 files) and NOT on the Mac disk (hooks/go/hookkit
missing, jayguard/cmd empty); only the built binaries exist."

`/Users/jay/a3-work/go/` (44 MB, mtimes 13-15 Dec, no `.git`) is the complete **jayguard** module —
`jayguard/cmd/jayguard/main.go` 3,416 B, `hookkit/`, `shellparse/`. It is the only on-disk tree that can produce the
`jayguard/cmd/jayguard` binary the live machine runs.

Installed where:

| Path | What | Live? |
|---|---|---|
| `~/.agents/hooks/go/jayguard/jayguard` | jayguard mux, sha `52fc14bb…`, 80 checks | **yes** — Claude (19 lines) + Codex (3 lines) |
| `~/.agents/hooks/go/gatepost/*` | five Gatepost binaries — four `.bak` copies (mode 755) and `DISABLED` (mode 644, not executable) | **no** — 0 registrations anywhere |
| `~/.agents/hooks/go/{turn-end-check,consulted-check,prompt-match,…}` | older single-purpose Go binaries | yes (turn-end-check in Claude+Codex) |
| `~/.agents/hooks/*.py` (84 files) | Python gate arm | yes — Vibe, Grok, Gemini, Cursor, CommandCode, Kiro |
| `~/.local/bin`, `/usr/local/bin`, `/opt/homebrew/bin` | nothing | `which -a jayguard gatepost` → `jayguard not found` / `gatepost not found` |

### 3. The installed binary and every copy

```
$ shasum -a 256 ~/.agents/hooks/go/jayguard/jayguard
52fc14bb0207d04e3c8acc7fdb9590eca5243635ddf97f08b9c7bd83eabec9d2
$ TZ=UTC stat -f 'size %z | mtime %Sm' -t '%Y-%m-%d %H:%M:%S UTC' …
size 19053010 | mtime 2026-12-17 17:32:46 UTC
$ go version -m ~/.agents/hooks/go/jayguard/jayguard
…: go1.27.3
	path	jayguard/cmd/jayguard
	mod	jayguard	(devel)
	build	-trimpath=true  -buildmode=exe  CGO_ENABLED=0  GOARCH=arm64  GOOS=darwin
$ ~/.agents/hooks/go/jayguard/jayguard list | wc -l
80
```

`list` prints 80 rows over 61 distinct check names — one check can register on several events, so rows ≠ names.

Every Gatepost copy on the machine, with the sha-to-build map that the books prove:

| File | sha256 | Bytes | Built (mtime, UTC) | Which build |
|---|---|---|---|---|
| `~/.agents/hooks/go/gatepost/gatepost.bak-20261215-aec9d019` | `aec9d019…` | 18,266,930 | 15 Dec 00:52 | **the `2b7e753` desk build** (`ASKS.md:2108`: "keep the live 2b7e753 binary … sha256 aec9d019…") |
| `…/gatepost.bak-20261215` | `73c4a662…` | 18,283,442 | 15 Dec 06:40 | landed main `fef55b6949` (`ASKS.md:2115`) |
| `…/gatepost.bak-20261215-73c4a662` | `e0d2163e…` | 18,250,418 | 15 Dec 09:52 | `f8a9f76a0c` pending-check fix (`~/.agents/receipts/agents/gatepost-swap-20261215.md`) |
| `…/gatepost.bak-20261216-branchdel` | `e9ed4cb4…` | 19,206,642 | 16 Dec 06:53 | branch-delete build, go1.27.3 |
| `…/gatepost.DISABLED-20261216-jay-order` | `dd8e75c8…` | 19,308,882 | 16 Dec 06:55 (renamed) | go1.27.5 — **NOT DETERMINED** (see below) |
| `~/.agents/state/backups/gatepost.bak-20261215-desk` | `02a5f1e4…` | 18,162,130 | 15 Dec 06:16 | go1.26.0, the desk install's own backup |

All four executable builds print an identical registry (`list | shasum` → `3c1f400b…` for every one) and an identical
tool list (29 tools, including `ui-seen-check` and `pending-check`). `jayguard` and `gatepost` differ only in the five
rows that Gatepost adds.

### 4. Registrations, harness by harness

| Harness | File | Lines that call jayguard or gatepost | Check names |
|---|---|---|---|
| Claude Code | `~/.claude/settings.json` | 19 lines, 27-257: `jayguard run <check>@SessionStart` ×12 (27…120), `… subagent-always-1/2@SubagentStart` (131, 136), `jayguard prompt` (147), `jayguard pre-tool-use` (163), `jayguard post-tool-use` (198), `jayguard stop` (209), `jayguard subagent-stop` (257) | compact-reread, lane-block, 6× neuron-index, drift-check, skill-link-check, drafts-nudge, mac-load-check, 2× subagent-always, then the whole mux per event |
| Codex | `~/.codex/hooks.json` | 3 lines: 297, 418, 443 | `presence@SessionStart`, `presence@UserPromptSubmit`, `turn-end-ask-anchor-check@Stop` — the first two **do not exist in jayguard**; the file was repointed gatepost→jayguard on 17 Dec 19:35 |
| Vibe | `~/.vibe/hooks.toml` | **0** lines (grep: no match) | Python only: `harness-gate-adapter.py --shape vibe` (44), `neuron-triggers.py` (71), `neuron-index.py` (101), `compact-reread.py` (118), `books-turn-end-check.py` (137), plus the three added 17 Dec 14:59 (`jay-delete-manifest`, `jay-free-only`, `jay-md-learning`) |
| Grok | `~/.grok/config.toml` | **0** lines | 5 Python hooks, added 17 Dec (`no-mac-compute.py`, `outward-gate.py`, `no-wait.py`, `delete-manifest-guard.py`, `secret-guard.py`) at lines 37-60 |
| Cursor | `~/.cursor/hooks.json` | **0** now | the 16 Dec 10:27 backup had `gatepost stop` (`.bak-20261217:24`) and `gatepost run presence@UserPromptSubmit` (`:34`); both removed 17 Dec 20:43 |
| Gemini | `~/.gemini/settings.json` | **0** now | the `.bak-20261217` had `gatepost run presence@UserPromptSubmit` (`:128`) and `gatepost stop` (`:140`); now Python + the `turn-end-check` binary (`:129`) |
| Kiro | `~/.kiro/hooks/jay-gatepost.json` | **0** — file is now `{"version":"v1","hooks":[]}` (37 B) | the `.bak-20261217:10` had `gatepost pre-tool-use`; the adapter `jay-gatepost-stop.py:19` still points at the missing path |
| Command Code | `~/.commandcode/settings.json` | **0** | Python gates only (16, 21, 26, 36, 46) |
| CodeBuddy | — | **0** | only `t3-knowledge.py` / `t3-visible-child.py`; no Jay gates |

So: **one harness (Claude) runs the Go mux as a mux; Codex runs three single checks; the other six harnesses run Python.**

### 5. Pending migration

Checks in Gatepost and absent from jayguard (measured, not quoted):

```
$ comm -13 <(jayguard list | cut -f1 | sort -u) <(gatepost.bak-20261216-branchdel list | cut -f1 | sort -u)
pending-done-check
pending-served-check
presence
ui-seen-check
$ comm -23 …   # in jayguard, not in gatepost
(empty)
```

Source dirs follow the same split (`comm` of check directories): only in Gatepost — `facingtext`, `ownertranscript`,
`pendingdone`, `pendingserved`, `presence`, `uiseen`. Two of those are renames, not gaps: `jayfacing→facingtext`,
`jaytranscript→ownertranscript` keep the same check names in both builds.

Registered with no implementation:

- `presence` — `.codex/hooks.json:297` and `:418`. `check.Get("presence@SessionStart")` returns nil
  (`check/check.go:59-75`), so `main.go:61-63` prints usage and exits 64. The check exists only as
  `gatepost`'s `SessionStart`/`UserPromptSubmit` rows and as a 653-byte shim, `~/.agents/hooks/presence.py:11`,
  which execs `~/.agents/hooks/go/gatepost/gatepost` — a path that no longer exists.
- The three armed switches (`pending-done-check`, `pending-served-check`, `ui-seen-check` under `~/.agents/state/`) have
  no reader in the live binary, and no `.py` counterpart exists (`ls ~/.agents/hooks/{pending-done-check,pending-served-check,ui-seen-check}.py`
  → all "No such file or directory").

Still Python-only, per harness table: Vibe (7 hooks), Grok (5), Gemini (5), Cursor (3), Command Code (5), Kiro (12 hook
`.json` files plus the dead `jay-gatepost-stop.py` adapter).

### 6. Deletion list — for Jay's gate, nothing deleted

Sizes are `stat -f %z` (binaries) or `du -sk` (trees).

| # | Path | Bytes / KB | Why it can go |
|---|---|---|---|
| 1 | `~/.agents/hooks/go/jayguard/jayguard.bak-20261217-g3pre` | 19,136,626 B | superseded jayguard build (15 Dec 00:23 UTC); the live one is newer |
| 2 | `~/.agents/hooks/go/jayguard/jayguard.next` | 18,984,386 B | staged 11 Dec build, never installed |
| 3 | `~/.agents/hooks/go/gatepost/gatepost.bak-20261215` | 18,283,442 B | `fef55b6949`, superseded by `f8a9f76a0c` |
| 4 | `~/.agents/hooks/go/gatepost/gatepost.bak-20261215-73c4a662` | 18,250,418 B | `f8a9f76a0c`, superseded by the branchdel build |
| 5 | `~/.agents/hooks/go/gatepost/gatepost.bak-20261215-aec9d019` | 18,266,930 B | the desk build; still reproducible from `2b7e753` |
| 6 | `~/.agents/hooks/go/gatepost/gatepost.bak-20261216-branchdel` | 19,206,642 B | branchdel build, superseded by `DISABLED` |
| 7 | `~/.agents/state/backups/gatepost.bak-20261215-desk` | 18,162,130 B | a second copy of the desk install's backup |
| 8 | `~/.agents/state/backups/turn-end-check.bak-20261215-desk` | 3,946,914 B | same, for `turn-end-check` |
| 9 | `~/Development/…/YardA/yarda/law/hooks/go/gatepost/` | 38,656 KB | duplicate of the tracked `~/.agents` main source; untracked in YardA (`?? law/hooks/go/`) |
| 10 | `~/Development/…/YardA/yarda/law/hooks/go/hookkit/` | 1,568 KB | same duplicate |
| 11 | `~/Development/…/YardA/yarda/archive/2026-12-11-jayguard-stale-source/` | 40 KB | already archived as stale on 11 Dec |
| 12 | `~/.agents/hooks/go/jayguard/peaks/` + `peaks.log` | 16 KB + 1,177 B | memory-profile dumps from 13-14 Dec |
| 13 | `~/.kiro/hooks/jay-gatepost-stop.py` | 2,089 B | dead adapter (its binary path does not exist) |
| 14 | `~/.kiro/hooks/jay-gatepost.json` (+ its `.bak-20261217`) | 37 B + 1,548 B | empty stub and its pre-edit backup |
| 15 | `~/.agents/hooks/presence.py` | 653 B | dead shim, same missing path |
| — | harness config backups: `.codex/hooks.json.bak-20261217-pregatepost` (14,623), `.codex/hooks.json.bak-20261217-predia` (14,623), `.claude/settings.json.bak-20261217-pregatepost` (9,694), `.vibe/hooks.toml.bak-20261217-pregatepost` (7,090), `.cursor/hooks.json.bak-20261217` (1,030), plus the two Kiro files already counted at 13-14 | 50,697 B total, the Kiro pair included, counted once | taken during the 16-17 Dec gatepost wiring/unwiring; keep only until the wiring settles |

**Total: 134,237,488 bytes (128.0 MiB) of binaries + 41,299,247 bytes (39.4 MiB) of duplicate source, dead shims and
backups = 175,536,735 bytes ≈ 167.4 MiB.**

Nothing was deleted, moved or renamed. Two items are **not** on this list on purpose: the `DISABLED` binary (his order
keeps one-step undo) and the two `state/*/log.jsonl` files (receipts).

### 7. What is NOT DETERMINED

- **What commit the `DISABLED` binary (`dd8e75c8…`, go1.27.5) was built from.** Its file was born 15 Dec 15:31 and
  renamed 16 Dec 12:25; `-trimpath` strips the VCS stamp, and it is not executable so `list` cannot be asked.
  What would settle it: the branch-rule helper's install report (`14-branch-rule-standing.md`), which is not on this
  machine, or a rebuild of `2626c97` on a box and a byte comparison.
- **Which build the three VMs run.** `ASKS.md:58` says "the older 80-check build"; no VM was read from this machine.
  What would settle it: `ssh` to VM1/VM4/VM5 and `jayguard list | wc -l`.
- **Whether `a3-work/go` is exactly the source of the 17 Dec 17:32 binary.** It is the only tree that can build that
  module and it holds no file newer than 13 Dec; proving it needs a build (Mac compute is banned, so: a box).
- **No written "what to delete" plan exists.** Searched: `YardA/yarda/DECISIONS.md`, `six-sessions/ASKS.md`,
  `pm/python-to-go-2026-12-15/` — no row, receipt or commit names a jayguard/Gatepost deletion. The §6 list is this
  brief's own, built from the files that exist.

### How this was measured

Read-only throughout; the only writes were `write_file` for this document. Commands used: `ls`, `stat`, `shasum -a 256`,
`du -sk`, `wc`, `grep`, `comm`, `diff`, `find`, `go version -m`, `git log/show/ls-tree/ls-files/branch --contains`
(read-only), `mask-secrets` for the configs the secret guard protects, and the two binaries' own `list` / `tool <probe>`
subcommands (static prints, no stdin, no writes). No installer, no `git checkout`, no config edit, no delete.
