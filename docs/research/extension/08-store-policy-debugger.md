# 08 — Will the stores accept a `debugger` extension?

Research for brief C1. Mode: research only. Every policy claim below is quoted from the store's own page,
fetched and read **18 Dec 2026**. Anything I could not read at source is marked UNVERIFIED rather than guessed.
No code, no plan.

## The one table

| Store | `debugger` allowed | Conditions | Sideload possible | Risk |
|---|---|---|---|---|
| **Chrome Web Store** | Yes. Never named as forbidden; the API is documented and the MV3 policy names "Debugger API" as an approved way to run remote logic | Narrowest-permission rule, single purpose, no obfuscation, disclosure + Limited Use; every attach shows a Chrome warning bar the user can cancel; review explicitly slower for "dangerous permission requests" and broad host permissions | Yes, hand-loaded: Developer mode → **Load unpacked**. `--load-extension` was removed in Chrome 137. Windows/macOS external installs must come from the store | **High.** Not because `debugger` is banned — because `debugger` + `<all_urls>` + "drive any page" is the narrowest-permission rule's worst case |
| **Microsoft Edge Add-ons** | Yes. `debugger` appears **zero times** in Edge's developer policies — it is not named at all | "only request those permissions that are necessary"; "future proofing" banned; single purpose "narrow functionality"; remote code "requires additional review"; certification up to 7 business days | Yes, documented: Developer mode → **Load unpacked** | **Medium.** Same policy shape as Chrome, stated more explicitly, with a published 7-day certification clock |
| **Opera add-ons** | Probably yes (Chromium engine, runs CRX), but **UNVERIFIED**: Opera publishes no extension policy page I could find, only a Terms of Service behind a login | No published permission rule to quote. Governed by Opera's general Terms of Service | Yes (Chromium behaviour) | **Low policy risk / high process risk.** Moderation reported as very slow; secondary sources only |
| **Firefox AMO** | **No such API.** The `debugger` namespace does not exist in Gecko — there is nothing to allow | n/a for the permission. Separately: add-ons "must be self-contained and not load remote code for execution"; source must be reviewable | Yes, but signing is mandatory: unsigned builds only run in Developer Edition, Nightly or ESR after toggling `xpinstall.signatures.required` | **Blocked.** This architecture cannot be published on Firefox at all |
| **Safari (App Store / outside)** | **No such API** either. Apple documents no debugger namespace | The containing app must pass App Review, or be Developer ID-signed and notarized for outside-App-Store use | Only as an app: 24-hour temporary installs, or "Allow unsigned extensions" which resets on every Safari quit | **Blocked for this design.** Needs a non-CDP implementation plus a signed containing app |
| **Brave / Vivaldi** | Yes, engine-inherited `chrome.debugger` | Install from the Chrome Web Store; no separate vendor policy read. I found no Brave extension store (brave.com/extensions returns 404), but "Brave has no store" is **not proved** — treat as UNVERIFIED | Yes, Chromium developer mode | **Lowest of all.** In practice Chrome's rules are the ones that apply |
| **Yandex** | Engine-inherited (Chromium) | Vendor store exists per our engine matrix; its current submission rules were **not read in this pass — UNVERIFIED** | Yes | Unknown |
| **Samsung Internet** | No debugger documented; extensions are a curated subset approved through Galaxy Store | Vendor-curated API subset | Limited | **Blocked in practice.** Mobile-only, curated, no debugger in the documented set |

**The single biggest rejection risk: not the permission, the pairing.** Chrome's permissions rule says request "the
narrowest permissions necessary"; its review page then singles out "dangerous permission requests" and broad host
permissions as reasons a review runs long and hard. An extension whose stated purpose is driving *any* page on the
user's behalf, holding `debugger` **and** `https://*/*`, asks a reviewer to accept a combination that the policy
text spends its words warning about. That judgement call — not a ban — is what would sink a submission.

## Chrome Web Store

### 1. Is the permission allowed?

There is no Chrome Web Store policy sentence that forbids or specially gates `debugger`. It is a first-class
documented API:

> "You must declare the `"debugger"` permission in your extension's manifest to use this API."
> — [chrome.debugger API](https://developer.chrome.com/docs/extensions/reference/api/debugger#permissions)

The store's permissions policy is a single paragraph, unchanged since 2022:

> "Request access to the narrowest permissions necessary to implement your Product's features or services. If more
> than one permission could be used to implement a feature, you must request those with the least access to data or
> functionality. Don't attempt to 'future proof' your Product by requesting a permission that might benefit services
> or features that have not yet been implemented."
> — [Use of Permissions](https://developer.chrome.com/docs/webstore/program-policies/permissions), page last updated 2022-11-01

The closest thing to explicit sanction is in the MV3 remote-code policy, which names the Debugger API as one of only
two approved routes for running logic from outside the package:

> "Execution of logic from a remote source is permissible only when accomplished through a documented API that
> explicitly allows this practice and the use is inline with the documented purpose of the API... The permitted APIs
> for such remote execution are: **Debugger API**, **User Scripts API**."
> — [MV3 requirements](https://developer.chrome.com/docs/webstore/program-policies/mv3-requirements)

A companion rule closes the door on doing page-driving some *other* way:

> "Extensions must use existing Chrome APIs for their designated use case. Use of any other method, for which an API
> exists, would be considered a violation."
> — [API Use](https://developer.chrome.com/docs/webstore/program-policies/api-use)

**Read together these two are the most useful lines in this whole document for us:** in MV3, `debugger` is the
sanctioned path for executing logic that came from a remote source, and *not* using the existing API is itself the
violation.

### 2. Justification, review step, user warning, trust tier?

- **No separate justification field** is documented for the permission on Chrome's side (Edge has one; Chrome does not
  publish a `debugger`-specific form).
- **A user-visible warning at install time** exists. Chrome's permission list records that `"debugger"` displays:
  > "Access the page debugger backend." and "Read and change all your data on all websites."
  > — [Permissions list](https://developer.chrome.com/docs/extensions/reference/permissions-list)
- **A warning bar at runtime, every session**, which is the harder product problem:
  > "When your extension attaches to a debugging target, Chrome displays a warning bar in every browser window in the
  > current profile. Users can dismiss the bar only by clicking Cancel, which ends the debugging session. The bar
  > reappears when your extension starts another debugging session."
  > — [chrome.debugger API](https://developer.chrome.com/docs/extensions/reference/api/debugger#permissions)
- **No higher trust tier** for the permission is documented. Review is the same system "regardless of the tenure of
  the developer or number of active users".

### 3. Is remote debugging / CDP named as prohibited anywhere?

No. The opposite: Chromium's own security documentation treats website automation as what the permission *is for*.

> "The debugger permission grants an extension with access to the Chrome DevTools Protocol... This allows an
> extension to automate or debug any website, and may extend to driving interactions with that site which are not
> possible using JavaScript on the site itself... Through the use of certain methods in the Chrome DevTools Protocol,
> the debugger API *may* in some cases also sidestep other typical restrictions, such as host permissions or file
> access. This is the reason for the broad security warning associated with the debugger API. The debugger permission
> does not allow automating parts of the Chromium browser unrelated to websites."
> — [Chromium extensions security FAQ](https://chromium.googlesource.com/chromium/src/+/main/extensions/docs/security_faq.md)

The word "automation" does not occur as a prohibition anywhere in the Chrome Web Store program policies — the only
matches on that page are navigation links to ChromeDriver. What *is* prohibited is narrower and specific:

> "Do not facilitate unauthorized access to content on websites, such as circumventing paywalls or login
> restrictions."
> — [Malicious and Prohibited Products](https://developer.chrome.com/docs/webstore/program-policies/malicious-and-prohibited)

CDP domains are deliberately restricted — `Page`, `DOM`, `Runtime`, `Input`, `Network`, `Fetch`, `Emulation`,
`Target` and others are available; browser-internal control is not ([same API page](https://developer.chrome.com/docs/extensions/reference/api/debugger#restricted_domains)).

### 4. Category restriction for a page-driving extension?

One purpose, narrow, honest:

> "An extension must have a single purpose that is narrow and easy to understand. Don't create an extension that
> requires users to accept bundles of unrelated functionality."
> — [Quality guidelines](https://developer.chrome.com/docs/webstore/program-policies/quality-guidelines)

> "Do not post an extension with a single purpose of installing or launching another app, theme, webpage, or
> extension."
> — [Minimum functionality](https://developer.chrome.com/docs/webstore/program-policies/minimum-functionality)

That second line is worth flagging: an extension that exists purely to hand control to a separate local program sits
close to it. The defence is that the extension does the work (CDP driving, DOM reading) rather than merely launching
something else.

### 5. Review time and rejection risk

> "For most extensions, review is completed within a few days, but it can take up to a few weeks... some signals may
> cause the reviewer to examine an extension more closely, including: new developers, new extensions, **dangerous
> permission requests**, significant code changes."
> — [Review process](https://developer.chrome.com/docs/webstore/review-process)

> "Reviews may take longer for extensions that request broad host permissions or sensitive execution permissions, or
> which include a lot of code or hard-to-review code."
> — [same page](https://developer.chrome.com/docs/webstore/review-process)

Obfuscation is disallowed; minification is allowed but slows review. Publishing also requires a one-time registration
fee ([register as a developer](https://developer.chrome.com/docs/webstore/register)) — the page states the fee exists
but not the amount, so I will not quote a number.

### 6. Distribution outside the store

- **Hand-loaded (developer mode):** documented and supported — `chrome://extensions` → "Load unpacked"
  ([load an unpacked extension](https://developer.chrome.com/docs/extensions/get-started/tutorial/hello-world)).
- **Command-line loading is gone:** "we are removing the flag in Chrome 137" — `--load-extension` was "commonly
  abused to load malicious and unwanted software" ([What's happening in Chrome Extensions, June 2025](https://developer.chrome.com/blog/extension-news-june-2025)).
  Practical consequence: an installer cannot preload the extension; a human clicks Load unpacked once.
- **Silent external installs are closed on Windows and macOS:** "As of Chrome 33, no external installs are allowed
  from a path to a local CRX file on Windows... As of Chrome 44, no external installs are allowed from a path to a
  local CRX file on Mac OS." On both, the `update_URL` "must point to the Chrome Web Store", and the user then gets a
  confirmation dialog. Linux still accepts a local CRX or a self-hosted update URL, installed automatically
  ([Other deployment options](https://developer.chrome.com/docs/extensions/how-to/distribute/install-extensions)).
- **Enterprise** can force-install via policy (`ExtensionInstallForcelist` / `ExtensionSettings`), which is the only
  way to reach a managed fleet without a store listing.

**What the user sees when sideloading:** a Developer-mode toggle they must enable themselves, a warning that Chrome is
running in developer mode, and — for unpacked work specifically — no store badge or update path.

## Microsoft Edge Add-ons

### 1. Allowed?

`debugger` is not mentioned anywhere in Edge's developer policies. I grepped the fetched page for the string: **0
matches**, in both the developer policies and the separate Microsoft browser extension policy. Edge is Chromium, so
the API works; the permission is governed only by the generic rule:

> "Your extension must only request those permissions that are necessary for functioning and may not request
> permission for functionalities that go beyond the capabilities required to perform and function as declared.
> Requesting permissions or features solely for the purpose of 'future proofing' is not allowed."
> — [1.6 Permissions, Developer policies for the Microsoft Edge Add-ons website](https://learn.microsoft.com/en-us/legal/microsoft-edge/extensions/developer-policies)

### 2–4. Conditions, warnings, category

> "Your extension must have a single purpose with narrow functionality. For example, your extension cannot function
> as a simple calculator and as a code remote scanner simultaneously."
> — [1.1.1, same page](https://learn.microsoft.com/en-us/legal/microsoft-edge/extensions/developer-policies)

> "The extension should avoid the use of remote code unless absolutely necessary. Remote code requires additional
> review, and might increase certification time."
> — [Publish an extension](https://learn.microsoft.com/en-us/microsoft-edge/extensions/publish/publish-extension)

> "Your extension must not provide unauthorized access to website content, such as by circumventing paywalls or login
> restrictions."
> — [same policies page](https://learn.microsoft.com/en-us/legal/microsoft-edge/extensions/developer-policies)

Edge's submission flow asks for a written single-purpose description and a least-privilege justification, and warns
that inaccurate privacy disclosures "can result in additional review, delayed certification, or rejection"
([publish an extension](https://learn.microsoft.com/en-us/microsoft-edge/extensions/publish/publish-extension)) — that
is the "justification step" Chrome does not publish.

### 5. Review time

> "The certification process can take up to seven business days after you submit the extension."
> — [publish an extension](https://learn.microsoft.com/en-us/microsoft-edge/extensions/publish/publish-extension)

### 6. Outside the store

Developer mode → **Load unpacked** is documented for testing
([Sideload an extension](https://learn.microsoft.com/en-us/microsoft-edge/extensions/getting-started/extension-sideloading)).
For real distribution outside the store, Edge documents self-hosting by setting `update_url` (pointing at the Chrome
Web Store's `clients2.google.com/service/update2/crx` or your own), and enterprise deployment through
`ExtensionInstallForcelist`, block lists and `ExtensionSettings`
([Alternative ways to distribute an extension](https://learn.microsoft.com/en-us/microsoft-edge/extensions/developer-guide/alternate-distribution-options),
[Self-host Microsoft Edge extensions](https://learn.microsoft.com/en-us/deployedge/microsoft-edge-manage-extensions-webstore)).

## Firefox (AMO)

**There is no `debugger` extension API on Gecko, so the question "will AMO accept the permission" cannot arise.**
Primary evidence, both read 18 Dec 2026:

- `mdn/browser-compat-data` has no data file for it: `webextensions/api/debugger.json` → **HTTP 404**.
- MDN's WebExtension API index lists no `debugger` entry (only a "debugging" development topic).

This matches our own engine matrix ([01-engine-matrix.md:38](/Users/jay/Development/Projects/PersonalProjects/handcium/research/browsers/01-engine-matrix.md)),
which records "No `chrome.debugger` namespace at all" for Firefox and notes CDP was removed in Firefox 141.

What AMO *does* police, if a Firefox build were attempted with content scripts instead:

> "Add-ons must be self-contained and not load remote code for execution."
> — [Add-on Policies](https://extensionworkshop.com/documentation/publish/add-on-policies/)

> "Code must be provided in a way that is reviewable... Add-ons are not allowed to contain obfuscated code, nor code
> that hides the purpose of the functionality involved. Minification of code with the intent to reduce file size is
> permitted."
> — [same page](https://extensionworkshop.com/documentation/publish/add-on-policies/)

**Distribution outside AMO is gated by signing, not by policy:**

> "Add-ons need to be signed before they can be installed into release and beta versions of Firefox. This signing
> process takes place through addons.mozilla.org (AMO), whether you choose to distribute your add-on through AMO or
> to do it yourself."
> — [Signing and distribution overview](https://extensionworkshop.com/documentation/publish/signing-and-distribution-overview/)

> "Unsigned extensions can be installed in the Developer Edition, Nightly, and ESR versions of Firefox, after toggling
> the `xpinstall.signatures.required` preference in about:config."
> — [same page](https://extensionworkshop.com/documentation/publish/signing-and-distribution-overview/)

Self-distributed ("unlisted") builds still go through AMO signing and are still reviewable:

> "All add-ons, including self-distributed ones, are subject to be manually reviewed at any time after submission to
> check for compliance with the Add-on Policies."
> — [same page](https://extensionworkshop.com/documentation/publish/signing-and-distribution-overview/)

**What a normal user sees:** developer-only paths are not end-user paths —
> "Note that this is not how end-users should install add-ons in Firefox. End-users install add-ons by downloading
> and opening packaged add-ons that have been signed by Mozilla."
> — [Temporary installation in Firefox](https://extensionworkshop.com/documentation/develop/temporary-installation-in-firefox/) (the extension "stays installed until you remove it or restart Firefox")

Note also the Oct 2026 change on Mozilla's side: a separate
[Add-on Policies for Enterprise](https://extensionworkshop.com/documentation/publish/add-on-policies-for-enterprise/)
now exists, announced in the [Mozilla Add-ons blog, 28 Oct 2026](https://blog.mozilla.org/addons/2026/10/28/introducing-enterprise-add-on-policies/).
I read the page's existence, not its clauses — **UNVERIFIED** whether it enables anything useful for a sideloaded
enterprise deployment, and it does not create a `debugger` API regardless.

## Safari (Safari web extensions)

**No debugger API.** Apple's Safari web extensions documentation lists no such namespace, and our engine research
records the same ([02-cross-browser-apis.md:63](/Users/jay/Development/Projects/PersonalProjects/handcium/research/extension/02-cross-browser-apis.md)).
The WebKit inspector protocol is not exposed to extensions.

**Outside the App Store — yes, for macOS only, and only signed:**

> "If you provide your extension in macOS and don't want to use the Mac App Store for distribution, you can sign and
> notarize your extension's app with a Developer ID to distribute it outside the Mac App Store."
> — [Distributing your Safari web extension](https://developer.apple.com/documentation/safariservices/distributing-your-safari-web-extension)

> "Safari supports distributing a web extension in a macOS app, a visionOS app, an iOS app, or a Mac app created
> using Mac Catalyst."
> — [same page](https://developer.apple.com/documentation/safariservices/distributing-your-safari-web-extension)

There is no Developer ID route for iOS or visionOS: those go through the App Store, TestFlight or ad-hoc signing.

**What "Allow unsigned extensions" actually permits:** it is a developer setting, not a user distribution channel.

> "For security purposes, Safari ignores unsigned extensions by default, so your extension won't show up in Safari
> Extensions preferences."
> — [Running your Safari web extension](https://developer.apple.com/documentation/safariservices/running-your-safari-web-extension)

> "The 'Allow unsigned extensions' setting for Safari resets when you quit Safari; set it again the next time you
> launch Safari."
> — [same page](https://developer.apple.com/documentation/safariservices/running-your-safari-web-extension)

> "Safari removes temporary extensions after 24 hours or when you quit Safari."
> — [same page](https://developer.apple.com/documentation/safariservices/running-your-safari-web-extension)

So a normal Safari user has exactly two doors: App Store, or a Developer ID-signed and notarized app they obtained
some other way. Turning on unsigned extensions means enabling the Develop menu, toggling a box, and re-toggling it
after every quit.

## The MV3 question, and 2026-2027

**Does the `debugger` permission change in MV3?** No change is documented, and the permission is fully alive in MV3:
flat debugger sessions arrived in Chrome 125, and the API page documents MV3 behaviour throughout. Our own shipped
manifest is MV3 with `debugger` in production
([manifest.json](/Users/jay/Development/Projects/PersonalProjects/handcium/extension/manifest.json)). MV2's death is
about `background` pages and packaging, not about this permission.

**Is there an announced restriction for 2026-2027?** One was announced, and it was rolled back:

> "Starting in Chrome 155, Chrome updates how enterprise policy restrictions apply to extensions using the
> `chrome.debugger` API." … "The `chrome.debugger` API grants direct Chrome DevTools Protocol (CDP) access for
> powerful capabilities, including arbitrary script evaluation and network interception. Because CDP operates
> beneath the web platform's origin model, origin-based filtering cannot securely restrict it..."
> — [Stricter enterprise policy enforcement for chrome.debugger in Chrome 155](https://developer.chrome.com/blog/debugger-enterprise-policy-restrictions), published 8 Sep 2026

> "Based on customer feedback, the enforcement of an all-or-nothing enterprise policy for the `chrome.debugger`
> extension API can cause issues in certain environments. While we design a more flexible approach, we have decided
> to roll back this change." … "Personal profiles and unmanaged environments continue to have unrestricted
> `chrome.debugger` access as before."
> — [same post, Update (November 4, 2026)](https://developer.chrome.com/blog/debugger-enterprise-policy-restrictions), and the matching
> [chromestatus entry](https://chromestatus.com/feature/5072259281715200)

Current state: enforcement disabled by default from Chrome 158/159, and rolled back server-side for Chrome 155-158.
Notably the post says the rollback happened *while* "we design a more flexible approach" — so a future, narrower
restriction on `chrome.debugger` is signposted but not specified. **UNVERIFIED**: what that replacement will be, and
whether it will reach unmanaged browsers. Nothing else in the 2026 I/O recap
([What's new in web extensions: I/O 2026 recap](https://developer.chrome.com/blog/extensions-io-2026)) mentions
`debugger` at all.

## Real products that hold `debugger`, today

Store pages do not publish a permission list, and Chrome's CRX download endpoint now answers `204` to non-browser
clients (tested twice, 18 Dec 2026), so "this listing holds `debugger`" cannot be read off the listing itself. What I
did instead: verified the listing exists, then read the product's own published manifest.

| Store | Product | Listing | Manifest evidence |
|---|---|---|---|
| Chrome Web Store | **SuperDuck** (agent side panel) | [detail/komnjkkihimgafgblijcchlgeiogpjgi](https://chromewebstore.google.com/detail/komnjkkihimgafgblijcchlgeiogpjgi) (title read: "SuperDuck - Chrome Web Store") | [`superduck-ai/superduck` chrome-crx/manifest.json](https://github.com/superduck-ai/superduck/blob/main/chrome-crx/manifest.json) — `"name": "SuperDuck"`, `"debugger"` in permissions, `"version": "1.0.4"` |
| Chrome Web Store | **Muse for Chrome: AI Automation & Workspace** | [detail/pjmophmdekhlfclkfjknoeginlmkkbjk](https://chromewebstore.google.com/detail/pjmophmdekhlfclkfjknoeginlmkkbjk) | [`niparato/muse-remote-control-extension` extension/manifest.json](https://github.com/niparato/muse-remote-control-extension/blob/main/extension/manifest.json) — `"debugger"` in permissions, `"version": "2.1.12.5"` |
| Chrome Web Store | **Thunderbit AI Web Scraper** | [detail/hbkblmodhbmcakopmmfbaopfckopccgp](https://chromewebstore.google.com/detail/hbkblmodhbmcakopmmfbaopfckopccgp) | **Secondary**: the vendor's own permission audit says Thunderbit "is the only extension in this set that declares `debugger`" ([thunderbit.com audit](https://thunderbit.com/blog/chrome-scraper-extension-permissions), a vendor blog — no public manifest to confirm) |
| Edge Add-ons | **Agent Browser Bridge** and **Browser for AI Agent – MCP & Skill** | [agent-browser-bridge](https://microsoftedge.microsoft.com/addons/detail/agent-browser-bridge/dfkieodkfepoidihjapiggpjmfapanpd), [browser-for-ai-agent](https://microsoftedge.microsoft.com/addons/detail/browser-for-ai-agent/kgofhkkibnooojbchfppjblmajdcboib) | **UNVERIFIED that these declare `debugger`.** The listings exist and are agent-driving products; Edge shows no permission data publicly and neither has a public manifest I found |
| Firefox AMO | **None can exist** | — | No `debugger` API in Gecko (BCD 404). Any Firefox add-on that "drives pages" does it with content scripts |
| Opera add-ons | **UNVERIFIED** | — | Opera's catalogue carries Chromium-build extensions, and dev docs say "it is possible to run CRX files in Opera" ([dev.opera.com/extensions](https://dev.opera.com/extensions/)), but I could not verify any specific listing's permissions in this pass |
| Safari | **None can exist** | — | No debugger API in Safari web extensions |

What the verified Chrome examples have in common, and what it says about us: they are AI/agent side-panels that hold
broad host access, exactly our shape. Their risk profile is not "banned" — it is "reviewed closely, and shipped".

## Consequences (no plan, just what the sources force)

1. **Chromium is the only place this architecture can exist**, and inside Chromium `debugger` is the *sanctioned*
   route rather than a tolerated one — MV3 names the Debugger API as the approved way to run remote logic, and the API
   Use policy makes any other method the violation.
2. **Firefox and Safari are not "harder"; they are impossible** for a CDP-driven design. Those two need a different
   mechanism (content scripts + `scripting` on Gecko; a signed containing app on Apple), which is a separate product
   decision, not a submission step.
3. **The permission's real product cost is the warning bar**, not the store: Chrome shows it in every window on every
   attach, and the user's Cancel ends the session. That is a first-run experience problem in a shipping design.
4. **Sideloading is a click, not a script**: `--load-extension` is gone (Chrome 137), and on Windows/macOS an external
   install must point at the Chrome Web Store. Anything claiming unattended install on those platforms contradicts
   Chrome's own docs.
5. **The 2026 scare is real but over**: an all-or-nothing enterprise restriction on `chrome.debugger` was shipped in
   Chrome 155 and rolled back in November 2026, with a replacement explicitly still being designed.

## Sources read (all 18 Dec 2026)

Chrome: [debugger API](https://developer.chrome.com/docs/extensions/reference/api/debugger) · [permissions list](https://developer.chrome.com/docs/extensions/reference/permissions-list) ·
[program policies](https://developer.chrome.com/docs/webstore/program-policies) · [use of permissions](https://developer.chrome.com/docs/webstore/program-policies/permissions) ·
[MV3 requirements](https://developer.chrome.com/docs/webstore/program-policies/mv3-requirements) · [API use](https://developer.chrome.com/docs/webstore/program-policies/api-use) ·
[quality guidelines](https://developer.chrome.com/docs/webstore/program-policies/quality-guidelines) · [minimum functionality](https://developer.chrome.com/docs/webstore/program-policies/minimum-functionality) ·
[malicious and prohibited](https://developer.chrome.com/docs/webstore/program-policies/malicious-and-prohibited) · [disclosure requirements](https://developer.chrome.com/docs/webstore/program-policies/disclosure-requirements) ·
[review process](https://developer.chrome.com/docs/webstore/review-process) · [register a developer](https://developer.chrome.com/docs/webstore/register) ·
[other deployment options](https://developer.chrome.com/docs/extensions/how-to/distribute/install-extensions) · [load unpacked](https://developer.chrome.com/docs/extensions/get-started/tutorial/hello-world) ·
[June 2025 extension news](https://developer.chrome.com/blog/extension-news-june-2025) · [debugger enterprise rollback](https://developer.chrome.com/blog/debugger-enterprise-policy-restrictions) ·
[chromestatus 5072259281715200](https://chromestatus.com/feature/5072259281715200) · [I/O 2026 recap](https://developer.chrome.com/blog/extensions-io-2026) ·
[Chromium extensions security FAQ](https://chromium.googlesource.com/chromium/src/+/main/extensions/docs/security_faq.md)

Edge: [developer policies](https://learn.microsoft.com/en-us/legal/microsoft-edge/extensions/developer-policies) ·
[Microsoft browser extension policy](https://learn.microsoft.com/en-us/legal/microsoft-edge/extensions/microsoft-browser-extension-policy) ·
[publish an extension](https://learn.microsoft.com/en-us/microsoft-edge/extensions/publish/publish-extension) ·
[sideloading](https://learn.microsoft.com/en-us/microsoft-edge/extensions/getting-started/extension-sideloading) ·
[alternative distribution](https://learn.microsoft.com/en-us/microsoft-edge/extensions/developer-guide/alternate-distribution-options) ·
[self-host](https://learn.microsoft.com/en-us/deployedge/microsoft-edge-manage-extensions-webstore)

Firefox: [add-on policies](https://extensionworkshop.com/documentation/publish/add-on-policies/) ·
[signing and distribution](https://extensionworkshop.com/documentation/publish/signing-and-distribution-overview/) ·
[temporary installation](https://extensionworkshop.com/documentation/develop/temporary-installation-in-firefox/) ·
[enterprise add-on policies](https://extensionworkshop.com/documentation/publish/add-on-policies-for-enterprise/) · MDN WebExtension API index · BCD `webextensions/api/debugger.json` (404)

Safari: [distributing](https://developer.apple.com/documentation/safariservices/distributing-your-safari-web-extension) ·
[running](https://developer.apple.com/documentation/safariservices/running-your-safari-web-extension) · [App Review Guidelines](https://developer.apple.com/app-store/review/guidelines/)

Opera: [addons.opera.com/developer](https://addons.opera.com/developer/) (login wall) · [dev.opera.com/extensions](https://dev.opera.com/extensions/) · [Opera Terms of Service](https://www.opera.com/terms)
