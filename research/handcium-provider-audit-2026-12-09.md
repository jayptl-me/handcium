# HANDCIUM provider audit — research notes (2026-12-09)

Question: does the HANDCIUM provider in T3 Code hold up across configs,
startup paths, fresh-process-per-turn behaviour, and model availability
on free versus paid plans? What fixes are needed?

## Sources

- Audit script and report from this session: `/tmp/handcium_provider_audit.py`,
  `/tmp/handcium_provider_audit_report.txt` (stdio ACP probes only; isolated
  `HANDCIUM_STATE_PATH=/tmp/audit-state.json`; no Dia window opened).
- Source catalogues read live from the pages on 2026-12-09:
  `handcium/models/models.go` (ChatGPT 14, Claude 13, Mistral 5, Gemini 4).
- T3 settings and cache on this Mac: `~/.t3/userdata/settings.json`
  (instance `diaAgentLocal`), `~/.t3/caches/diaAgentLocal.json` (36 models,
  status ready, checked 2026-12-09T01:56Z in the audit run).
- Spawn-path configs: `~/Library/LaunchAgents/me.jayptl.dia-bridge.plist`,
  `~/.hermes/config.yaml` (dia MCP server command line).
- Unit tests on mini-arm (Go 1.27.5): full `go test ./...` green for the
  picker union change; `handcium/agent` green for the follow-up fixes.

## Findings

1. Picker served only the probe site's catalog (fixed in 28a2a37): T3
   probes with a site-less session, so Claude/Gemini/Mistral models never
   reached the picker. Now one union list of 36; ChatGPT `auto` reads
   Instant (page default on every plan); locked Claude rows stay listed
   with locked descriptions; page-side switch refuses locked rows.
2. Mode was session-memory only: persisted entry after sets showed
   `mode=None` while site/model/effort persisted. T3 spawns a fresh agent
   process per turn, so Read only could reset to Build.
3. Bare `auto` on a Claude-bound session errored -32602: `auto` is
   ambiguous across catalogues (ChatGPT + Gemini), so the unique-slug
   fallback refused it, even though the picker row is ChatGPT Instant.
4. Adopted `session/resume` deadlocked: `resumeSession` held `s.mu`
   while calling `SessionSite`, which locks `s.mu` itself. First resume
   in a fresh process hung with no reply (live probe timeout).
5. Spawn-path split: launchd bridge and Hermes MCP still spawn the main
   checkout binary path, which a guard SIGKILLs from agent shells (poll
   -9) even for landed-source builds; lane-path binary runs. State files
   diverged (lane 3 sessions, repo 0) because state path follows exe dir.
6. Plan edge cases verified by probe: cross-site prefixed picks bind and
   persist site+model; unique bare slugs rebind; `DIA_SITE` defaults per
   site correct, bogus falls back to ChatGPT; bogus/empty/unknown values
   refused -32602 with the full model list; unknown session -32001.

## Residual uncertainty

- Live Dia picker offers on this account were not re-read during the
  audit (catalogues above are the 2026-12-09 live read). Dynamic
  plan-filtered listing remains a separate decision (audit F4).
- Whether T3 re-sends Mode each turn is unobserved; persistence fix
  removes the dependence either way.
