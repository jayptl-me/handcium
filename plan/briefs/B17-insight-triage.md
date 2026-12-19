# B17 — Fresh-insight staleness triage (2026-12-19)

Parent: /root (Vibe, T3 Code acpRegistry). Mode: READ-ONLY research; verdicts only, nothing
changed. Repo: /Users/jay/Development/Projects/PersonalProjects/HandciumProject/handcium,
HEAD d2fc1e1 on dj/features (all of 18-19 Dec's fixes landed and pushed).

Context: Stitch Loop's fresh insight mining (run 14270f2b) produced 50 insights against the
current upload. Its PREVIOUS rack proved stale (rank 1's "four agent bugs" were already fixed
on 11 Dec) — so every insight here gets the same honesty check before anything is built.

Your assigned insights: listed in your task message (titles + ids).

For EACH: verify against HEAD at file:line whether the claimed defect still exists.
- REAL: the defect is present at HEAD (name the file:line and the exact current code that
  shows it; a probe with `go test -run` is NOT allowed — source reading only).
- ALREADY-FIXED: the defect's fix is already in HEAD (name the fix commit and the line).
- NOT-A-BUG / STALE: the insight misreads the current code or describes removed behaviour
  (name why, file:line).

Verdict format per insight (all fields, no summary without receipts):
`<id-short> | <REAL | ALREADY-FIXED | NOT-A-BUG> | evidence: file:line(s) | one-line why`

Budget: one working pass; DONE even if some are PARTIAL (mark them). Reply DONE with the
verdict block, or STUCK with the exact failing command and error text.
