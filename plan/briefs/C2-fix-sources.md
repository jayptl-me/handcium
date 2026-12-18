# C2-fix — the report is right and unsourced

MODE: correction only. Read-only. Edit exactly one file: your own report.

## The flaw, numbered
1. `/Users/jay/Development/Projects/PersonalProjects/handcium/research/native/09-os-path-permissions.md`
   contains **0 URLs** across 149 lines, while quoting Apple verbatim: `support.apple.com/149699`, guideline
   `2.4.5(i)`, guideline `2.5.1`, the screen-recording consent flow, and the macOS 27.3 rename. A claim with no
   link is unverifiable later, which defeats the point of the file.

Your substance is not in question. The lead independently confirmed the headline: macOS 27.3 does rename the grant
to "System & App Protection Override" with a red warning and the line "your Mac will not be able to protect your
data from <app>", corroborated by TidBITS (2026-12-08), Daring Fireball, and two developer write-ups.

## What to do
Add a `## Sources` section at the end of that one file, and put the URL beside every quoted claim in the two
tables. Cover at minimum: the Apple support article for the 27.3 rename, the App Store guideline 2.4.5 and 2.5.1
pages, Apple's TCC / screen-recording documentation, the `CGEventPost` and `AXIsProcessTrustedWithOptions`
references, and the Freefall `file:line` citations you already use.

Where you relied on a secondary source (Stack Overflow, a forum post, a blog), keep it and label it secondary.

## Rules
- Edit only that file. Add nothing else, delete nothing.
- If a claim cannot be given a source because you reconstructed it, mark it `UNSOURCED` rather than inventing one.

## Stop
Reply with: how many URLs the file now carries, and the count still marked UNSOURCED.
