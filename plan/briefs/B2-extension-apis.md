# B2 — Cross-browser extension architecture

MODE: research only. Read-only on this machine. You write exactly one file and touch nothing else.

## Why
The Handcium extension must load in Chromium, Gecko and WebKit browsers and detect which one it is
running in, then pick its own adapter. This brief collects the exact deltas so that layer is designed once.

## Answer
### 1. Packaging deltas
Manifest shape per browser: MV2 vs MV3, `background.scripts` vs `background.service_worker`,
`persistent`, `browser_specific_settings` vs `applications`, `host_permissions`, `action` vs `browser_action`.
State which browsers accept which, with the version number where the rule changed.

### 2. API availability matrix
One table, API down the side, browser across the top, for at least:
`debugger`, `tabs`, `scripting` vs `tabs.executeScript`, `webRequest` (blocking), `declarativeNetRequest`,
`cookies`, `proxy`, `downloads`, `alarms`, `storage.session`, `sidePanel`, `offscreen`, `nativeMessaging`,
`runtime.getBrowserInfo`, `runtime.getPlatformInfo`, `identity`.
Mark each cell works / missing / partial, and for every missing one name the replacement or say there is none.

### 3. Native messaging exactly
The 4-byte length-prefixed framing, host-manifest JSON schema, and the **real file path per OS per browser**
(macOS `~/Library/Application Support/.../NativeMessagingHosts`, Linux `~/.config/...`, Windows registry key).
Include: Chrome's per-message size limit, what happens if the host writes to stderr, `allowed_extensions`
(Gecko) vs `allowed_origins` (Chromium) and how Safari's manifest differs, and how the extension id is formed
in each (Chromium key hash, Gecko id, Safari bundle id).

### 4. Safari specifically
`xcrun safari-web-extension-converter`, App Extension signing, the "Allow unsigned extensions" developer
switch, whether `chrome.debugger` has any equivalent on Safari, and what a page-driving product is left with.

### 5. Detecting the host browser at runtime
Compare `browser.runtime.getBrowserInfo` (Gecko only), `navigator.userAgentData`, plain UA string, and pure
capability probing (test for a function's existence). Say which is reliable, which is spoofable, and which
breaks on forks. Give the decision rule you would trust.

### 6. What shipped products do
Read the actual manifests of Bitwarden, 1Password, KeePassXC-Browser, Dark Reader and uBlock Origin Lite,
and note how each handles the three engines.

## Output
`/Users/jay/Development/Projects/PersonalProjects/handcium/research/extension/02-cross-browser-apis.md`

## Rules
- Cite a URL or a file:line in a real repo for every claim. UNVERIFIED beats a guess.
- No code beyond the existing manifests you quote. No plan, no implementation.
- Research brief: do not edit any product file.

## Stop
Reply with a table: the API matrix dimensions covered, what you verified and where, and what stayed UNVERIFIED.
