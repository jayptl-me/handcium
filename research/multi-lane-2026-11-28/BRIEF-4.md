# Brief: serving several MCP clients from one shared resource

Read-only research child. Do not edit the dia-mcp repo, do not run the bridge, do not touch any browser.

## The problem
Each coding lane spawns its own MCP server process over stdio. All of them must reach ONE shared thing —
the browser bridge and the single browser. We need the right tenancy model so a second lane does not get
another lane's tab or queue position.

## What to find
1. MCP transports: stdio vs HTTP/SSE/streamable HTTP. Confirm from the spec or the official SDK that stdio
   is one client per process, and what transport allows many clients on one server. Cite the spec page.
2. How do real MCP servers expose a shared singleton safely? Look for session ids, per-client state,
   `Mcp-Session-Id`, and any guidance in the spec about server state and multiple sessions.
3. Concurrency control patterns that fit: leases with TTL, per-tenant queues, optimistic version checks,
   resource locks. Which of these appear in real projects serving a shared browser?
4. The failure modes of a naive "one global lock": head-of-line blocking, a lane holding a tab forever,
   a dead lane never releasing. What do real systems do about a crashed client?
5. Is there any way for a stdio MCP server to know its identity (a name, a pid, a cwd) so the bridge can
   tell lanes apart? Cite what the protocol actually passes.

## Output
`/Users/jay/Development/Projects/PersonalProjects/dia-mcp/research/multi-lane-2026-11-28/4-mcp-transport-tenancy.md`
- A table: transport | clients per process | can it carry a tenant id | source
- Then "the tenancy model we should build", in five lines or fewer.
- Mark UNVERIFIED where unsure.

## Stop rule
Turn budget: 12 tool calls. Report DONE with the path, three lines, and the one design choice that decides
everything else.
