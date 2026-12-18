# B10 — Agent-adapter browser-assumption audit (2026-12-18)

Parent: /root (Vibe, T3 Code acpRegistry). Mode: read-only audit + one report file, no code changes.

Goal: Handcium's agent adapter must support every browser, not only the bridge's Dia/Ardia path.
Map every place a browser assumption is baked in, so the multi-browser plan knows the exact
touch points. Repo: /Users/jay/Development/Projects/PersonalProjects/HandciumProject/handcium.

Read: `handcium/agent/*.go` (state.go, agent.go and the rest), `cmd/handcium/*.go`,
`extension/manifest.json`, `extension/background.js`, `internal/bridge/` enough to see the tab
and worker model, and any config that names Dia or Ardia (grep both names plus "browser",
"DiaProfile", hard-coded ports and paths).

Deliver, each at file:line:
1. Where the browser to drive is chosen or assumed (binary path, profile dir, browser name).
2. How a site adapter binds to a browser tab (chatgpt / gemini / claude / mistral menu reads,
   composers) and whether it assumes chrome.debugger-grade powers.
3. What breaks if the tab lives in Firefox or Safari (no chrome.debugger; different native
   messaging keys; no bridge fetch from page context) — which calls in the agent path have no
   fallback.
4. What already is browser-agnostic and needs no change.
5. A touch-point table: adapter feature -> files -> what a per-browser path must supply.

Output: `docs/research/audit/14-agent-adapter-browser-assumptions.md`. Budget: one working pass;
end DONE even if partial, listing gaps. Stop rule: stop when the report is written; if blocked,
send STUCK to parent with the exact error text, never a summary.
