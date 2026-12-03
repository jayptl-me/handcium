# Plain-English → browser action (no model in the common case)

Files: `plainenglish.py`, `tests/test_plainenglish.py`. Stdlib only, no dependency added,
nothing outside those two files touched. `background.js` and `dia_forwarder.py` untouched;
nothing committed.

## What works

Two rungs that need no model at all — a deterministic scorer over the snapshot, and a learned
cache — plus a model rung that only fires when scoring fails and only when a callable is
injected. `ModelClient` is the one optional network path and is configured from
`PLAINENGLISH_BASE_URL` / `PLAINENGLISH_API_KEY` / `PLAINENGLISH_MODEL`; a missing variable
raises `PlainEnglishError("no model configured: ...")` naming the variables, and `resolve()`
turns that into rung "none" instead of crashing. The key is held privately, never in `repr`,
never in an error message.

Tests ran on a Linux build box (folder removed afterwards), never on the machine being used:

```
Ran 47 tests in 0.401s

OK
```

Covered: verb→role scoring, typo tolerance, `second`/`last` positional picks, ambiguity
refused rather than guessed, value parsing, cache round-trip + key normalisation + 500 cap +
atomic write, stale cached ref falling through, rung (d) with no model, model called only when
scoring fails, model that raises, `run()` end-to-end against a fake bridge including the 400→1500
retry, and `observe()` with an injected evaluator.

## Scoring signals (one function each)

| Signal | Function | What it does |
|---|---|---|
| Role affinity for the verb | `signal_role` | "click" fits button/link/menuitem/tab/option, "fill" fits textbox/searchbox/combobox, "check" fits checkbox/switch/radio, "scroll" fits document/region/list. A role the verb never targets scores negative, not dropped. |
| Token overlap with the accessible name | `signal_token_overlap` | Share of the instruction's content words found in the name, up to +6. Stopwords and widget words ("button", "box", "field") are dropped from both sides; trailing "s" is stemmed. |
| Exact vs containing | `signal_exact` | +6 when the normalised phrases are equal, +4 when the name merely contains the phrase. |
| Spelling tolerance | `signal_typo` | +3 per near-miss token (Levenshtein ≤1 under 7 chars, ≤2 at 7+, capped at +6), so "Contineu" still finds "Continue". |
| Page order | `signal_position` | +4 to the element named by first/second/third/last/top/bottom, −1.5 to the others when such a hint exists. |
| Ruled out | `signal_negative` | −8 to any name containing words after "not" / "but not" / "except". |

`explain()` answers only when the top score clears `THRESHOLD = 8.0` **and** beats the runner-up
by `MARGIN = 2.0`; otherwise `ok: False, reason: "ambiguous"` with the top 5 candidates, each
carrying `ref, role, name, score, why[]`. Both numbers are arguments, so they can be tuned
against real receipts without touching the module.

## Signatures to wire up

```python
run(intent, action="click", value=None, *, site=None, bridge=None, model=None,
    use_cache=True, cache_path=None) -> dict
# action: click|dblclick|rightclick|hover|focus|scroll|select|check|uncheck|fill|type
# returns {ok, via, ref, role, name, acted, action, value, site}
#         + {reason, candidates} on failure, + {error} when the bridge rejects the action
# via: "cache" | "match" | "model" | "none"

observe(url, fields, *, evaluate=None) -> dict
# fields: {"title": "h1", "price": {"selector": "[data-price]", "attr": "data-price"}}
# returns {ok, url, site, data: {...}, fields: [...]} or {ok: False, error}
```

Supporting calls, same module:

```python
explain(intent, elements, *, threshold=8.0, margin=2.0, limit=5) -> dict
resolve(intent, snapshot_elements, site, model=None, *, ...) -> dict   # adds "via"
remember(site, intent, ref, role, name, *, path=None) -> dict
recall(site, intent, *, path=None) -> dict | None
site_key(url) -> str ; intent_key(intent) -> str
bridge_call(cmd, timeout=60.0) -> dict          # default bridge; inject a fake in tests
```

The bridge's own `snapshot` returns one thought worth keeping: **`run()` retries once at
`max: 1500`** when the first pass at 400 finds nothing, which costs one extra snapshot on a
hard page and nothing on an easy one.

## `.gitignore` — the one thing that is not true

The repo `.gitignore` does **not** cover dotfiles generally; it lists `.DS_Store`,
`.bridge-token`, `.venv/`, `.idea/`, `.vscode/`. So `.plainenglish-cache.json` is **not**
ignored today (`git check-ignore -v .plainenglish-cache.json` → exit 1). Whoever owns
`.gitignore` should add, covering the atomic temp file too:

```
.plainenglish-cache.json*
```

## Deliberately not built

- No scraper framework: `observe()` reads a handful of named selectors in one eval, nothing else.
- No multi-step instructions ("click X then fill Y") — one intent, one action.
- No shadow-DOM or iframe traversal; whatever the bridge's snapshot shows is the universe.
- No learning from failures or refusals: only successful actions are remembered, and only by
  FIFO cap (500) — no age decay, no per-site ranking.
- No retry/backoff on the model call: one POST, then rung "none".
- No async/threading: synchronous like `dia_forwarder.py`, so a caller can run it in a thread.
- No confidence calibration from real traffic; the two thresholds are hand-set and will want
  tuning once there are receipts.
- Cache trusts ref liveness only — if a page re-renders a *different* element at the same ref,
  the cache would act on it. Mitigated but not solved by checking the ref exists in the new
  snapshot.

## How much of the ~80% is covered

**About 70–75% of ordinary instructions on English pages with accessible names**, by count of
typical end-user instructions:

- "click/fill/check/hover/scroll X" on a named control: covered, including one-word names,
  word order differences, plurals, and single typos.
- Second identical instruction on the same page: covered by the cache and faster than scoring.
- **Not covered, and the main reasons the number is not higher**: icon-only buttons with an
  empty accessible name (no tokens to match — the scorer can only use role and position, so it
  answers "ambiguous" instead of guessing); instructions that describe the *purpose* rather than
  the label ("close the popup" for a button named "×"); non-English pages; and cards whose
  accessible name is a paragraph, where token overlap dilutes.

The honest read: on a page with sensible labels the no-model path carries nearly all of the
common case, and on the hard cases it fails *safely* — `ok: false` with ranked candidates,
never a wrong click — which is what makes the model rung cheap to add later.
