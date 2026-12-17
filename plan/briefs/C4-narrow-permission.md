# C4 — Does the narrow permission door exist on macOS 27.3?

MODE: research only. Read-only. One output file, nothing else touched. Grant no permission, change no setting.

## Why this is the most important open question
macOS 27.3 renamed the broad grant to **"System & App Protection Override"**, behind a red warning reading "your
Mac will not be able to protect your data from <app>". Independent reporting (TidBITS 2026-12-08, Daring Fireball,
two developer write-ups) also says 27.3 introduced a **separate, narrower "Accessibility" permission** beside it.

If the narrow grant is enough to click and type, Handcium asks for the small door and never shows the red warning.
If it is not, the whole OS path is a product decision Jay has to make with his eyes open.

## Answer precisely
1. **What are the grants on 27.3, exactly?** Name each one as it appears in System Settings, what it was called
   before 27.3, and which one the old "Accessibility" checkbox became. Quote Apple's page
   `support.apple.com/149699` and any 27.3 release note.
2. **For each grant, what does it actually permit?** Build a matrix: row = capability (read another app's AX tree,
   perform an AX press, post `CGEventPost` to the HID stream, post `CGEventPostToPid`, capture the screen, read the
   window list), column = narrow Accessibility / broad Override / neither. Mark UNVERIFIED where only a live
   machine could say.
3. **What prompt does the user see for each**, verbatim, and does the narrow one have a warning at all?
4. **What decides which grant an app is offered?** An entitlement, an `Info.plist` key, the API it calls first, or
   the user's choice in Settings? Quote whatever governs it.
5. **What do real shipping apps ask for?** Check Mac Mouse Fix, Rectangle, Karabiner-Elements, Hammerspoon,
   Raycast, Freefall (`/Users/jay/.t3/scratch/2026-12-17-handcium-skydive/`) and Airglide. Say which grant each
   requests and where you saw it (docs, issue, or code `file:line`).
6. **Verdict in one sentence:** can a third-party app that needs to click and type into *another* app work with
   only the narrow grant on 27.3?

## Output
`/Users/jay/Development/Projects/PersonalProjects/handcium/research/native/11-narrow-permission.md`
The capability matrix, the prompt text, then the verdict. Every claim with a URL.

## Rules
- Apple's own pages first; community reports second and labelled. If only a live Mac could answer a row, mark
  NOT CONFIRMED BY HARDWARE rather than guessing.
- Run nothing, grant nothing, change nothing. This machine is not a test rig.

## Stop
Reply with the one-sentence verdict and the single strongest source behind it.
