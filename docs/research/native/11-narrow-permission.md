# C4 — Does the narrow permission door exist on macOS 27.3?

Research only, 17 December 2026. Nothing was run, granted or changed; no setting was touched and no
permission was requested. Apple's own pages and release notes come first; forum, vendor and blog
material is labelled **community** or **secondary** where it appears. Anything that only a live Mac
could settle is marked **NOT CONFIRMED BY HARDWARE** rather than guessed.

Sources read this session: Apple Support 149699, the Apple Developer News post of 16 Nov 2026, the
macOS 27.3 release notes, Apple Developer Forums threads 857997 (DTS) and 862005 (DTS), the TidBITS
article of 8 Dec 2026, Daring Fireball of 8 Dec 2026, Recall.ai's developer write-up of 13 Dec 2026,
and the permission pages, issues and code of Mac Mouse Fix, Rectangle, Karabiner-Elements,
Hammerspoon, Raycast, Alfred, Airglide, TeamViewer and the Freefall clone at
`/Users/jay/.t3/scratch/2026-12-17-handcium-skydive/freefall/`.

---

## The headline, before the detail

The brief's premise is half right and the half that is wrong changes the product decision.

macOS 27.3 **did** split the old Accessibility entry in two, and one of the two is called
**Accessibility**. But that new Accessibility list is not a narrower version of the old checkbox. It
is a **closed list for Apple-designated assistive technology**. Everything that used to live in the
old Accessibility checkbox — every automation tool, window manager, keyboard remapper and agent —
moved to **System & App Protection Override**. Apps cannot add themselves to the new Accessibility
list, and Apple's own DTS tells a developer whose app is not assistive technology not to bother
asking ([forums 862005](https://developer.apple.com/forums/thread/862005)).

So the old "Accessibility" checkbox became System & App Protection Override, not Accessibility. The
narrow grant exists; it is simply not open to Handcium.

The genuinely narrow door that *is* open is a different one, inside the Override pane: **Choose
Apps**, which scopes control to named target apps with `Ask First` or `At Any Time` per app. That
path avoids the red "your Mac will not be able to protect your data" sheet. It does not avoid the
grant, the red badge in Settings, or the menu-bar indicator.

---

## 1. What the grants on 27.3 are, exactly

### Naming history

| Version | Pane name | Who was in it |
|---|---|---|
| ≤ macOS 26 Tahoe | **Accessibility** | Every app using the AX API and/or posting synthetic events |
| macOS 27.0 – 27.2 (Golden Gate) | **Device Control and Data Access** | Same apps, renamed pane |
| macOS 27.3 | **System & App Protection Override** | Same apps again — the old checkbox's true successor |
| macOS 27.3 | **Accessibility** (new, separate) | Only apps holding an Apple "Accessibility designation" (screen readers, voice control) |

The rename chain is stated by a shipping vendor's own help page: the permission "is now called
System & App Protection Override… On macOS 27.0 to 27.2 it was called Device Control and Data
Access, and before that, Accessibility" ([Timing](https://timingapp.com/help/accessibility-permission),
community/vendor).

### Apple's own words

Apple Developer News, 16 Nov 2026 ([developer.apple.com/news/?id=oqng0zjk](https://developer.apple.com/news/?id=oqng0zjk)):

> A split of Device Control and Data Access into two settings: (1) System & App Protection Override, and (2) Accessibility

> Developers of apps that use Full Disk Access for disk backup, or the new Accessibility settings to provide assistive technologies, can request entitlements to deliver the same experience for new installations that they offered before macOS 27.3. Currently, known apps aren't affected and will keep the same experience without an entitlement. Additional entitlement details will be available soon.

The macOS 27.3 release notes repeat the split verbatim under **Privacy & Security**
([release notes](https://developer.apple.com/documentation/macos-release-notes/macos-27_3-release-notes)):

> A split of Device Control and Data Access into two settings: (1) System & App Protection Override, and (2) Accessibility

Apple Support 149699, published 16 Nov 2026
([support.apple.com/en-us/149699](https://support.apple.com/en-us/149699)):

> Starting in macOS 27.3, when some apps ask for Full Disk Access or System & App Protection Override, you have the option to choose only specific protected folders or apps for the app to access.

> When you give an app System & App Protection Override, you can choose specific apps for it to control. If you allow it to bypass system protections instead, it can fully control your Mac and apps, which allows it to access all of your data. It can also see every window and app, including ones in the background, and capture every keystroke.

> Allow or not allow the app to have access. This option appears for some apps, such as backup apps that ask for Full Disk Access, and screen readers and voice control tools that ask for Accessibility.

That last sentence is the whole eligibility rule in Apple's own words: the plain "allow or not
allow" experience — the old one — now belongs to screen readers and voice control tools.

### Which one the old checkbox became

**System & App Protection Override.** TidBITS, 8 Dec 2026, which tested the build
([tidbits.com](https://tidbits.com/2026/12/08/macos-27-3-makes-powerful-app-permissions-scarier-and-more-confusing/)):

> Before macOS 27 Golden Gate renamed it Device Control and Data Access, most of these apps lived in a list called Accessibility, so you might expect them to return to the new Accessibility list. Instead, they all move to System & App Protection Override, even though, annoyingly, it was their use of Apple's Accessibility API that put them there.

And on the new list itself:

> Apps can't be added to this new Accessibility list manually. The pane says only apps with an "Accessibility designation," such as screen readers and voice control tools, appear there, and Apple says developers of assistive apps can request an entitlement, presumably that designation. My list is empty.

Two independent shipping-app confirmations of the same fact: Karabiner-Elements' issue tracker —
"Accessibility can't be granted manually on 27.3: there is no way to add an app to that list"
([#4625](https://github.com/pqrs-org/Karabiner-Elements/issues/4625), community) — and Rectangle's
merged permission-screen change, which tells users to add Rectangle under System & App Protection
Override ([PR #2007](https://github.com/rxhanson/rectangle/issues/2007), vendor code).

---

## 2. Capability matrix

Columns are the four states a user can actually be in on 27.3. The brief asked for narrow
Accessibility / broad Override / neither; the **scoped Override** column is added because it is the
only narrow-ish door a third-party app can reach, and collapsing it into "broad" would hide the one
real choice.

| Capability (API) | Narrow **Accessibility** (designated assistive only) | **Override — scoped** (Choose Apps, Ask First / At Any Time) | **Override — bypass** (Override System Protections) | Neither / other pane |
|---|---|---|---|---|
| Read another app's AX tree (`AXUIElementCopyAttributeValue`, `AXObserverAddNotification`) | Yes for a designated app — it keeps the pre-27.3 experience. Exact 27.3 mechanics **NOT CONFIRMED BY HARDWARE** (no non-Apple designated app available to inspect) | Yes, **only** for the chosen target apps. Nested helper bundles must be authorized separately (Recall.ai observed Microsoft Teams vs Microsoft Teams WebView Helper) | Yes, all apps, including background windows | No |
| Perform an AX action / press (`AXUIElementPerformAction`, `kAXPressAction`) | Yes for a designated app (same caveat) | Yes for chosen targets | Yes, all apps | No |
| Write an AX attribute (`AXUIElementSetAttributeValue`, focus, set value) | Yes for a designated app (same caveat) | Yes for chosen targets | Yes, all apps | No |
| Post to the HID stream (`CGEventPost`, global mouse/keyboard, system shortcuts) | Covered by the same Accessibility entry as before — `PostEvent` has always been accounted for under Accessibility, and 27.3 does not "fundamentally change this" (Apple DTS, [forums 857997](https://developer.apple.com/forums/thread/857997)) | **NOT CONFIRMED BY HARDWARE.** Vendor guidance says scoped access means the app "could then only control the apps you choose, and black screen, blocking input and sending system keyboard shortcuts won't work" ([TeamViewer](https://community.teamviewer.com/English/discussion/152496/changes-to-remote-control-permissions-on-macos-27-3), vendor). Whether `CGEventPost` to a *chosen* target succeeds is not documented by Apple | Yes | No |
| Post to one process (`CGEventPostToPid`) | Same as above | **UNVERIFIED.** Target must be one of the chosen apps; the per-target enforcement path for pid events is undocumented | Yes | No |
| Capture the screen (ScreenCaptureKit, `CGRequestScreenCaptureAccess`) | No | No | No | **Screen Recording** grant — unchanged by 27.3 (the 27.3 notes say the changes cover "two APIs: Device Control and Data Access, and Full Disk Access") |
| Read the window list (`CGWindowListCopyWindowInfo`) | Not gated by these grants | Not gated by these grants | Not gated by these grants | Window geometry and owner are unrestricted; `kCGWindowName` is redacted without Screen Recording — version boundary **NOT CONFIRMED BY HARDWARE** |
| Listen to input (event tap, `.listenOnly`) | No | No | No | **Input Monitoring** — separate grant, and on its own it does not permit control (Karabiner: "Input Monitoring alone is not enough", [#4625](https://github.com/pqrs-org/Karabiner-Elements/issues/4625)) |

### The mechanism, from Apple's own engineer

The decisive explanation is Apple DTS on the developer forums, replying to a question about event
taps ([forums 857997](https://developer.apple.com/forums/thread/857997)):

> There's actually a separate TCC service for this, `PostEvent`. … it's always been accounted for under Accessibility, which is a confusing because that means that apps can show up in Accessibility for two entirely different purposes.

> The 27.3 beta changes don't fundamentally change this. The difference now is that Accessibility is reserved for assistive technology products and other products that uses these facilities are listed under System & App Protection Override.

Read that carefully, because it decides the product question: **clicking and typing was never part
of "Accessibility" as a capability — it is a separate TCC service (`PostEvent`) that the OS has
always *displayed* under the Accessibility entry.** 27.3 changed which entry displays it, not what
it is. There is no read-only or "click but don't type" split: Recall.ai's audit confirms Apple
scopes *which apps* an AX client may touch, never *which operations* it may perform
([recall.ai](https://www.recall.ai/blog/ax-app-access), secondary/developer).

Two corroborations that `PostEvent` is its own grant and not implied by Accessibility: a report that
Accessibility granted via MDM "doesn't cover PostEvent" and leaves a stray `kTCCServicePostEvent` row
([forums 858535](https://developer.apple.com/forums/thread/858535), community), and a bug report
where a lost PostEvent consent could not be restored from the UI at all in beta 2 (FB25626409, cited
in [Hammerspoon2 #553](https://github.com/Hammerspoon/Hammerspoon2/issues/553), community).

---

## 3. The prompts, verbatim

### Narrow Accessibility — no warning, no prompt to speak of

There is no scary sheet because there is nothing to grant. For a designated assistive app the user
still gets the plain choice Apple describes: "Allow or not allow the app to have access"
([149699](https://support.apple.com/en-us/149699)). Everyone else never sees this list populated;
TidBITS' list was empty, and Karabiner's reporter found no way to add an app to it. No red warning,
no badge, no menu-bar indicator — because no ordinary app can be there.

### Override — the first dialog

Title and body, as recorded by TidBITS with the dialog on screen:

> Dialog titled "Choose Apps for 'Chess' to Control" with Override System Protections, Cancel, and Choose Apps buttons.

> Apps request to override system protections so they can gain access to all of your data and fully control your Mac.

`Choose Apps` is the highlighted default in the consumer write-up that reproduced it
([wheelclick.app](https://wheelclick.app/learn/system-app-protection-override), secondary).

### Override — the red bypass sheet

Only reached by clicking **Override System Protections**. TidBITS, describing the sheet:

> Warning dialog saying "Your Mac will not be able to protect your data from 'Chess,'" listing five categories of access, each of which must be unlocked before the Allow System & App Protection Override button becomes available.

> Before the Allow System & App Protection Override button becomes available, you must click the red OK button next to each category to unlock it. There's no picking and choosing, and the entire process is exhausting.

The five categories, from Apple's page: *Read, Change, Delete, and Export All Your Data; View Hidden
and Recently Deleted Photos; Browse As You on Websites; Control Your Mac, Apps, and Settings; Monitor
Everything You Do.* Then `Allow System & App Protection Override`, then password
([149699](https://support.apple.com/en-us/149699)). Timing records the sheet's opening line as "macOS
shows a sheet with a red stop sign, which warns that your Mac will not be able to protect your data
from Timing Tracker" ([timingapp.com](https://timingapp.com/help/accessibility-permission)).

### Override — per-use prompt when a target is set to Ask First

> With Ask First, macOS asks "Allow … to temporarily control Safari?" the first time the app reaches into Safari, with Not Now and Allow Until Tomorrow.

([wheelclick.app](https://wheelclick.app/learn/system-app-protection-override), **secondary** — the
only source that reproduces this wording; the "Until Tomorrow" matches Recall.ai's independent
observation that ongoing access starts as a 24-hour grant before it can be set to At Any Time.
**NOT CONFIRMED BY HARDWARE.**)

### The badge that stays regardless

Even scoped, the app sits in that pane under the same label. Daring Fireball, on the release
candidate ([daringfireball.net](https://daringfireball.net/2026/12/macos_27-3_live_activity_protection_override)):

> Every single app in this list has the same warning underneath the app's name, each prefixed by an icon with an exclamation mark in a red stop sign: "Control your entire Mac and all apps."

Daring Fireball's list is apps already granted; whether a **scoped-only** entry shows that same red
badge is **UNVERIFIED**. What is confirmed is the second visible cost: any use of Override privileges
raises a menu-bar Live Activity showing which apps are using them, with a per-app switch to suppress
it that itself requires administrator authentication (same source; also Apple's "transparency
indicator" bullet in the 16 Nov news post).

---

## 4. What decides which grant an app is offered

Not an `Info.plist` key — no such key exists, and Apple names none. Not the API an app calls first:
an app calling `AXIsProcessTrustedWithOptions` with the prompt option lands wherever the system has
already decided it belongs. Four things do decide it:

1. **Prior grant history.** "All app permissions previously granted by users will remain in effect,"
   and "known apps aren't affected and will keep the same experience"
   ([news post](https://developer.apple.com/news/?id=oqng0zjk)). Recall.ai notes the *grant* is
   preserved, not the app, so two users on the same build can see different flows
   ([recall.ai](https://www.recall.ai/blog/ax-app-access)).
2. **Apple's private "known apps" list.** Exempt, undocumented. Apple DTS, asked directly: "Is there
   anything published about how an app is considered 'known'? — No." and there is "no specific
   procedure" to request inclusion ([forums 862005](https://developer.apple.com/forums/thread/862005)).
3. **The assistive-technology entitlement / Accessibility designation.** Requestable, for assistive
   apps only, details "available soon" ([news post](https://developer.apple.com/news/?id=oqng0zjk)).
   The same DTS reply discourages a non-assistive app from even filing: "I can't really recommend
   that given… your app isn't actually an assistive app."
4. **Otherwise: System & App Protection Override, and the user's choice inside it** — `Choose Apps`
   or `Override System Protections` ([149699](https://support.apple.com/en-us/149699)). Apps can also
   be added to that pane by hand with +, which is how most vendors now instruct users
   ([ManyTricks](https://manytricks.com/blog/?p=6769), [TeamViewer](https://community.teamviewer.com/English/discussion/152496/changes-to-remote-control-permissions-on-macos-27-3)).

There is no path by which an app asks for the narrow Accessibility grant. The app never chooses the
pane; Apple's designation does, and failing that, the app is an Override app.

---

## 5. What real shipping apps ask for

| App | Grant on 27.3 | Where I saw it |
|---|---|---|
| **Mac Mouse Fix** | System & App Protection Override — specifically **bypass** | Issue title: "On macOS 27.3, the app requires the System & App Protection Override permission ('Bypass System Protections'); otherwise, it cannot run." ([#2141](https://github.com/noah-nuebling/mac-mouse-fix/issues/2141), vendor tracker) |
| **Rectangle** | System & App Protection Override — steers users to **bypass** | Merged commit: "macOS 27.3 moved the permission Rectangle needs into System & App Protection Override… choosing 'Override System Protections' rather than 'Choose Apps', and confirming each item." ([PR #2007](https://github.com/rxhanson/rectangle/issues/2007)); a user's own report confirms the pane and the disabled Allow button until every item is acknowledged ([#1974](https://github.com/rxhanson/rectangle/issues/1974)) |
| **Karabiner-Elements** | System & App Protection Override | "Karabiner-Core-Service.app appears under System & App Protection Override… Input Monitoring alone is not enough… Accessibility can't be granted manually on 27.3" ([#4625](https://github.com/pqrs-org/Karabiner-Elements/issues/4625)) |
| **Hammerspoon** | System & App Protection Override | Docs still say "System Settings > Privacy & Security > Accessibility" ([hammerspoon.org/go](https://www.hammerspoon.org/go/)), but the project's own issue states "Accessibility for non-assistive apps is now under Privacy & Security > System & App Protection Override" ([Hammerspoon2 #553](https://github.com/Hammerspoon/Hammerspoon2/issues/553)) |
| **Raycast** | Docs say **Accessibility** (pre-27.3 naming). With no designated status published, a fresh 27.3 grant lands in Override; an existing grant persists wherever it was made | "Window Management needs Accessibility access to move and resize windows. Grant it in System Settings → Privacy & Security → Accessibility"; "Switch Windows needs Accessibility access to read and switch between your open windows" ([manual.raycast.com/window-management](https://manual.raycast.com/window-management), [navigation](https://manual.raycast.com/navigation)) |
| **Freefall** (clone, primary code) | System & App Protection Override — and it tracks **one** trust state | `ControlPermission.swift:9` `public static let overrideName = "System & App Protection Override"`; `:11-13` `movesToOverride` at 27.3+; `:23-25` tells the user to "choose only the apps Freefall may control (Ask First or At Any Time) instead of Bypass System Protections". It never references the new Accessibility list, and `AX.swift:189` still checks plain `AXIsProcessTrusted()` — no per-target check anywhere in the tree |
| **Airglide** | Per-action `allow once`, actions off by default | "each one asks 'allow once' first unless you let it run without asking"; "a new model starts with screen context and actions off" (`readmes/castor639__airglide.md` in the skydive snapshot, lines 190 and 193) |
| **Alfred** (bonus) | System & App Protection Override | "Alfred requires System & App Protection Override permissions (previously called Accessibility) to enable snippet expansion, or to simulate key events" ([alfredapp.com](https://www.alfredapp.com/help/getting-started/permissions/system-control/)) |
| **TeamViewer** (bonus) | System & App Protection Override — and explicitly tells users **not** to scope | "Don't click Choose Apps: TeamViewer could then only control the apps you choose, and black screen, blocking input and sending system keyboard shortcuts won't work." ([community.teamviewer.com](https://community.teamviewer.com/English/discussion/152496/changes-to-remote-control-permissions-on-macos-27-3)) |
| **Moom** (bonus) | System & App Protection Override — "you do not want to click the Choose Apps button" for a window manager | ([manytricks.com](https://manytricks.com/blog/?p=6769)) |

The pattern is uniform: **every shipping app in this class landed in Override. Not one of them uses
the new Accessibility list.** The ones that need to reach every app (window managers, keyboard
remappers, remote control, mouse drivers) tell users to take the bypass; the only scoping-friendly
case found is an app that knows exactly which two or three targets it needs — TidBITS' own example is
Dropbox limiting itself to Word, Excel and PowerPoint.

---

## 6. Verdict

**No — on 27.3 the narrow Accessibility grant is closed to any app that is not an Apple-designated
assistive technology, and clicking and typing into another app still requires the System & App
Protection Override grant; the only genuinely narrower door is `Choose Apps` scoping inside that
Override, which avoids the red bypass sheet but not the grant, the red badge or the menu-bar
indicator.**

Strongest single source for the verdict: Apple DTS on
[forums 857997](https://developer.apple.com/forums/thread/857997) — `PostEvent` is its own TCC
service always displayed under Accessibility, 27.3 "doesn't fundamentally change this", and
"Accessibility is reserved for assistive technology products" while everything else is listed under
System & App Protection Override.

### What this leaves for the product decision

- The "small door, no red warning" plan as written does not exist. Accessibility is not available to
  Handcium, and no entitlement request would be honest — DTS says the designation is for assistive
  apps.
- A real middle path does exist: `Choose Apps` with `Ask First` per target. It keeps system
  protections in place for everything else, and it turns the product's first-run into "pick the apps
  Handcium may drive", which is a better story than a red warning — but it costs a per-target setup,
  still shows the app under a scary label in Settings, and raises the menu-bar indicator while it
  works.
- Scoping is not free at the engineering level: nested helper bundles (`Microsoft Teams WebView
  Helper`) are separate targets, and `AXIsProcessTrusted()` collapses to one boolean that can no
  longer answer the question (Recall.ai; Freefall's code has exactly this gap).

### What would change the answer

Only one thing: Apple shipping the assistive-technology entitlement with criteria wide enough to
cover general automation. Apple says details are "available soon"; until a page exists that names the
criteria, treat the narrow door as closed. This is **NOT CONFIRMED BY HARDWARE** in the sense that no
machine here was used — but it is confirmed by Apple's published policy, which is the part that would
have to change.

---

## Sources

| Source | URL | Date | Kind |
|---|---|---|---|
| Apple Support 149699 | https://support.apple.com/en-us/149699 | Published 16 Nov 2026 | Apple, primary |
| Apple Developer News, permission changes | https://developer.apple.com/news/?id=oqng0zjk | 16 Nov 2026 | Apple, primary |
| macOS 27.3 release notes | https://developer.apple.com/documentation/macos-release-notes/macos-27_3-release-notes | 27.3 | Apple, primary |
| Apple DTS on PostEvent and the split | https://developer.apple.com/forums/thread/857997 | 27.3 beta era | Apple engineer, primary |
| Apple DTS on "known apps" and the entitlement | https://developer.apple.com/forums/thread/862005 | 27.3 beta era | Apple engineer, primary |
| `AXIsProcessTrustedWithOptions` docs | https://developer.apple.com/documentation/applicationservices/1459186-axisprocesstrustedwithoptions | current | Apple, primary |
| TidBITS, "Scarier and More Confusing" | https://tidbits.com/2026/12/08/macos-27-3-makes-powerful-app-permissions-scarier-and-more-confusing/ | 8 Dec 2026 | Reporting, tested on a Mac |
| Daring Fireball, Live Activity indicator | https://daringfireball.net/2026/12/macos_27-3_live_activity_protection_override | 8 Dec 2026 | Reporting, RC build |
| Recall.ai, breaking changes to AX APIs | https://www.recall.ai/blog/ax-app-access | 13 Dec 2026 | Developer write-up, tested |
| Karabiner-Elements #4625 | https://github.com/pqrs-org/Karabiner-Elements/issues/4625 | Nov–Dec 2026 | Vendor tracker |
| Mac Mouse Fix #2141 | https://github.com/noah-nuebling/mac-mouse-fix/issues/2141 | Dec 2026 | Vendor tracker |
| Rectangle PR #2007 | https://github.com/rxhanson/rectangle/issues/2007 | 15 Dec 2026 | Vendor code |
| Rectangle #1974 | https://github.com/rxhanson/rectangle/issues/1974 | Dec 2026 | User report |
| Hammerspoon2 #553 | https://github.com/Hammerspoon/Hammerspoon2/issues/553 | Dec 2026 | Community |
| Raycast manual, window management | https://manual.raycast.com/window-management | current | Vendor docs |
| Alfred system-control permissions | https://www.alfredapp.com/help/getting-started/permissions/system-control/ | current | Vendor docs |
| TeamViewer, 27.3 permission changes | https://community.teamviewer.com/English/discussion/152496/changes-to-remote-control-permissions-on-macos-27-3 | Dec 2026 | Vendor docs |
| ManyTricks, approving apps in 27.3 | https://manytricks.com/blog/?p=6769 | Dec 2026 | Vendor blog |
| Timing, the permission's new name | https://timingapp.com/help/accessibility-permission | current | Vendor help |
| wheelclick, Ask First prompt wording | https://wheelclick.app/learn/system-app-protection-override | Dec 2026 | Secondary only |
| Freefall clone, `ControlPermission.swift` | `/Users/jay/.t3/scratch/2026-12-17-handcium-skydive/freefall/app/Sources/FreefallCore/ControlPermission.swift` | snapshot | Primary code |
| Freefall clone, `InputReadiness.swift` | `/Users/jay/.t3/scratch/2026-12-17-handcium-skydive/freefall/app/Sources/FreefallCore/InputReadiness.swift` | snapshot | Primary code |
| Airglide readme | `/Users/jay/.t3/scratch/2026-12-17-handcium-skydive/readmes/castor639__airglide.md` | snapshot | Vendor readme |
