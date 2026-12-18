# Why isn't jayguard Gatepost yet? — answered 17 Dec 2026

**Short answer: it is. It was renamed to Gatepost on 15 Dec, and then you switched the guard class off.**

## What is actually true, verified at source

| Claim | State |
|---|---|
| jayguard → Gatepost was a rename, not a fork | **true.** Commit `6c38c24`: "Recover the guard multiplexer source as Gatepost: cmd and hookkit restored from guard-fix, module and binary renamed gatepost, no behaviour change" |
| The Gatepost source is kept | **true** — in `~/.agents` git, branch `main`, 597 files |
| The live tree cannot build | **true** — the untracked working copy under `~/.agents/hooks/go/jayguard` has an empty `cmd/` and no `hookkit/` |
| `a3-work/go` is the Gatepost tree | **false** — it is the complete *jayguard* module |
| Gatepost is disabled on purpose | **true, and by your order.** `DECISIONS.md:1355` (16 Dec 08:07Z): "gatepost-off 'I did it, keep it off' (reason owed) … Lead does not re-enable it." `:1537` (17 Dec): "keep Gatepost disabled until he re-enables the guard class" |

## So what is pending

Nothing on the rename. Three real items:

1. **A rebuild path that works.** The live working tree lost `cmd/` and `hookkit/`; until that is restored from
   `~/.agents` git, nobody can rebuild the guard even if you say go.
2. **Your word.** The guard class stays off until you re-enable it. No agent may turn it back on.
3. **Two live breakages that are not about the rename.** Codex calls `jayguard run presence@SessionStart` and
   `@UserPromptSubmit` (`~/.codex/hooks.json:297`, `:418`) against a binary that has no `presence` check: both
   exit 64 and every prompt runs them for nothing. And the three switches armed on 15 Dec are read by nothing live.

## The delete list, now that source is known to exist

167.4 MiB total — 128.0 MiB of binaries and 39.4 MiB of duplicate source, dead shims and config backups. Because
the source is in git, **the binaries are rebuildable and are not a last copy**. They are safe to delete on your
word; nothing here is deleted.
