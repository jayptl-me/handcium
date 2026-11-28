# Brief: how existing browser/agent MCP servers handle concurrent lanes

You are a read-only research child. Do not edit the dia-mcp repo, do not run the bridge, do not touch any browser.

## The problem you are answering
We run one local MCP server that drives the owner's real browser through a Chrome extension and a local
bridge (HTTP on 127.0.0.1:9777). Today it is single-tenant: one global `attachedTabId`, one command queue,
one poll loop. The owner wants two or more coding lanes using it at the same time — one lane on ChatGPT,
another on WhatsApp — without detaching each other.

## What to find, with real sources
1. How do these actually isolate concurrent clients? Read their real code and docs, not blog summaries:
   - `microsoft/playwright-mcp` (the official Playwright MCP server)
   - `modelcontextprotocol/servers` puppeteer and playwright entries
   - `browser-use/browser-use`
   - `browserbase/mcp-server-browserbase` and Browserbase's isolation model
   - `browserless/browserless` (concurrent sessions, per-session limits)
   - `steel-dev/steel-browser` if it exists
   - `browser-use/web-ui`, `Skyvern`, `Stagehand` (Browserbase's) if relevant
2. For each: what is the unit of isolation (process, browser context, page, tab, session id)? Is there a
   queue, a lease, or a hard one-client-at-a-time lock? Where in the code is that enforced?
3. What breaks under two simultaneous clients in each? Name the specific failure, not "it may conflict".
4. Anyone who ran one shared logged-in browser for multiple agents: what did they have to add (session
   ids, per-session tab maps, separate contexts)?

## Output
One file: `/Users/jay/Development/Projects/PersonalProjects/dia-mcp/research/multi-lane-2026-11-28/1-browser-mcp-concurrency.md`
- A table: project | unit of isolation | how concurrency is enforced | source (repo path:line or doc URL)
- Then "what applies to us": which pattern fits a Chrome-extension + local-bridge design, and which does not.
- Mark anything you could not verify as UNVERIFIED. Never invent a file path or a line number.

## Stop rule
Turn budget: 12 tool calls. If you cannot verify something, say so and finish. Report DONE with the file path,
a three-line summary, and the single most surprising finding.
