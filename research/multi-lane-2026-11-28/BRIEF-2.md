# Brief: what a Chrome MV3 extension can actually do concurrently

Read-only research child. Do not edit the dia-mcp repo, do not run the bridge, do not touch any browser.

## The problem
One extension must serve several coding lanes at once. Today the extension keeps a single global
`attachedTabId`, a single `ownedTabs` set and a single `polling` mutex, and long-polls one bridge.
The question is what the platform will actually allow, so we do not design against a wall.

## What to find, from the authoritative docs and source
1. `chrome.debugger`: can ONE extension attach to MANY tabs at once? Is the debugger session per tab or
   per extension? What exactly does `chrome.debugger.attach({tabId})` scope to? Cite the API doc.
2. The veto we hit: `ExtensionMayAttachToRenderFrameHost()` / `ExtensionMayAttachToURL()` in
   `chrome/browser/extensions/api/debugger/debugger_api.cc`. Which frame types block it, and does it apply
   per tab or globally? Find the actual condition.
3. MV3 service worker: lifetime rules, concurrency (can one worker run two async commands at once?),
   `chrome.offscreen` as a place to hold state, and whether Worker/SharedWorker is available in an extension.
4. Manifest `host_permissions`: can one extension declare several localhost ports? Can the extension
   discover a port at runtime? What is the least-privilege way to allow 127.0.0.1 on several ports?
5. Several extensions in one browser: separate `chrome.storage`? Separate debugger sessions? Any collision?
6. `chrome.scripting.executeScript` on many tabs at once: any limit (concurrency, per-tab)?
7. Anything about Arc/Dia (Chromium forks) that changes the above. If you cannot find it, say UNVERIFIED.

## Output
`/Users/jay/Development/Projects/PersonalProjects/dia-mcp/research/multi-lane-2026-11-28/2-chrome-extension-limits.md`
- A table: capability | allowed? | limit | source URL
- Then "design constraints we must respect", each one line.
- Mark unverified claims UNVERIFIED. Never invent a doc URL.

## Stop rule
Turn budget: 12 tool calls. Report DONE with the file path, three lines, and the single fact most likely to
change our design.
