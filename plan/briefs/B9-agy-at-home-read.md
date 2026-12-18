# B9 — agy-at-home deep read for the multi-browser adapter (2026-12-18)

Parent: /root (Vibe, T3 Code acpRegistry). Mode: read-only research + one report file, no code changes.

Goal: Jay's repo https://github.com/wizhill05/agy-at-home ("Use the Gemini web app as a coding
agent from the terminal or any ACP client (T3 Code, Zed), with its tool calls running through
your own sandboxed MCP server", pushed 18 Dec 2026) does the same job as Handcium's agent
adapter for one site (Gemini web). Read it deeply and answer:

1. How does it attach to the Gemini web app — a browser extension, CDP, Playwright, an
   accessibility route, or a signed-in headless profile? Exact mechanism, file:line.
2. What does its ACP surface look like (commands, model selection, session model) and how does
   it compare to Handcium's `agent` ACP half?
3. Which of its patterns transfer to Handcium's per-browser, per-site adapter design — and which
   Handcium pieces (bridge, tab-claim, window lease, models refresh) already cover what it does?
4. Anything it does for ChatGPT web or multi-browser support Handcium lacks.

Method: clone to your scratch space (never into the HandciumProject repos), read the source, cite
file:line and commit sha. Keep the clone; note its path in the report.

Output: `docs/research/browsers/13-agy-at-home-read.md` in repo
/Users/jay/Development/Projects/PersonalProjects/HandciumProject/handcium. Budget: one working
pass; end DONE even if partial, listing gaps. Stop rule: stop when the report is written; if
blocked, send STUCK to parent with the exact error text and command, never a summary.
