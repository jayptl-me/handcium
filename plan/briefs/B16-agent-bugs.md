# B16 — Fix agent routing, parsing, locking, and model bugs (2026-12-18)

Source: Stitch Loop solution 115e3871 (workspaces/baceb8eb-855f/insights/be5e2ff6), rank 1 of 117,
taskCreated by the loop. Jay picked the loop rack first.

# Fix agent routing, parsing, locking, and model bugs

## 1. Goal and root cause

-   Root cause: Four localized bugs remain hidden in `handcium/agent` because `Handle` has 5.9% coverage and `conversationForReal`, `siteFor`, `compact`, and state helpers have 0% coverage. `conversationForReal` in `handcium/agent/prompt.go:L182-L184` resolves `siteID` from persisted state but discards it by calling `s.siteFor(sessionID)` in `handcium/agent/agent.go:L675-L693`, which reads only empty in-memory `sess.Site` on resumed processes. `conversationForReal` also calls `loadState` and `saveState` directly in `handcium/agent/prompt.go:L143-L218` without `mutateState` locking from `handcium/agent/state.go:L60-L84`. `parseSlash` in `handcium/agent/commands.go:L55-L71` splits arguments only on ASCII space at line 63, and `currentModel` in `handcium/agent/state.go:L287-L294` passes `nil` to `sessionValue` instead of the stored entry.
-   Goal: Reproduce each defect with a failing offline Go test first, then fix site routing, whitespace slash parsing, locked state updates, and persisted model fallback in `handcium/agent`. Deliver each fix and its matching test suite as a small, single-concern PR against branch `dj/features`.

## 2. Proposed changes

1.  Resolve resumed session sites from persisted state in `handcium/agent/prompt.go` and `handcium/agent/agent.go`
    -   Add a failing offline Go test in `handcium/agent/agent_test.go` that resumes a non-ChatGPT session in a fresh `Server` with a fake `Driver`.
    -   Pass the resolved `siteID` from `SessionSite(sessionID, entry)` into site lookup in `handcium/agent/prompt.go:L182-L184` instead of reading only `sess.Site` via `siteFor` in `handcium/agent/agent.go:L675-L693`.
    -   Ensure `siteFor` (or a helper taking `siteID`) honors `ResolveSite` and falls back to `sites.Get(siteID)`.

2.  Split slash commands on any whitespace in `handcium/agent/commands.go`
    -   Add failing offline Go tests for `parseSlash` and `Handle` with tab-separated and newline-separated commands such as `/plan\ntask` and `/goal\tclear`.
    -   Replace `strings.Index(rest, " ")` at `handcium/agent/commands.go:L63` with `strings.IndexFunc(rest, unicode.IsSpace)` and trim the trailing argument slice.
    -   Add offline tests covering every branch of `Handle` (`/help`, `/read`, `/build`, `/goal`, `/status`, `/compact`, `/plan`, and unknown commands).

3.  Lock all state mutations in `conversationForReal` in `handcium/agent/prompt.go`
    -   Add a failing offline concurrency test that runs `conversationForReal` alongside `stateUpdate` and verifies no session entry is lost.
    -   Wrap session touching, pruning above 20 entries, `site` assignment, and `hands` metadata updates inside one `s.mutateState` call in `handcium/agent/prompt.go:L142-L185`.
    -   Keep `turn.Attach` and `turn.Open` outside the state lock, then record `tabId` (and clear `spoke` after `ErrTabClosed`) through `s.stateUpdate`.

4.  Read stored model entries in `currentModel` in `handcium/agent/state.go`
    -   Add a failing offline Go test where a resumed session has empty `sess.Model` but a persisted `model` entry in `state.json`.
    -   Update `currentModel` in `handcium/agent/state.go:L289-L294` to load `entryOf(s.loadState(), sess.ID)` when `sess` is non-nil and pass that entry to `s.sessionValue(entry, site)`.
    -   Add offline tests for zero-coverage helpers including `compact`, `plain`, `typeShort`, `statusLine`, `notice`, `recoveryNote`, `modeRefusal`, and `setGoal`.

## 3. Blast radius and edge cases

-   Blast radius: Changes stay inside `handcium/agent` (`commands.go`, `prompt.go`, `agent.go`, `state.go`, and package tests) with no wire protocol or external API changes. Existing ChatGPT default routing, `OpenConv` test hook behavior, slash command reply formats, and `state.json` schema must stay unchanged.
-   Edge cases: Handle `ErrTabClosed` during `turn.Attach` when the replacement `turn.Open` also fails so stale `tabId` and `spoke` fields do not leak. Handle unknown or removed model slugs in persisted `state.json` entries by falling back to `defaultModelFor(site)` inside `sessionValue`, and ensure bare `/` or whitespace-only slash inputs still pass through to the model.

## Evidence Sources

- **[conversation_for_real_site_discard]**: https://github.com/jayptl-me/handcium/blob/dj/features/handcium/agent/prompt.go#L182-L184
- **[site_for_in_memory_only]**: https://github.com/jayptl-me/handcium/blob/dj/features/handcium/agent/agent.go#L675-L693
- **[parse_slash_space_split]**: https://github.com/jayptl-me/handcium/blob/dj/features/handcium/agent/commands.go#L55-L71
- **[handle_slash_fallthrough]**: https://github.com/jayptl-me/handcium/blob/dj/features/handcium/agent/commands.go#L74-L151
- **[conversation_for_real_unlocked_state]**: https://github.com/jayptl-me/handcium/blob/dj/features/handcium/agent/prompt.go#L142-L220
- **[mutate_state_locking_contract]**: https://github.com/jayptl-me/handcium/blob/dj/features/handcium/agent/state.go#L60-L84
- **[current_model_ignores_stored_entry]**: https://github.com/jayptl-me/handcium/blob/dj/features/handcium/agent/state.go#L287-L294
- **[resume_session_adopts_without_site]**: https://github.com/jayptl-me/handcium/blob/dj/features/handcium/agent/agent.go#L579-L606
- **[agent_package_coverage_summary]**: /tmp/artifacts/go-coverage-summary.txt (handcium/agent has 45.1% statement coverage and 23 zero-coverage functions on dj/features commit 0512d3b)

## Lane rules

Tests first, owned files only (handcium/agent + its zero-coverage helpers), single-concern
commits targeting dj/features, offline Go unit tests, no push (the lead lands). Grade on a
VM comes after review. Reply DONE with branch, commit shas and exit lines, or STUCK with the
exact failing command and error text.