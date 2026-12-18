# The Handcium umbrella — measured ground and the two shapes it can take

Written 17 Dec 2026. This file is the umbrella map: what exists today, where, and the one decision that
cannot be taken without Jay's word. Nothing here has been moved.

## Measured ground

| Path | What it is | Size | Git |
|---|---|---|---|
| `.../PersonalProjects/HandciumProject/handcium` | the product: Go bridge, MCP server, `extension/`, `parity/`, `pm/` | 52 MB | repo, branch `dj/features` @ `d2003f7`, 2 untracked entries |
| `.../PersonalProjects/Handcium` | **the same folder** — APFS here is case-insensitive; both names resolve to inode 155151599 | — | — |
| `.../PersonalProjects/HandciumProject/handcium-harness` | the test harness that drives Handcium and records runs | 10 MB | not a repo |
| `.../PersonalProjects/dia-mcp-lane-handcium-go` | leftover lane marker from the dia-mcp rename | 16 MB | check before planning |
| `~/.agents/hooks/go/jayguard` + `~/a3-work/go` | the guard, now called Gatepost — a separate product, not part of this umbrella | — | see `docs/research/gatepost/` |

### The finding that shapes the decision

On this Mac `Handcium` and `handcium` are one folder. So the umbrella **cannot** be a new `Handcium/`
directory that contains a `handcium/` directory — that is a folder containing itself. Whichever umbrella we
want, one of these two has to be true: the product folder becomes the umbrella root, or the umbrella root takes
a name that is not `Handcium` or `handcium`.

## Shape A — the product folder becomes the umbrella (recommended)

The repo already carries most of what the umbrella needs. Keep it where it is, and let the parts live inside it:

```
handcium/                      repo root, the umbrella
├── internal/bridge/           local bridge on 127.0.0.1:9777
├── internal/mcpserver/        one MCP server per agent session
├── extension/                 Handcium Web Extension (Chromium today)
├── desktop/                   Handcium Desktop — Rust + Rune, not built yet
├── harness/                   ← handcium-harness moves in here
├── research/                  briefs and reports, dated
├── plan/                      briefs/ and PLAN.md
└── docs/                      this file
```

Cost: one move of `handcium-harness` into `handcium/harness/`. Hours, not days. Every existing absolute path
to the repo keeps working: the launchd job, the tunnel profile and the installed binary all point at
`.../PersonalProjects/HandciumProject/handcium` and stay valid.

## Shape B — a new plain parent folder

```
Handcium/                      plain folder, not a repo
├── handcium/                  the repo, moved in
├── handcium-harness/
├── docs/  research/  plan/
```

Cost: the new folder's name collides with the case-insensitive `handcium`, so it would have to be named
something else (`handcium-project`, `Handcium.Suite`). The repo moves, which breaks every absolute path in the
launchd plist, the tunnel profile, the installed binary and the pm books. Not recommended unless Jay wants a
non-repo root above the code.

## What is already true, so nobody rebuilds it

- The web extension is not a separate project today: it lives at `extension/` inside the repo.
- The bridge and the MCP server are already two separate processes with a defined wire between them.
- The harness is already separate, and already outside version control — the one real gap.

## Gates

1. **The move.** Moving `handcium-harness` into the repo is a filesystem move, which is not done without
   Jay's named word on the exact pair of paths.
2. **The root name**, if he picks Shape B, is his to name.

Until both are settled, this file is the umbrella: one place that says what lives where.
