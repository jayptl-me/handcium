# Handcium bridge operations and isolation

## Start here

- Run **one** Handcium bridge for the existing Dia extension. It listens on Mac loopback (default TCP 9777). Each harness starts its own MCP or ACP client, not its own bridge listener. Don't start another bridge or move a healthy listener to another port.
- From the local checkout, `lsof -nP -iTCP:9777 -sTCP:LISTEN` identifies the listener. `handcium bridge cmd status` checks a real authenticated round trip to the extension. Inspect `ok`, bridge build, `polling`, and `heartbeat`; report only the attachment **count**, not tab IDs or page data.
- If bind reports “address already in use” and authenticated status succeeds, reuse the listener. If no listener exists, check the configured bridge before starting one. If an unexpected process owns the port or the token is refused, stop and investigate rather than killing, rebinding or rotating under live users. A timeout can have several causes; port ownership alone isn't proof of a collision.
- Don't print or copy the bridge token, expose the listener beyond loopback, or inspect personal tabs to validate health. Browser bridge health and the separate project-scoped Handcium connector are different. A missing T3 project context doesn't mean Dia is down; don't seed context by sending prompts into somebody else's thread.

## Scope every browser operation

1. Use an explicitly authorized agent-owned window and tab. Carry the agent's unique identity and explicit page/tab ID on reads, actions, and cleanup. Never guess page 1, fall back to a user's current tab, or advance a sign-in on their behalf without the required handoff.
2. A separate window protects focus and cleanup, **not** account sessions: windows in the same Dia profile still share credentials. Don't use a second window as proof of a separate security identity.
3. Scoped `ensure_window` leases **one window per agent**, up to 2 live helper windows per worker; a third helper is refused until a release frees a slot. MCP `new_page` opens a tab in the caller's leased window. The unscoped legacy path still reuses a common window and must not be used for parallel work. Do not use `force`, a second listener, or broad orphan cleanup as a workaround.
4. Close only tabs and windows created and still owned by that agent. Release with the same identity; never send a legacy unscoped release or detach. If a test or agent is interrupted, leave any unverified window alone.

## Parallel MCP use: release criteria

- Use one bridge and one MCP process per trusted local agent. Each process must get its own identity, lease its own window (cap 2), and explicitly claim its own tab in it. A tab-level-only setup in one shared window is the legacy path; it gives neither agent ownership of the window or the other tab.
- Grade the exact candidate with two clients and two harmless pages. Overlap requests, verify each result comes from its own page, end client A while B is still active, and require B's next request to succeed without reattaching. Confirm the window remains open while B owns a tab and that existing user tabs are untouched.
- This tests isolation between cooperating clients. The shared local bridge token is not a security boundary between mutually untrusted clients. Do not share the token with untrusted processes or treat a shared Dia profile as separate account sessions.
- Until the exact candidate passes and the matched extension, bridge, and MCP client are deployed, keep parallel use off in the live browser.

## Proof and fixtures

- Before a live smoke test, check that no other browser work could be affected. Use a harmless static page, a new owned window, and only that tab's ID. Verify the page response, then detach and close exactly what the test created. Two debugger attachments are not proof that two agents are safely isolated.
- Existing offline fixtures: `tests/window_lease.test.ts` (Dia parks a Start Page, another agent's tab survives, the owner's tab survives), `tests/command_tab.test.ts` (routing), `tests/worker_lifecycle.test.ts` (worker lifecycle), and the sites under `tests/fixtures/`. Run targeted Bun/Go tests and any builds on an approved compute box, not the Mac.
- Multi-window coverage now in fixtures: `tests/window_isolation.test.ts` (concurrent A/B leases, cap-2 refusal, duplicate ensure, unfocused creates, release freeing a slot) and the distinct-window Go claim test in `internal/mcpserver/scoped_test.go`. Worker restart stays covered by the recovered-tab rules in `tests/scoped_cleanup.test.ts`. Prove both agents read only their own page, and that the user's windows remain unchanged. No live extension reload until the sessions that use it are idle and the candidate has passed.
