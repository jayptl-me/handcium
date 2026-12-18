# C2 — What the OS path actually costs the user: permissions, prompts, and distribution

Research only. Sources: Apple developer docs and Apple Support pages (primary), the Freefall clone at
`/Users/jay/.t3/scratch/2026-12-17-handcium-skydive/freefall/` (primary for Freefall's own behaviour,
cited `file:line`), and competitor readmes shipped in the same snapshot. Blogs and forum threads are
secondary and marked. Nothing was run, granted or changed on this machine. Web reads this session:
Apple docs pages, guidelines page, support pages via Firecrawl scrape and web search; the Firecrawl
connector returned no charge line for the 3 scrapes (free-allowance use, unverified otherwise).

---

## 1. The exact permission set

macOS gates every capability the native core needs under TCC (Transparency, Consent, and Control).
One TCC store (`~/Library/Application Support/com.apple.TCC/TCC.db`) holds all grants.

| Capability | TCC permission (macOS name) | Prompt type | Works if denied? |
|---|---|---|---|
| Read the screen (pixels → model frames) | **Screen Recording** (`kTCCServiceScreenCapture`; pane "Screen & System Audio Recording") | One-time system prompt (`CGRequestScreenCaptureAccess()`, or implicitly on first ScreenCaptureKit call). Grant persists; **macOS 15+ sends a monthly reminder** for screen-recording apps with an "Allow For One Month" option (secondary: 9to5Mac, MacRumors — Apple has no doc page for the reminder). App must be **quit and reopened** after the toggle flips (Freefall's own copy says so: `InputReadiness.swift:53-55`). | No frames arrive: ScreenCaptureKit returns no shareable content / no frames (Freefall treats a real frame as the only proof the grant works, `InputReadiness.swift:29-33`). The app can still post events and read the AX tree. |
| Read the accessibility tree (roles, values, frames of other apps' UI) | **Accessibility** (pane "Accessibility"; **macOS 27.3 renames it "System & App Protection Override"** with a red warning — see §2) | `AXIsProcessTrustedWithOptions([kAXTrustedCheckOptionPrompt: true])` shows an alert pointing at System Settings (Freefall calls it exactly this way, `AppState.swift:1617-1619`). One-time; grant persists in TCC; never re-asked unless the app's signature changes. | `AXUIElement*` calls fail (API-disabled errors): no tree, no AX press/type/focus. Freefall holds frames too — its password-masking pipeline needs AX (`InputReadiness.swift:126-128`), so the model sees nothing. Pixel capture alone would still work. |
| Click / type (synthetic events to other apps) | **Accessibility — the same single grant covers all input** (`CGEventPost` and `CGEventPostToPid` are both blocked without it) | No separate prompt: covered by the Accessibility/Override grant above. | Events are **silently dropped** — no error to the caller; the system log shows "Sender is prohibited from synthesizing events" (secondary: Apple Developer Forums, Stack Overflow). Freefall's executor would report `ok: true` while nothing moved, which is why it verifies AX results instead of trusting return codes (`Executor.swift` `axType`/`replaceAll` verify-by-read pattern). |
| Drive an app in the background (no pointer movement) | Same **Accessibility** grant; no extra permission. `CGEventPostToPid` targets one process; `AXUIElementPerformAction` targets one element. | Covered by Accessibility. | Same as above. AX actions and pid events both need the trust; without it nothing reaches the target. |
| Microphone (voice requests) | **Microphone** (`kTCCServiceMicrophone`) | One-time `AVCaptureDevice.requestAccess` prompt. After a denial, **macOS never re-prompts** — the app can only deep-link to Settings (Freefall: `AppState.swift:1607-1612`, `InputReadiness.swift:86-96`). | Voice dies; typed input unaffected. Freefall marks it optional and continues (its onboarding "Continue works without a grant": `Onboarding.swift:12-15`). |
| Apple Events (drive other apps' scripting, e.g. Safari/Chrome tabs) | **Automation** (`kTCCServiceAppleEvents`), one grant **per target app** | One-time prompt naming the target app the first time an Apple Event is sent. | Apple Event sends fail; CoreGraphics paths unaffected. Freefall carries the hardened-runtime entitlement for it but the Executor paths in scope here do not need it (`Freefall.entitlements`: `com.apple.security.automation.apple-events`). |

Notes on recurrence:
- Accessibility and Screen Recording grants are keyed to the app's **code signature**. An ad-hoc-signed or
  rebuilt binary is a different identity each build: macOS keeps the *old* entry and the new build has no
  grant. Freefall ships a whole help flow for exactly this (`InputReadiness.swift:57-63` "staleGrantNote":
  remove the app with −, add this copy with +, quit and reopen).
- There is no time-based re-ask for Accessibility. Screen Recording's monthly Sequoia+ reminder is a
  notification with a review link, not a permission reset; grants persist unless the user revokes.

## 2. What the user actually sees

- **Screen Recording prompt** (macOS 13+): `"[App] would like to record this computer's screen and audio."` —
  macOS 15+ wording: `"[App] wants to directly access your screen and audio."` (Airglide's own readme quotes
  the new wording: readmes/castor639__airglide.md:210: *"the first time, macos asks whether airglide may
  'directly access your screen and audio' ... Airglide takes still pictures only and never records your
  mac's audio"*). The prompt has **no "Allow" button** — it can only "Open System Settings", where the user
  flips a toggle under **Privacy & Security → Screen & System Audio Recording**, then must quit and reopen
  the app.
- **Accessibility prompt**: the app's alert (`kAXTrustedCheckOptionPrompt`) reads approximately
  *"[App] would like to control this computer using accessibility features"* with an **Open System Settings**
  button → **Privacy & Security → Accessibility**, where the user finds the app in a list (or adds it with +)
  and flips its switch. No restart required, but Freefall tells users to toggle off/on or re-add when it
  doesn't take (`InputReadiness.swift:73-78`).
- **macOS 27.3 made the Accessibility grant the scariest prompt on the OS.** The pane is renamed
  **System & App Protection Override** and shows a red warning that the Mac *"will not be able to protect
  your data"* for the top option. Apple's own page (support.apple.com/149699, "If an app asks for Full Disk
  Access or System & App Protection Override on your Mac") describes the choice as **"Bypass System
  Protections"** versus limiting the app per-target with **"Ask First"** or **"At Any Time"** per chosen app.
  Freefall already codes for this rename and steers users to the per-app limit instead of bypass
  (`ControlPermission.swift`: override name, `movesToOverride` at macOS 27.3+, and the per-app note).
- **Any path that avoids Screen Recording entirely?** Yes in principle, no in practice for this product
  class: reading the AX tree needs only Accessibility — roles, values, selected text and element frames are
  all readable with pixels never touched (`CGWindowListCopyWindowInfo` window *names* are a partial
  exception: on recent macOS `kCGWindowName` is redacted without Screen Recording — UNVERIFIED for the
  exact version boundary). What Screen Recording uniquely provides is pixels, and the model in this class
  consumes screenshots. An AX-only mode could: read UI structure, press buttons (`AXPress`), focus and set
  text fields, confirm dialogs — every Freefall "ax-*" path in `Executor.swift`. It could not: see canvas
  apps, verify what the screen shows, or run on apps with no AX support. Freefall requires both grants in
  every mode (`InputReadiness.swift:126-128`) because its pipeline is frame-first; Screen Recording is
  therefore *product-optional, pipeline-required*.

## 3. Distribution and signing

| Distribution | Signing | User steps | Rejection / friction risk |
|---|---|---|---|
| Unsigned / ad-hoc local build | Ad-hoc or no signature | None if built on the same Mac (no quarantine attribute → Gatekeeper never sees it). If the build is **downloaded**, it carries `com.apple.quarantine` and Gatekeeper blocks it — modern macOS shows "damaged / cannot be opened"; the old right-click-Open bypass is gone; the fix is `xattr -d com.apple.quarantine` (DeskDive's docs say exactly this: readmes/lymvista__DeskDive.md:102) or Privacy & Security → "Open Anyway" (Airglide's readme walks it: readmes/castor639__airglide.md:41). | **Every rebuild is a new TCC identity**: Accessibility and Screen Recording must be re-granted after each build (Freefall's staleGrantNote flow, `InputReadiness.swift:57-63`). Synthetic events still work *after* a manual grant — the OS does not require a Developer ID to post events, only the user's Accessibility toggle. |
| Notarized Developer ID (direct download) | Developer ID Application + hardened runtime + secure timestamp; notarization stapled | $99/yr Apple Developer Program (developer.apple.com/programs). User double-clicks, Gatekeeper clears it; **the user still grants Accessibility/Override and Screen Recording manually** — notarization changes nothing about TCC. | Lowest friction available for this class. Signature is stable, so grants survive updates (same Team ID + signing identity). Hardened runtime is mandatory for notarization; Freefall ships it with `com.apple.security.device.audio-input` and `com.apple.security.automation.apple-events` exceptions and **deliberately not sandboxed** (`Freefall.entitlements`: *"posting CGEvents and driving other apps through Accessibility is not possible from the App Sandbox"*). |
| Mac App Store | Developer ID not needed; **App Sandbox mandatory** | Store install. | **Dead end.** Guideline 2.4.5(i) (verbatim): *"They must be appropriately sandboxed"* — and the App Sandbox blocks `AXUIElement` access to other apps and all `CGEventPost*`; no entitlement re-enables it (secondary: Stack Overflow, developer reports). On top of that, guideline 2.5.1 (verbatim): *"Apps should use APIs and frameworks for their intended purposes"* — the clause Apple cites when rejecting apps that use Accessibility for non-accessibility automation. An app whose product is driving other apps cannot ship on the MAS. |
| Hardened-runtime entitlements that matter | `com.apple.security.cs.disable-library-validation` (bundled interpreters — Freefall adds it for ad-hoc brain builds only, `Brain.entitlements`), `device.audio-input` (mic), `automation.apple-events` (AppleScript) | — | Missing audio-input silently breaks the mic under hardened runtime; missing automation.apple-events breaks NSAppleScript sends. |

## 4. The background / pointer-free mode

Freefall's `background` mode (`Executor.swift:44-52`): *"AX first (press, focus, insert text, confirm), else
`CGEventPostToPid` to the target app; the real pointer never moves."* — exactly the cited lines.

- **Does it still need Accessibility?** Yes — both halves of the mode do. AX reads/actions need trust, and
  `CGEventPostToPid` is subject to the same synthetic-event prohibition as `CGEventPost` (§1). No shortcut.
- **Does it still need Screen Recording?** For the permission system: no — posting events and reading AX
  need nothing else. For Freefall's product: yes, in every mode, because the model needs frames
  (`InputReadiness.swift:126-128`); a genuinely pointer-free *and* pixel-free AX-only agent is possible
  (§2) but is not what Freefall ships.
- **Target not frontmost?** Pid events land in the target's queue regardless of focus — that is the mode's
  point — but apps are free to filter them: Chromium/Electron-style apps often only act on events when
  active, which is why Freefall does AX-first and verifies AX writes by read-back instead of trusting the
  post (`Executor.swift` `axType` settle-poll; Cmd+A verified against the field, "A background app can
  ignore posted shortcuts"). AX `AXPress`/focus/value writes are the reliable path; pid keyboard events are
  best-effort. UNVERIFIED per-target behaviour: which real apps filter pid events is empirical.
- **Screen locked?** UNVERIFIED, and the honest answer is "mostly no, quietly": with the screen locked,
  WindowServer stops routing HID synthetic events, the lock screen is what a capture stream sees, and the
  AX tree of normal apps is typically not served. Some pid-targeted keyboard delivery reportedly survives
  lock (secondary: cmux PR, mac-mouse-fix issue) — treat as unreliable. Design rule: a locked Mac ends the
  session; Freefall's Android build even gates "Allow use while locked" behind an explicit setting
  (readmes/colonelpanic8__freefall.md:302), which says how the author thinks about it.
- **What it silently fails to do that real (HID) events do:** no pointer movement means no hover states,
  no tooltips, no hover-revealed controls; no drag across windows (the pointer never travels, and
  Freefall's window-stack click check exists only for drive mode); no reach into UI that only responds to
  real HID input (system-level surfaces: menu bar, Dock, Spotlight — Freefall refuses app/system chords in
  this mode outright, `Executor.swift` `appOnlyChords`); and any app that ignores posted pid events. The
  failure is *silent by design of the OS* (posts report success), which is why Freefall verifies everything
  it can by AX read-back.

## 5. What competitors ask for

| Tool (source) | Permissions requested | Optional / default |
|---|---|---|
| **Freefall** (clone code) | Accessibility/Override, Screen Recording, Microphone, plus Apple Events entitlement | Microphone optional (typed input always works). Onboarding permissions step can be **skipped and passed over** (`Onboarding.swift:12-15`); it names each pane and warns the grant may land on the terminal instead of the app (`InputReadiness.swift:9-12`). |
| **Airglide** (own readme, readmes/castor639__airglide.md) | Screen Recording (only when "screen context" is on — wording "directly access your screen and audio", :210), AX-style control labels (only when "actions" on, :209), mic/dictation | **Both screen context and actions are off by default** — a new model "can only answer in words until you turn them on in settings" (:190), and each action asks **"allow once"** first (:193). The most conservative ask in the class: the scary permissions are opt-in. |
| **DeskDive** (own readme, readmes/lymvista__DeskDive.md) | Screen Recording **and** Accessibility on macOS, both required, documented in its docs/macos.md (:102); ScreenCaptureKit on macOS 14+ | Neither optional; also not notarized — the readme tells users to clear quarantine themselves (`xattr -d com.apple.quarantine`, :102). |

Pattern worth stealing: Airglide defers the two scary grants behind feature switches the user turns on
deliberately, with a per-action "allow once" default; Freefall asks up front but lets onboarding continue
without grants and re-checks on every request (`InputReadiness.blocking`), turning a refused permission
into a named, fixable card instead of a dead app.

## Table one — capability | permission | prompt type | works if denied

(Repeat of §1 for the brief's Stop section.)

| Capability | Permission | Prompt type | Works if denied | Sources |
|---|---|---|---|---|
| Read screen pixels | Screen Recording ("Screen & System Audio Recording") | One-time; Settings toggle; quit+reopen; monthly reminder macOS 15+ | No — no frames; AX+input still work | <https://developer.apple.com/documentation/screencapturekit>; <https://developer.apple.com/documentation/coregraphics/cgrequestscreencaptureaccess>; monthly reminder (secondary, no Apple doc exists): <https://9to5mac.com/2024/08/14/macos-sequoia-screen-recording-prompt-monthly/>, <https://www.macrumors.com/2024/08/15/macos-sequoia-screen-recording-app-permissions/>; Freefall `InputReadiness.swift:29-33` |
| Read AX tree | Accessibility / "System & App Protection Override" (macOS 27.3+) | One-time alert → Settings toggle; never re-asked | No — AX calls fail; pixels+events (without AX verification) still work | <https://developer.apple.com/documentation/applicationservices/axisisprocesstrustedwithoptions>; <https://developer.apple.com/documentation/applicationservices/kaxtrustedcheckoptionprompt>; 27.3 rename: <https://support.apple.com/en-us/149699>; Freefall `AppState.swift:1617-1619` |
| Click / type (synthetic) | Same Accessibility grant | None separate | No — events silently dropped | <https://developer.apple.com/documentation/coregraphics/cgeventpost>; "Sender is prohibited from synthesizing events" (secondary): <https://stackoverflow.com/questions/59146359/cgeventpost-fails-to-deliver-keyboard-events-to-another-process-under-catalina>, <https://developer.apple.com/forums/thread/90838>; Freefall `Executor.swift:44-52` |
| Drive background app (pid events / AX) | Same Accessibility grant | None separate | No | <https://developer.apple.com/documentation/coregraphics/cgeventposttopid>; <https://developer.apple.com/documentation/applicationservices/axuielementperformaction(_:_:)>; Freefall `Executor.swift:44-52` |
| Voice | Microphone | One-time; never re-prompts after denial | Voice only; typed input works | <https://developer.apple.com/documentation/avfoundation/avcapturedevice/requestaccess(for:)>; Freefall `Onboarding.swift:12-15` |
| Apple Events | Automation (per target app) | One-time per target | Apple-scripted paths only | UNSOURCED — no Apple doc page for the Automation prompt verified this session; Freefall `Freefall.entitlements:12` |

## Table two — distribution | signing | user steps | rejection risk

| Distribution | Signing | User steps | Rejection risk | Sources |
|---|---|---|---|---|
| Unsigned local build | Ad-hoc / none | None (same Mac) or quarantine clearing ("Open Anyway" / xattr) + manual Accessibility + Screen Recording grants | Every rebuild loses TCC grants; Gatekeeper blocks downloads | xattr fix and Open Anyway walk (primary, local readmes): `readmes/lymvista__DeskDive.md:102`, `readmes/castor639__airglide.md:41`; stale-grant flow: Freefall `InputReadiness.swift:73-78`. The "damaged / cannot be opened, right-click Open gone" wording: UNSOURCED (no Apple or press URL verified this session) |
| Developer ID notarized | Developer ID + hardened runtime, $99/yr | Open normally; still grants Accessibility + Screen Recording manually | Lowest; stable grants across updates | <https://developer.apple.com/programs/>; <https://developer.apple.com/documentation/xcode/notarizing-macos-software-before-distribution>; Freefall `Freefall.entitlements:10,12` |
| Mac App Store | App Sandbox mandatory | Store install | Absolute: sandbox blocks AX/CGEvent; 2.4.5(i) + 2.5.1 ("APIs for their intended purposes") — not distributable | Guidelines (2.4.5(i) "They must be appropriately sandboxed" and 2.5.1 "Apps should use APIs and frameworks for their intended purposes", verified verbatim on the live page this session): <https://developer.apple.com/app-store/review/guidelines/>; sandbox blocks CGEventPost (secondary): <https://stackoverflow.com/questions/10936028/can-mac-app-store-sandboxed-apps-use-cgeventpost> |

## Verdict — the one permission that is hardest to justify

**Accessibility — which macOS 27.3 now shows as "System & App Protection Override" behind a red warning
that the Mac "will not be able to protect your data" (support.apple.com/149699).** Screen Recording is
scary but familiar (every meeting app asks, and the user has a mental model). The Override grant's default
framing — *Bypass System Protections* — reads exactly like what malware requests, and an agent that clicks
and types is asking for precisely that power. The mitigations that make it defensible are already
proven in the field: Apple's own per-app "Ask First / At Any Time" limit instead of full bypass, Freefall's
verify-by-read-back so a silently dropped event never fakes success, Airglide's off-by-default actions with
per-action "allow once", and a readiness card that names the exact switch when a grant is missing.

## Sources

### Primary — Apple, verified this session

- macOS 27.3 rename to "System & App Protection Override", red warning, "Bypass System Protections" vs
  per-app "Ask First" / "At Any Time": <https://support.apple.com/en-us/149699>
- App Store Review Guidelines — 2.4.5(i) *"They must be appropriately sandboxed"* and 2.5.1
  *"Apps should use APIs and frameworks for their intended purposes"*, both checked verbatim on the live
  page this session (scrape returned no charge line; free-allowance use): <https://developer.apple.com/app-store/review/guidelines/>
- ScreenCaptureKit (screen capture framework; no frames without the grant):
  <https://developer.apple.com/documentation/screencapturekit>
- `CGRequestScreenCaptureAccess` / `CGPreflightScreenCaptureAccess` (screen-recording prompts):
  <https://developer.apple.com/documentation/coregraphics/cgrequestscreencaptureaccess>
- `CGEventPost` (synthetic events, HID stream): <https://developer.apple.com/documentation/coregraphics/cgeventpost>
- `CGEventPostToPid` (pid-targeted events): <https://developer.apple.com/documentation/coregraphics/cgeventposttopid>
- `AXIsProcessTrustedWithOptions` and `kAXTrustedCheckOptionPrompt` (the Accessibility prompt alert):
  <https://developer.apple.com/documentation/applicationservices/axisisprocesstrustedwithoptions>,
  <https://developer.apple.com/documentation/applicationservices/kaxtrustedcheckoptionprompt>
- `AXUIElementPerformAction` (AX actions on elements): <https://developer.apple.com/documentation/applicationservices/axuielementperformaction(_:_:)>
- `AVCaptureDevice.requestAccess(for:)` (microphone prompt):
  <https://developer.apple.com/documentation/avfoundation/avcapturedevice/requestaccess(for:)>
- `CGWindowListCopyWindowInfo` / `kCGWindowName` (window-name redaction without Screen Recording;
  the exact version boundary stays UNVERIFIED as flagged in §2):
  <https://developer.apple.com/documentation/coregraphics/cgwindowlistcopywindowinfo(_:_:)>
- Apple Developer Program ($99/yr) and notarization:
  <https://developer.apple.com/programs/>, <https://developer.apple.com/documentation/xcode/notarizing-macos-software-before-distribution>

### Primary — local clone (file:line receipts)

- Freefall clone at `/Users/jay/.t3/scratch/2026-12-17-handcium-skydive/freefall/`:
  `app/Sources/FreefallCore/InputReadiness.swift` (:9-12, :29-33, :53-63, :73-78, :86-96, :126-128),
  `app/Sources/FreefallCore/Onboarding.swift` (:12-15), `app/Sources/FreefallCore/ControlPermission.swift`
  (:4-23, `overrideName`, `movesToOverride`), `app/Sources/FreefallApp/AppState.swift` (:1607-1619),
  `app/Sources/FreefallClient/Executor.swift` (:44-52, background/drive modes, verify-by-read-back),
  `app/Resources/Freefall.entitlements` (:10, :12), `app/Resources/Brain.entitlements` (:9).
  Spot-re-checked this session: all named paths exist and carry the cited claims; a few line offsets
  have drifted by a line or two (e.g. the quit-and-reopen copy and `staleGrantNote` sit just inside the
  ranges given), the claims themselves are present.
- Competitor readmes at `/Users/jay/.t3/scratch/2026-12-17-handcium-skydive/readmes/`:
  `castor639__airglide.md` (:190, :193, :209, :210 — screen-context/actions off by default, "allow once",
  "directly access your screen and audio" wording), `lymvista__DeskDive.md` (:102 — xattr fix, Screen
  Recording + Accessibility, ScreenCaptureKit 14+), `colonelpanic8__freefall.md` (:302 — "Allow use while
  locked"). All re-checked verbatim this session.

### Secondary (kept and labelled; not Apple)

- TidBITS on the 27.3 rename and warning flow: <https://tidbits.com/2026/12/08/macos-27-3-makes-app-permissions-scarier-and-more-confusing/>
- Developer write-ups on the same rename (St. Clair Software; lapcatsoftware's notes on the pane):
  <https://www.stclairsoft.com/blog/2026/12/14/system-app-protection-override-in-macos-27-3/>,
  <https://lapcatsoftware.com/articles/2026/12/2.html>
- Daring Fireball on the rename: UNSOURCED — cited by the lead's independent confirmation, its URL was
  not captured this session and is not invented here.
- macOS 15 (Sequoia) monthly screen-recording reminder — no Apple doc page exists; press only:
  <https://9to5mac.com/2024/08/14/macos-sequoia-screen-recording-prompt-monthly/>,
  <https://www.macrumors.com/2024/08/15/macos-sequoia-screen-recording-app-permissions/>
- "Sender is prohibited from synthesizing events" (silent drop of synthetic events):
  <https://stackoverflow.com/questions/59146359/cgeventpost-fails-to-deliver-keyboard-events-to-another-process-under-catalina>,
  <https://developer.apple.com/forums/thread/90838>,
  <https://stackoverflow.com/questions/79518299/posting-key-press-cgevent-fails-in-macos-15-sequoia>
- App Sandbox blocks `CGEventPost`/AX to other apps, no entitlement re-enables it:
  <https://stackoverflow.com/questions/10936028/can-mac-app-store-sandboxed-apps-use-cgeventpost>
- Pid-targeted events surviving the lock screen (treat as unreliable, per §4):
  <https://github.com/manaflow-ai/cmux/pull/48207>, <https://github.com/manaflow-ai/cmux/pull/46147>,
  <https://github.com/manaflow-ai/cmux/pull/67565>; the mac-mouse-fix issue named in §4 was not located
  this session — UNSOURCED link.

### Still UNSOURCED (marked rather than invented)

- The Automation (`kTCCServiceAppleEvents`) prompt wording and its Apple documentation page — no URL verified.
- The "damaged / cannot be opened, right-click Open bypass is gone" Gatekeeper wording in §3 — no URL verified.
- The Daring Fireball write-up and the mac-mouse-fix locked-screen issue — referenced but not linked.
- The exact `kCGWindowName` redaction version boundary — kept UNVERIFIED in §2 as before.
