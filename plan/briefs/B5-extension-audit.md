# B5 — Audit the extension we actually ship today

MODE: research only. Read-only. You write exactly one file and touch nothing else. Do not edit, do not commit.

## Why
Before planning cross-browser support we need the honest inventory of what exists. Guesses here cost weeks.

## Read
`/Users/jay/Development/Projects/PersonalProjects/handcium/extension/` — every file, end to end.
The bridge side it talks to: `/Users/jay/Development/Projects/PersonalProjects/handcium/internal/bridge/`
and `/Users/jay/Development/Projects/PersonalProjects/handcium/HANDCIUM-BRIDGE-OPERATIONS.md`.

## Answer
1. **Manifest**: version, `manifest_version`, every key, permissions and host_permissions. Quote it.
2. **Size**: line count per file, and the biggest functions in `background.js` by length.
3. **Every extension API used**: `chrome.*` or `browser.*`, with `file:line` for each call site. Count per API.
4. **The `chrome.debugger` dependency**: every call site, what it attaches to, and what stops working without it.
   This is the API Safari does not have, so it decides everything.
5. **Transport**: how it reaches the bridge (WebSocket port, message shapes, owner/tab claims), with `file:line`.
6. **Multi-tab and multi-worker logic**: where the code assumes one service worker, and where tab attribution happens.
7. **Firefox blockers** and **Safari blockers**, ranked: what breaks, at which `file:line`, and how hard it looks.
   Rank by effort, not by opinion.
8. **What is already portable** — name the parts that need no change at all.

## Output
`/Users/jay/Development/Projects/PersonalProjects/handcium/research/audit/05-current-extension.md`
One table per section. Every claim carries `file:line`.

## Rules
- Read, do not run. No build, no test, no browser launch — this is the Mac and nothing computes here.
- Do not edit, format, commit, or clean anything.
- If a file is too large to read whole, read it in slices and say so; never summarise a file you did not read.

## Stop
Reply with a table: files read with line counts, API count, the debugger call-site count, and the ranked blocker list.
