# What a Chrome MV3 extension can actually do concurrently

Read-only research, 28 Nov 2026. Sources are the Chrome extension docs and Chromium source read
today. Nothing here was measured on Jay's Dia; every claim is either a doc statement, a source
line, or marked UNVERIFIED.

Chromium source was read from the `chromium/chromium` GitHub mirror of
`chrome/browser/extensions/api/debugger/debugger_api.cc` (main). Line numbers are not given
because the mirror moves; function names are, so the exact code can be re-found.

---

## Table: capability | allowed? | limit | source

| Capability | Allowed? | Limit / condition | Source |
|---|---|---|---|
| One extension attached to **many tabs** at once | **Yes** | No documented cap. "Use `chrome.debugger` to attach to **one or more tabs**"; the `Debuggee` identifier carries `tabId`, and events are routed back by `tabId` | https://developer.chrome.com/docs/extensions/reference/api/debugger |
| Scope of `chrome.debugger.attach({tabId})` | **Per tab** | A session is identified by `tabId`, `extensionId` or `targetId` — never "the extension". Each tab is its own CDP session; `sendCommand` takes the same identifier every call | https://developer.chrome.com/docs/extensions/reference/api/debugger (`Debuggee`, `DebuggerSession` types) |
| Two debuggers on the **same tab** (another extension, or DevTools) | **No** | Error text is literally `"Another debugger is already attached to the <tab> with id: <N>."` One `DevToolsAgentHostClient` per target; `agent_host_->AttachClient()` fails for the second | `debugger_api.cc`, `kAlreadyAttachedError`, `ExtensionDevToolsClientHost::Attach` |
| Attaching while **DevTools is open** on that tab | **No** | "Fired when browser terminates debugging session for the tab … when either the tab is being closed or **Chrome DevTools is being invoked for the attached tab**" | debugger doc, `onDetach` |
| `chrome://`, `devtools://`, other extensions' `chrome-extension://` pages | **No** | `ExtensionMayAttachToURL()` rejects anything `permissions_data()->IsRestrictedUrl()` calls restricted; another extension's scheme fails with `kCannotAccessExtensionUrl` unless `--extensions-on-chrome-urls` | `debugger_api.cc`, `ExtensionMayAttachToURL` |
| `file://` pages | **Only with the user's toggle** | Blocked by `kFileUrlsRequireFileAccess` unless "Allow access to file URLs" is on for the extension | `debugger_api.cc`, `ExtensionMayAttachToURL`; https://developer.chrome.com/docs/extensions/develop/concepts/declare-permissions |
| A tab whose **subframe** is restricted | **No — the whole tab is vetoed** | `ExtensionMayAttachToRenderFrameHost()` walks `ForEachRenderFrameHostWithAction` over the target's frame tree and returns `false` (with `kStop`) if *any* frame is WebUI, a PDF process, a privileged WebContents, or a restricted URL | `debugger_api.cc`, `ExtensionMayAttachToRenderFrameHost` |
| Frame types that specifically block: WebUI, PDF, privileged WebContents | **No** | `rfh->GetWebUI()` → `kCannotAccessChromeUrl`; `rfh->GetProcess()->IsPdf()` → `kRestrictedError`; `WebContents::IsPrivileged()` → `kCannotAccessPage`. Note the PDF *extension* frame is skipped when it is only an ancestor, but a direct attach to the PDF content frame is refused | `debugger_api.cc`, same function |
| Tabs showing a security interstitial (cert error, SSL block) | **No** | `SecurityInterstitialTabHelper::IsDisplayingInterstitial()` → `kRestrictedError` | `debugger_api.cc`, `ExtensionMayAttachToWebContents` |
| Enterprise-blocked hosts (`runtime_blocked_hosts`) | **No** | Attach fails: "This page cannot be scripted due to an ExtensionsSettings policy." An attached tab that navigates to a blocked host is detached | debugger doc, "Enterprise policy restrictions" |
| The veto's reach: **per tab or global?** | **Per tab** | The check runs against the target tab's own frame tree and profile. There is no extension-wide flag: one refused tab does not stop attachments to other tabs, and the same extension can be attached to tab A while refused on tab B | `debugger_api.cc`, `ExtensionMayAttachToWebContents` → `ExtensionMayAttachToRenderFrameHost` |
| MV3 service worker lifetime | **Short** | Terminated after **30 s idle**; a single request/event taking **over 5 min**; or a `fetch()` whose response takes **over 30 s** | https://developer.chrome.com/docs/extensions/develop/concepts/service-workers/lifecycle |
| An **active debugger session keeps the worker alive** | **Yes, Chrome 118+** | "Active debugger sessions created using the `browser.debugger` API now keep the service worker alive." Source uses `IncrementServiceWorkerKeepaliveCount(..., kDoesNotTimeout)` — no timeout while attached | lifecycle doc; `debugger_api.cc`, `ExtensionDevToolsClientHost::Attach` |
| Two async commands running "at once" in the worker | **Interleaved, never parallel** | One JS thread: handlers interleave only at `await`. No documented cap on in-flight async work. The real ceilings are the 5-minute per-request and 30-second fetch timers above | lifecycle doc (no concurrency statement exists; the single-thread fact is the JS model) — the *absence* of a concurrency cap is UNVERIFIED by any doc |
| `chrome.offscreen` as a place to hold state | **Yes, one only** | "an installed extension can only have **one** open at a time" (plus one per profile in split-incognito). `runtime` is the only extension API available inside it. URL must be a bundled static HTML file | https://developer.chrome.com/docs/extensions/reference/api/offscreen |
| `Worker` / `SharedWorker` inside the extension | **Only from a document, not from the worker** | The offscreen API ships a `"WORKERS"` reason: "the offscreen document needs to spawn workers" — that is the supported route. A service worker cannot itself construct a `Worker` (HTML spec restriction, not a Chrome one) | offscreen doc, `Reason` enum; the spec restriction itself is UNVERIFIED against a doc read today |
| Several `host_permissions` for localhost ports | **Yes** | Port is optional in a match pattern and "by default, this is treated as a wildcard with the same behavior as `:*`". `http://localhost/*` "Matches any localhost port"; `http://127.0.0.1/*` "match all ports unless an explicit port is specified" | https://developer.chrome.com/docs/extensions/develop/concepts/match-patterns |
| Pinning to **one** port (least privilege) | **Yes** | The grammar is `<scheme>://<host>:<port>/<path>`, so `http://127.0.0.1:9777/*` is a legal explicit-port pattern. No port *range* syntax exists — a range means one entry per port | match-patterns doc |
| Granting host access **at runtime** instead of at install | **Yes** | `optional_host_permissions` + `permissions.request()`, so the user approves the port when the bridge exists rather than at install | https://developer.chrome.com/docs/extensions/develop/concepts/declare-permissions |
| Discovering the bridge's port at runtime | **No API** | There is no extension API to enumerate listening localhost ports, and match patterns cannot be enumerated either. Probing `/health` across a known range, or a fixed port plus a lockfile, are the only routes. This is an *absence* of API — UNVERIFIED as a documented statement | — |
| Two extensions in one browser: `chrome.storage` | **Separate** | Storage is per extension ("an extension-specific way to persist user data"); areas are keyed to the extension's own id | https://developer.chrome.com/docs/extensions/reference/api/storage |
| Two extensions in one browser: debugger sessions | **Separate, but mutually exclusive per tab** | Each extension has its own client host; a second extension on the *same* tab loses with `kAlreadyAttachedError`. Different tabs, no collision | `debugger_api.cc` |
| `chrome.scripting.executeScript` on many tabs | **Yes, one tab per call** | `InjectionTarget.tabId` is required and singular. `allFrames`/`frameIds` fan out **within** one tab; results come back one entry per frame, main frame first, rest in non-deterministic order. No documented concurrency cap | https://developer.chrome.com/docs/extensions/reference/api/scripting |
| `executeScript` per-tab serialisation | UNVERIFIED | The docs state no per-tab queue or concurrency limit. Do not assume injections into the same tab are ordered | scripting doc (absence only) |
| Arc / Dia (Chromium forks) changes to any of the above | **UNVERIFIED** | No authoritative doc found. A fork can change anything the source allows — notably the sidebar/pinned-tab model and its own internal pages, both of which land in the frame-tree veto above. Treat every row here as "true unless Dia proves otherwise", and test on Dia rather than arguing from Chrome | — |

### Two extra source facts worth carrying into the design

1. **One infobar, all sessions.** Attach shows a browser-wide "«Extension» is debugging this browser"
   infobar. `ExtensionDevToolsInfoBarController::OnInfoBarActionInternal()` moves *every* active host
   into `WarningUiDestroyed()` — i.e. one click on that one bar cancels **all** attachments at once,
   with detach reason `canceled_by_user`. For a multi-lane design that is a single point of failure
   for every lane simultaneously.
2. **Worker targets inherit the parent's veto.** For dedicated/shared workers, the source checks the
   parent target recursively (`ExtensionMayAttachToAgentHost`), and blocks a worker whose parent
   cannot be verified and whose URL is empty. So a worker spawned by a restricted page is refused too.

---

## Design constraints we must respect

1. **One extension, many tabs is fine.** Drop the single global `attachedTabId`; make attachment state a map keyed by `tabId` — the platform already models it that way.
2. **Never two owners of one tab.** Attaching is exclusive per tab. Two lanes on the same tab must be refused by us with a clear error, not by the platform after a failed attach.
3. **DevTools open on a tab evicts us.** Treat "Another debugger is already attached" and an `onDetach` with reason `canceled_by_user` as a normal, recoverable event per lane, never as a fatal error for the extension.
4. **A single restricted subframe vetoes the whole tab.** A tab that looks attachable can be refused because of one ad iframe on a `chrome-extension://` or PDF frame. The error must say *which* URL was refused (`ExtensionMayAttachToURL` fills `error`), or every lane will chase ghosts.
5. **The veto is per tab, so lanes do not poison each other** — except through shared code that caches a failure globally. Do not memoise "attach is broken" across tabs.
6. **`chrome://`, `devtools://`, PDF viewer, other extensions' pages and certificate-error tabs are permanently unattachable.** Filter them out of lane tab selection the way `list_tabs` already filters `chrome://`.
7. **One infobar cancels everything.** Assume Jay can kill all lanes with one click; make re-attach automatic and idempotent per lane.
8. **An active debugger session is also a keepalive** (Chrome 118+), so the worker stops dying while any lane is attached — but it still dies 30 s after the last detach. Never rely on in-memory state across a gap with zero attachments.
9. **The 5-minute request and 30-second fetch ceilings are the real concurrency limits**, not any worker "slot" count. A long-poll held open must stay well inside 30 s per fetch (the 40 s abort in `background.js` is already outside the doc's 30 s fetch rule — see the note below).
10. **`chrome.offscreen` holds exactly one document**, so it can be a single coordinator or a single worker host, never one per lane. Anything per-lane must be a `Map` inside that one document or in `storage.session`.
11. **A `Worker` is available only from a document** — the offscreen document with reason `WORKERS` is the supported place. A second thread of execution is therefore possible, but it costs the single offscreen slot.
12. **Do not design port discovery.** There is no API. Either pin the bridge port in the manifest (`http://127.0.0.1:9777/*`) or declare a small explicit set and probe `/health` in order.
13. **Pin the port in `host_permissions` rather than using `http://localhost/*`** — the wildcard-port pattern is the least-privilege failure mode here, and an explicit port is legal in the grammar.
14. **`optional_host_permissions` + `permissions.request()`** is the honest path if the port can change: the user approves the port the bridge actually used, instead of granting every port up front.
15. **Fan out `executeScript` ourselves, one call per tab.** There is no "all tabs" target, and no documented ordering guarantee even within a tab — so sequence steps inside a lane, parallelise only across lanes.
16. **Treat every row above as "true on Chrome, unproven on Dia".** Dia is a fork; its own internal pages and sidebar tabs are exactly the kind of surface the frame-tree veto refuses.

---

## The fact most likely to change our design

**The debugger veto is per tab, not per extension — but it is decided by the whole frame tree of that
tab, and one browser-wide infobar click cancels every attachment at once.** So the platform already
supports N concurrent lanes on N tabs; what it does *not* give us is isolation between them. The
design must make each lane's attachment independently recoverable, and must never assume that
"attached" survives the user touching one dialog.
