# HANDCIUM provider audit — plan (2026-12-09)

Branch: agent/handcium-go (lane). Research:
`research/handcium-provider-audit-2026-12-09.md`.

## Verticals (user-visible behaviour)

1. Picker lists every site's models in T3: ChatGPT bare slugs (auto reads
   Instant), Claude/Gemini/Mistral site-prefixed with site in the name.
   Locked Claude rows stay listed, labelled locked. (28a2a37, landed.)
2. Picking a model on any site binds the thread to that site; the choice
   (site, model, effort, mode) survives the fresh process T3 spawns per
   turn. Bare unique slugs rebind; bare `auto` binds ChatGPT unless the
   session site offers `auto` (Gemini). (ecb0e52 + resume fix, this plan.)
3. Spawn paths outside T3 (launchd bridge, Hermes MCP) point at the same
   binary path T3 uses, so one state file serves every process and no
   spawn hits the guard-killed main-checkout path. (Config edits, no code.)
4. Model list refresh (Jay's pick 9 Dec, option A): `handcium models refresh`
   reads each site's own menu through the Dia bridge, writes a dated cache;
   `session/new` serves the cache over the static catalogs, static as
   fallback. One live read across the four sites proves the 36.

## Horizontals (underneath)

- `handcium/agent/state.go`: `ConfigOptions` union serving, `unionForm` /
  `parseUnionValue` / `pickerName` / `findSiteForSlug`, `sessionMode`
  entry fallback, `currentModel`.
- `handcium/agent/agent.go`: `setModelOption` prefix parsing, persisted
  site+model, persisted mode in both set paths, bare-auto tie-break;
  `resumeSession` deadlock removed (default computed outside `s.mu`).
- Config: launchd plist `ProgramArguments[0]` and Hermes dia MCP command
  repointed main-checkout path -> lane binary path; bridge restarted via
  launchctl kickstart.
- `handcium/models/refresh.go` (new): read each site's menu with the existing
  `Reads`/`Menus` scripts plus `SubmenuExpand` (More/Older models), wait out
  a just-claimed tab until its composer and picker are on screen, keep the
  popup's model rows and drop its controls and notes (radio rows always;
  a plain menuitem only when its name reads like a model — Fable 5.2, a
  locked row with Upgrade, ChatGPT's Default or Instant, a name the build
  knows), treat a submenu as open only when it reveals a row the first read
  did not hold, parse the row's own
  lines into name + description, write a dated cache beside `state.json`
  (`HANDCIUM_MODELS_CACHE` override for tests). ChatGPT's `Default` row is
  `auto` (the picker's Instant).
- `handcium/models/models.go`: `Catalog` serves the cache over the built-in
  list (page order first; curated copy kept for rows the build knows; a
  partial read unions the untouched built-ins; the site default always
  stays selectable); absent or unreadable cache falls back to the built-in
  list entirely.
- `cmd/handcium/models.go`: `handcium models refresh [--json]`, one tab per
  site via the bridge, shows each tab while its picker is read, closes that
  one tab after (never `release`, which is the pre-owner path and would
  close a live agent turn's tab); exit 1 when any site failed or read
  nothing.

## Tests-first / verification

- `TestSessionNewServesCatalog`: union rows, prefixed names, Instant.
- `TestSetModelOptionCrossSiteAndLegacy`: prefixed bind, unique-bare
  rebind, bare-auto bind, unknown refusals, mode persistence, adopted
  resume answers and keeps stored mode.
- Mini-arm: gofmt, `go test ./...` (full) then touched packages; darwin
  arm64 build; checksum-verified install; live ACP probes for picker
  count, cross-site picks, fresh-process mode read-back.
- Refresh: a fake menu reader (no Dia tab) pins parse, merge and fallback;
  a live probe on the installed bytes reads all four pages once and writes
  the cache.

## Landing

Lane commits land by fast-forward on Jay's tap (landing tool). Binary
installs at the lane path until the guard receipts landed builds at the
main-checkout path; same landed code either way.
