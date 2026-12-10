# Rename A (backup) + B (inventory) — STOP point

Jay order ~22:35Z: replace dia-mcp with handcium everywhere, one folder named
`handcium`, delete the rest. This file is steps A+B only. **Nothing has been
renamed or deleted at the time of writing; C–G follow the orchestrator's go
(code step 1 in flight on `agent/handcium-rename-20261211`).**

## A. Backup (done, verified)

- Bundle: `~/.agents/state/books/dia-mcp/handcium-all-20261210.bundle`
  (`git bundle create --all` from `.../dia-mcp`)
- sha256: `61a984adc19c378adefd165d485e6cb5a5298846c1942429475833c5433f27bd`
- Size: 2.3M. `git bundle verify` output (this pass): "The bundle records a
  complete history. The bundle uses this hash algorithm: sha1."
  `git bundle list-heads` (this pass) includes: `093bab9 refs/heads/dj/features`,
  `b4f2671 refs/heads/agent/handcium-models-refresh-20261210`,
  `0513164 refs/heads/agent/adopt-unattributed-20261205`,
  `462e751 …/agent/dia-lanes-per-tab-20261128`, `3f6dc82 refs/heads/main`,
  plus archive/candidates/notes/t3-checkpoint refs.

## B. Reference inventory (read-only)

`file | line | what it points to | what breaks if the folder is renamed`

### Harness MCP configs (command = binary path in the old folder)

| File | Line | Points to | Breaks if renamed |
|---|---|---|---|
| `~/.config/opencode/opencode.jsonc` | 1081 | `.../dia-mcp/bin/handcium` (dia MCP server) | OpenCode dia tools fail until path updated to `.../handcium/bin/handcium` |
| `~/.claude.json` | 5428 | same binary path | Claude Code dia tools fail |
| `~/.codex/config.toml` | 106 | same binary path | Codex dia tools fail |
| `~/.codex/config.toml` | 193 | `[projects.".../dia-mcp"]` history key | Codex loses this project's history mapping (cosmetic) |
| `~/.hermes/config.yaml` | 400 | `.../dia-mcp-lane-handcium-go/bin/handcium` | **Hermes bridge breaks if checkout 2 is removed before this is repointed** (the running bridge binary lives there) |
| Cursor `~/.cursor/mcp.json`, Gemini `~/.gemini/settings.json`, Kiro `~/.kiro/settings/mcp.json`, Vibe `~/.vibe/hooks.toml`, Devin `~/.config/devin/config.json` | — | no dia-mcp/handcium entry found (masked grep this pass) | Nothing |

### launchd (the live bridge service)

| File | Points to | Breaks if renamed/removed |
|---|---|---|
| `~/Library/LaunchAgents/me.jayptl.dia-bridge.plist` | ProgramArguments: `.../dia-mcp-lane-handcium-go/bin/handcium bridge serve`; WorkingDirectory: `.../dia-mcp` | Bridge service dies on next restart / folder removal. Must repoint to `.../handcium/bin/handcium` + unload/reload. Two `.bak` plists beside it reference the same paths. |

### T3 + worktrees

| File | Points to | Breaks if renamed |
|---|---|---|
| T3 project for this repo (thread cwd `.../dia-mcp`) | folder path | T3 thread's workspace vanishes until re-registered at `.../handcium`; `git worktree repair` + repoint threads |
| Each worktree `.git/worktrees/<name>/gitdir` (4 worktrees: main, handcium-go, revive, models-instant-prunable) | `.../dia-mcp/.git/worktrees/...` | `git worktree repair` from new path fixes all; until then worktrees show prunable/broken |
| `~/.local/state/agent-worktrees/dia-mcp/*` (folder name) | path segment `dia-mcp` | Cosmetic; rename folder optional, breaks nothing if kept |

### Repo files (in `dj/features` tree)

| File | Line | Reference | Effect of rename |
|---|---|---|---|
| `README.md` | 7, 16–18, 94 | aliases `dia-mcp`/`pagehands`, "This repo was `dia-mcp`" | Docs only — drop alias docs in F (Jay: handcium only) |
| `cmd/handcium/main.go` | 10, 45 | binary invoked as `dia-mcp`/`pagehands` serves MCP | Code: remove alias dispatch in F |
| `internal/mcpserver/server.go` | 1, 34, 202 | package doc "dia-mcp MCP server"; `serverName = "dia-mcp"` | MCP server identity string — rename to handcium in F |
| `handcium/tabdriver/tabdriver.go` | 38 (now fixed in step 1) | token path hardcoded `.../PersonalProjects/dia-mcp/.bridge-token` → now env override (DIA_TOKEN_FILE/HANDCIUM_TOKEN_FILE/DIA_BRIDGE_TOKEN_PATH) then walk-up from cwd/exe dir, mirroring `bridge.DefaultTokenPath` | Was **breaks** after folder rename; fixed before the move |
| `handcium/agent/prompt.go` | 60 | error text "check the dia-mcp extension" | Cosmetic |
| `internal/setuptools/register.go` | 661 | "this is not a dia-mcp checkout" marker check | Cosmetic/string |
| `internal/setuptools/rotate.go:26`, `rotate_test.go:68` | — | state dir `~/.local/state/dia-mcp/retired-tokens` | Old token archives stay under old name — harmless; new writes follow code |
| `parity/lib/env.ts:5-6,28`, `parity/parity.test.ts:1` | — | `DIAMCP_*` env names, spec header | Test-only; rename in F |
| `store-2026-12-05/*` (banked) | several | old GitHub URLs `damnitjoshua/dia-mcp`, `dia-mcp` aliases | Historical packs; archive per DUPLICATES #5 |
| `.bridge-token` (untracked, gitignored) | — | lives in old folder | **Moves with the folder** (`mv` carries it) — token lookup fix above still needed |

### Dia browser extension (Jay ~22:40Z: handcium extension, not diamcp)

`extension/manifest.json` (read this pass, 26 lines) and `extension/*.js`
(grep for `dia-mcp|diamcp|nativeMessaging|connectNative` = **0 matches**):

| Item | Current value | Rename effect |
|---|---|---|
| manifest `name` (:3) | "Dia Live Bridge (probe)" | Display only. Rename to Handcium in F — **does not change extension id, breaks nothing** |
| manifest `short_name` | absent | Add "Handcium" in F if wanted — display only, safe |
| `description` (:5) | "Probe: does Dia expose chrome.debugger?…" | Text only, safe |
| `action.default_title` (:20) | "Run Dia Live Bridge probe" | Toolbar label only, safe |
| `version` (:4) | 0.1.0 | Bump in F so Dia shows the update |
| **Extension id** | Derived from the unpacked folder's path — **no `key` field in the manifest, no fixed id in code** (loaded unpacked per README:47) | **The repo rename (`dia-mcp` → `handcium`) changes the absolute extension path, so Dia mints a NEW unpacked id and orphans the old install.** F must either (a) pin a stable `key` in the manifest **before** the move (id then survives any path change), or (b) explicitly accept the new id, document it, and Jay reloads/loads unpacked from the new `handcium/extension` folder. Display-string renames alone are safe; the path move is not |
| **Native messaging** | **None.** No `nativeMessaging` permission, no `connectNative`, no host manifest for dia/handcium (Chrome `NativeMessagingHosts/` holds only drive/granola/qoder). Transport is HTTP long-poll to `127.0.0.1:9777` token-guarded (`extension/background.js:38`, `internal/bridge/bridge.go:42-43`) | **Nothing to update together; no link to break.** The connect-the-extension step in F reduces to: display rename + Jay reloads the unpacked extension. The `allowed_origins`/host-manifest pairing Jay described does not exist in this product — renaming display fields cannot break it |

### YardA neurons / skills (historical citations — update in F, replies to Jay cite ids)

| File | Line | Reference |
|---|---|---|
| `N-0758…md` | 18, 24, 44 | `dia-mcp/REACH.md`, `dia-mcp/mcp_server.py`, `dia-mcp/AGENTS.md` — evidence citations; REACH.md/mcp_server.py are the retired Python line |
| `N-0759…md` | 19, 23 | "dia-mcp 3ce5196" history |

These are dated evidence, not live wiring — F updates pointers, keeps history
intact with a dated note (OWNER: correct the record, never rewrite).

## Stop state

A done (bundle verified, sha256 above). B done. **Waiting for orchestrator go
before C** (`mv .../dia-mcp .../handcium` + `git worktree repair`, checkout
`dj/features`), D (`git worktree remove` handcium-go — staged work safe on
`agent/handcium-models-refresh-20261210` @ `b4f2671`), E (delete Python-stack
+ parity + models-instant branches — all in bundle), F (repoint every row
above with backups, then verify Dia MCP still connects), G (GitHub repo
already `jayptl-me/handcium` — nothing to do).
