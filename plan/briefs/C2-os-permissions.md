# C2 — What the OS path actually costs the user: permissions, prompts, and distribution

MODE: research only. Read-only. One output file, nothing else touched.

## Why this decides whether the OS path ships
The native core drives browsers through Accessibility API and synthetic events. On macOS that means the user
grants **Accessibility** and **Screen Recording**, which are the two scariest prompts the OS has. Freefall ships
this, so it is possible; the question is what it costs in trust and what breaks when a permission is refused.

## Answer
### 1. The exact permission set
For each capability (read the screen, read the accessibility tree, click, type, drive an app in the background),
name the TCC permission macOS requires, whether the prompt is one-time or recurring, and what the app can still
do when it is denied. Cite Apple's docs (TCC, `AXIsProcessTrusted`, ScreenCaptureKit authorisation).

### 2. What the user actually sees
The literal prompt text and the pane (System Settings → Privacy & Security → …). Is there any path that avoids
Screen Recording entirely — for example accessibility-tree-only operation with no pixels? Say which capabilities
can work with Accessibility alone.

### 3. Distribution and signing
- Unsigned local build: what does Gatekeeper do, and can it post synthetic events at all?
- Notarised Developer ID build: what does it cost (Apple Developer Program), and what does the user still have to grant?
- Mac App Store: is an app that posts synthetic events to other apps even allowed? Quote the guideline.
- Hardened runtime and the entitlements that matter.

### 4. The background / pointer-free mode
Freefall has a `background` mode that posts `CGEventPostToPid` without moving the real pointer
(`Executor.swift:49-52` in the clone at `/Users/jay/.t3/scratch/2026-12-17-handcium-skydive/`). Answer:
- does that mode still need Accessibility? Screen Recording?
- does it work when the target app is **not frontmost**, and when the screen is **locked**?
- what does it silently fail to do that a real event does?

### 5. What competitors ask for
List the permissions Freefall and two other tools in that class request, from their own docs or code, and say
which they mark as optional.

## Output
`/Users/jay/Development/Projects/PersonalProjects/handcium/research/native/09-os-path-permissions.md`
Table one: capability | permission | prompt type | works if denied. Table two: distribution | signing | user steps | rejection risk.

## Rules
- Apple's developer docs are the source. A blog is secondary and marked.
- This is a research brief: run nothing, grant nothing, change no setting on this machine.
- UNVERIFIED beats a guess.

## Stop
Reply with the two tables and the one permission that is hardest to justify to a normal user.
