# Isolating lanes on one browser without losing the logins

Read-only research, 28 Nov 2026. Nothing here was run against a live browser; every claim is
either a vendor's own documentation or a repo's own README. Anything I could not source is
marked **UNVERIFIED**.

## The answer in five lines

1. **Two lanes on two different sites is free.** ChatGPT and WhatsApp are different domains, so
   they never touch each other's cookies. One Dia profile, two tabs, done. That is what dia-mcp
   already does.
2. **Two lanes on the same site with two different accounts is impossible in one profile.**
   Cookies are scoped to the profile (user-data-dir) and the domain, not to the tab. The second
   login overwrites the first; there is no per-tab cookie jar in Chrome or Dia.
3. **The only real separation in Dia is a second Dia Profile.** Dia shipped Profiles in 1.43
   (Aug 2026): separate cookies, history, bookmarks, extensions and Memory, with an optional
   "share data between Profiles" switch that must stay off.
4. **A second Dia Profile breaks the bridge, not the browser.** `tools/bridge.py:192-206` hands a
   command to whichever poller connection asks for it first and carries no profile identity, so
   two profiles polling one bridge get each other's commands.
5. **WhatsApp is the account with a hard ceiling.** Four linked devices plus the phone. A second
   browser session is a second slot, not a clone.

---

## The table

| Primitive | Isolates | Keeps login | Cost | Source |
|---|---|---|---|---|
| Two tabs in one profile (today's dia-mcp) | Per-tab DOM, CDP session, our element refs. **Not** cookies, storage, cache, extensions | Yes — it *is* the login | Zero. But Dia freezes background tabs, so every page tool fronts its tab; two lanes fight for the foreground | `dia-mcp/AGENTS.md` ("Dia freezes background tabs", "every page tool fronts the tab first"); Chromium user-data-dir docs |
| Two windows in one profile | Window layout only. One cookie jar | Yes | Zero | Chromium `user_data_dir.md`: cookies live in the profile directory |
| Incognito / private window | Cookies, storage, cache | **No** — fresh jar, and it dies when the window closes | A login per run; for WhatsApp that burns a linked-device slot every time | Chromium docs; WhatsApp linked-device limits |
| Separate Dia Profile | Cookies, history, bookmarks, extensions, Memory | Yes, permanently, once logged in there | Log in once per site per profile; unpacked extension must be loaded in each profile; needs a second bridge port | Dia 1.43 release notes ("Swipeable Profiles… choose to share data between Profiles"); Dia 1.56 notes; `diabrowser.com/changelog` |
| Separate OS user-data-dir (second Dia/Chromium instance) | Everything above, at OS level | Yes | Chromium refuses two instances on one user-data-dir; a second copy of the app and its updates | Chromium `user_data_dir.md`; Playwright issue #21019 (browser "reuses existing browser") |
| Playwright ephemeral `browserContext` | Cookies, storage, cache, per context | **No** | Login per context, or seed it | `playwright.dev/docs/auth`, `/docs/browser-contexts` |
| Playwright `launchPersistentContext` (own dir) | Full profile, persists to disk | Yes, across runs | **One process per directory.** A second process on the same dir crashes or hangs | Playwright docs, `launchPersistentContext`: "browsers do not allow launching multiple instances with the same User Data Directory"; PR #36007 throws a pretty error on double-open; field report: two agents on one profile crashed Chrome |
| Playwright pointed at the **real** Chrome profile | Nothing — it *is* the real profile | Yes | **Broken by design.** Playwright: "automating the default Chrome user profile is not supported… may result in pages not loading or the browser exiting." Chrome 136+ ignores `--remote-debugging-port` on the default data dir entirely | `playwright.dev/docs/api/class-browsertype`; `developer.chrome.com/blog/remote-debugging-port` (Mar 2025) |
| `connectOverCDP` to a running browser | Nothing — shares every cookie and tab | Yes | Needs `--remote-debugging-port` + non-default `--user-data-dir`, so not the daily profile on Chrome 136+ | Chrome remote-debugging blog post; `q35888/agentic-browser-mcp` README states this trap explicitly |
| `storageState` export/import | A *copy* of cookies, localStorage, IndexedDB (opt-in, `indexedDB:true`), passkeys | Yes, until the token rotates | A live credential file on disk; **not** sessionStorage, extensions, cache or service workers | `playwright.dev/docs/auth`, "Session storage" section |

---

## Question 2, concretely: two accounts of one site, two tabs

**No.** A cookie is keyed by `(domain, path, name)` inside one cookie store, and the cookie store
belongs to the profile directory, not the tab. Both tabs read and write the same `SID`-style
cookie for `chatgpt.com`. Log in as account B in tab 2 and tab 1 is now account B on its next
request — usually on the next navigation or XHR, not on a reload of the tab.

What does *not* save you:

- **Tabs are not containers.** Multi-account containers are a Firefox feature. Chrome and Dia have
  no per-tab cookie partition for ordinary sites.
- **`sessionStorage` and per-tab JS state** are per-tab, but authentication does not live there for
  either site — the session is a cookie (and for ChatGPT, an `__Secure-next-auth` style cookie).
- **Chrome's "site data" partitioning** (`StoragePartition`) partitions third-party frames by
  top-level site. It does not give two top-level tabs of the same site separate jars.

What does save you: a second Dia Profile, a second user-data-dir, or an incognito window (which
loses the login when it closes).

---

## Question 3: WhatsApp Web

- **Limit: four linked devices plus the primary phone.** WhatsApp's own help page: "You can use up
  to four linked devices and one phone at a time" (`faq.whatsapp.com/647349420360876`). Their blog
  confirms the same four when it added companion phones (Apr 2023, `blog.whatsapp.com/one-whatsapp-account-now-across-multiple-phones`).
- **Each browser on each computer is its own linked device.** Three computers running WhatsApp Web
  use three of the four slots. So two browsers = two slots, and both work **at the same time** —
  linked devices are independent endpoints, they do not kick each other out.
- **Exceeding it:** you get a "device limit reached" / "maximum number of devices" message and
  cannot link until you remove one from the phone's Linked devices screen. **Existing devices are
  not logged out by the failed attempt** — the cap refuses the new one, it does not evict an old
  one. (Vendor help pages and the Oct 2026 third-party walkthroughs agree; WhatsApp's page states
  the cap but not the error string, so the wording is **UNVERIFIED**.)
- **Two more limits worth knowing:** linked devices are logged out if the primary phone goes unused
  for about 14 days, and removing a device from the phone logs it out immediately.

So for this project: if Jay already has the phone plus the Mac desktop app plus one browser
session, a second browser session is slot 4 of 4. Check the phone's Linked devices screen before
designing around it.

---

## Question 4: ChatGPT

- **No documented concurrent-session cap for one person.** OpenAI's help pages describe an
  "Active sessions" list you can review and log out individually, and a "Log out of all sessions"
  that takes up to 30 minutes to propagate (`help.openai.com/en/articles/20001257`,
  `/articles/9243857`). They never state a maximum number of simultaneous browser sessions.
  **A hard number is UNVERIFIED — do not invent one.**
- **What is documented and does bite:**
  - Account switching keeps **up to 2 accounts signed in at a time**, only one active
    (`/articles/20001068`). A third account means logging one out.
  - **Device limits** exist but apply to *paid-plan sharing* ("Device limit reached"), not to
    session count (`/articles/20001559`). Signing out does not clear a device limit.
- **Practical read:** a second profile logging into ChatGPT creates a second session that shows up
  in Active sessions. Nothing documented will kick it out. The one real hazard is Jay (or an agent)
  pressing "Log out of all devices", which kills both lanes' sessions for up to 30 minutes.

---

## Question 5: Playwright against the real profile, what actually breaks

1. **The profile lock.** Chromium takes a `SingletonLock` in the user-data-dir. A second launch on
   the same dir does not fail loudly — it hands the URL to the *running* browser and Playwright
   ends up not controlling it (Playwright issue #21019: "If an existing Edge window is open, it
   adds a new about:blank tab to that window"). Playwright now throws a clearer error on a double
   open (PR #36007, merged May 2025), but the fix is still "don't".
2. **`--user-data-dir` conflict when the browser is already running.** Playwright's own docs:
   "browsers do not allow launching multiple instances with the same User Data Directory."
3. **The default profile is unsupported, not just awkward.** "Due to recent Chrome policy changes,
   automating the default Chrome user profile is not supported. Pointing `userDataDir` to Chrome's
   main User Data directory may result in pages not loading or the browser exiting."
4. **Chrome 136+ ignores the debugging flags on the default dir.** `--remote-debugging-port` and
   `--remote-debugging-pipe` "will no longer be respected if attempting to debug the default Chrome
   data directory"; they must be paired with a non-standard `--user-data-dir`. This is the single
   most important fact for any "attach to Jay's real Chrome" design: since Chrome 136 the trick
   stopped working, and the recommended path is Chrome for Testing.
5. **Extensions** load only in a persistent context (a non-persistent `browserContext` cannot load
   them at all). Whether they load headless is version-dependent — **UNVERIFIED** for current
   Chromium.
6. **Dia specifically:** `channel: "chrome"` will not drive Dia. You would need
   `executablePath` pointing at `Dia.app/Contents/MacOS/Dia` and hope Dia accepts Chromium
   automation flags. **UNVERIFIED — and I would not test it on Jay's running browser**, since
   `dia-mcp/AGENTS.md` forbids quitting or relaunching Dia.

---

## Question 6: what real projects do

Two patterns, and neither one does the thing people assume.

**Pattern A — one browser, one cookie jar, tabs owned per agent.** This is the common one.

| Repo | How it avoids collisions | Login |
|---|---|---|
| `maestrojeong/browser-rs-mcp` | `?owner=` / `X-Browser-Owner` header; each agent lists and closes only its own tabs | Shared persistent profile, unchanged |
| `mediar-ai/playwright-mcp-orchestrator` | One Chrome on CDP, one `@playwright/mcp` session per agent, tab-group isolation | "All connections share the same BrowserContext (cookies, logins, storage)" — their words |
| `BUNotesAI/agent-browser-session` | `--tabname` per client: own Page, own CDP session, own snapshot refs | "Cookies, localStorage, browser profile" shared across tabs |
| `q35888/agentic-browser-mcp` | Tool calls serialised; one session per server | `connectOverCDP` to a dedicated Chrome with `--user-data-dir`; a sync script copies cookies in from the daily profile |

**Pattern B — one browser, isolated contexts, logins cloned in.** Cookies are separated; the login
is copied, not shared.

| Repo | Mechanism | Login |
|---|---|---|
| `dgutierrez1/concurrent-playwright-mcp` | One `BrowserContext` per `sessionId`; `browser_save_storage_state` / `storageStatePath` | Cloned per session |
| `scrollDynasty/BrowserMesh` | Non-persistent context per session; `browser_state_save` / `stateId` | Cloned per session |
| `Mokecy/mcp-browser-parallel` | `instance_create(id)` → new context → inject cookies from the logged-in Chrome | "Zero-login clone" — cookies injected |
| `xav-ie/browser-session-mcp` | Session id per agent, saved cookies by name, human login handoff | Cloned / human-linked |

**The finding:** nobody keeps two *different accounts of the same site* alive in one profile. Every
project either owns tabs inside one login, or clones one login into N isolated jars. That is exactly
the boundary this project is up against.

---

## The three ways to give two lanes two sites

### Way 1 — one profile, two tabs, one bridge (what exists)

ChatGPT in one tab, WhatsApp in another, both lanes talking to `127.0.0.1:9777`.

- **True cost:** nothing to build. Lane ownership has to be enforced in the tool surface — an
  agent must be unable to attach to the other lane's tab. `dia-mcp` already has most of this
  (`attach` refuses tabs it did not open unless `force:true`, `list_tabs` marks `ours:true`).
- **The real tax:** Dia freezes background tabs, so every page tool fronts its tab first
  (`AGENTS.md`). Two lanes working in the same second steal focus from each other, and a lane's
  call can time out because the other lane fronted its own tab. This is the honest constraint, and
  it is measured, not theoretical.
- **Risk to the account:** none. One session each, exactly as a human with two tabs.
- **What it cannot do:** two ChatGPT accounts, or two WhatsApp accounts.

### Way 2 — two Dia Profiles, one lane each

Right-click the tab bar → new Profile. Logins, cookies, extensions and Memory are separate;
Settings → "share data between Profiles" must stay **off**.

- **True cost:** four concrete pieces of work.
  1. Log in once per profile per site (a QR scan for WhatsApp, a password + 2FA for ChatGPT).
  2. Load the unpacked extension in the *second* profile too — extensions are per-profile.
  3. **A second bridge, or the bridge learns identity.** As written, `bridge.py` puts a command on
     whichever poller is waiting (`POLLER_CONNS`, `INFLIGHT`, `tools/bridge.py:192-206`); it has no
     notion of which profile or browser a poller belongs to. Two profiles on one bridge means
     commands land in a random one — a silent wrong-tab act, which is worse than a failure.
  4. Lane→profile routing in the MCP layer, so a lane cannot address the other profile.
- **Risk to the account:** WhatsApp spends a second linked-device slot (of four) permanently, and
  the two sessions are independent — removing one on the phone does not touch the other. ChatGPT
  gains a second entry in Active sessions; a "Log out all" takes both down. Neither is a violation;
  both are visible to Jay and should be his call.
- **Verdict:** correct if and only if a lane needs a second *account* of the same site. Otherwise
  it buys nothing and costs a bridge redesign.

### Way 3 — Playwright context per lane, login cloned from the real browser

- **True cost:** a second browser stack beside dia-mcp; cookies copied out of the live profile
  (`Cookies`, `Local State`, and on macOS the Keychain-held key) or a `storageState` file on disk;
  a re-clone every time a token rotates; no extension, no Dia content blocker, no Memory.
- **Risk to the account:** highest. A copied cookie file is a credential at rest — against
  `OWNER.md` rule 25's spirit even when it is gitignored. ChatGPT may treat the new device as
  unfamiliar. WhatsApp cannot be cloned this way at all: the session is not a cookie you can copy,
  it needs a QR link, which is a linked-device slot.
- **Verdict:** do not. It is strictly worse than Way 2 for the same isolation, with a secret on
  disk and a login that expires.

---

## The recommendation I would defend

**Way 1, with lane-to-tab ownership enforced in the tool surface, and focus treated as the shared
resource it is.**

Reasons, in order:

1. The two lanes are on **different domains**. Cookies are per-domain inside a profile, so there is
   nothing to isolate. Building isolation for a conflict that does not exist is the expensive
   mistake here.
2. It costs nothing to the accounts: no extra WhatsApp slot, no extra ChatGPT session, no cookie
   file on disk.
3. The one real constraint is already documented and already handled: Dia freezes background tabs
   and every tool fronts its tab. The fix is a queue in the MCP layer — one lane holds the
   foreground at a time — not a second browser.

Escalate to **Way 2 only when a lane needs a second account of the same site**, and when that day
comes, fix the bridge first: give each extension instance a profile id and route commands by it.
Doing Way 2 before that fix produces silent wrong-tab actions.

**Never Way 3.**

---

## What is not proved here

- I did not launch a second Dia Profile, so "the unpacked extension loads in a second profile" is
  Dia's Chromium inheritance, not a measurement. **UNVERIFIED.**
- I did not test whether Dia accepts `--user-data-dir` on a second instance. **UNVERIFIED.**
- WhatsApp's exact error string at the cap is from third-party walkthroughs; the four-device number
  is from WhatsApp. **String UNVERIFIED, number sourced.**
- ChatGPT has no published concurrency number; I am not supplying one. **UNVERIFIED.**
- Extensions in headless persistent contexts: version-dependent, not checked. **UNVERIFIED.**

## Sources

- Chromium, *User Data Directory* — https://chromium.googlesource.com/chromium/src/+/main/docs/user_data_dir.md
- Chromium, *Creating and Using Profiles* — https://www.chromium.org/developers/creating-and-using-profiles/
- Chrome for Developers, *Changes to remote debugging ports* (17 Mar 2025) — https://developer.chrome.com/blog/remote-debugging-port
- Playwright, *Authentication* — https://playwright.dev/docs/auth
- Playwright, *BrowserType* (`launchPersistentContext`, `connectOverCDP`) — https://playwright.dev/docs/api/class-browsertype
- Playwright issue #21019 (existing instance reuses the profile) — https://github.com/microsoft/playwright/issues/21019
- Playwright PR #36007 (pretty error on double user-data-dir open) — https://github.com/microsoft/playwright/pull/36007
- WhatsApp Help Center, *About linked devices* — https://faq.whatsapp.com/647349420360876
- WhatsApp Blog, *One WhatsApp account, now across multiple phones* (25 Apr 2023) — https://blog.whatsapp.com/one-whatsapp-account-now-across-multiple-phones
- OpenAI Help Center, *Managing active sessions* — https://help.openai.com/en/articles/20001257
- OpenAI Help Center, *Using multiple ChatGPT accounts* — https://help.openai.com/en/articles/20001068
- OpenAI Help Center, *Card and device limits* — https://help.openai.com/en/articles/20001559
- OpenAI Help Center, *Log out of all devices* — https://help.openai.com/en/articles/9243857
- Dia, release notes 1.43 / 1.56 and changelog — https://www.diabrowser.com/changelog, https://www.diabrowser.com/release-notes/context-switching
- `dia-mcp/AGENTS.md` (background-tab freezing, tab ownership) and `dia-mcp/tools/bridge.py:192-206` (poller has no identity)
- Repos: `maestrojeong/browser-rs-mcp`, `mediar-ai/playwright-mcp-orchestrator`, `BUNotesAI/agent-browser-session`, `q35888/agentic-browser-mcp`, `dgutierrez1/concurrent-playwright-mcp`, `scrollDynasty/BrowserMesh`, `Mokecy/mcp-browser-parallel`, `xav-ie/browser-session-mcp`
