# AGENTS.md

Setup instructions for an AI agent. Read this before touching anything.
How this reaches another harness, and a future agent: [REACH.md](REACH.md).

Your job: get `dia-mcp` installed and working on this machine, then prove it with a real
test. The user should end up with an agent that can read and drive their own Dia tabs.

## Guardrails

- Do not quit, restart, or relaunch Dia. This project attaches to the running browser; a
  restart is never required and destroys the user's session.
- Do not read, copy, or upload the user's browsing data. Only touch pages the user asks
  about.
- Ask before editing the agent's own config (Hermes, Claude Desktop, and similar). Show the exact
  block first and let the user paste it.
- One step needs the user's hands: loading the unpacked extension in Dia. Never pretend it
  is done; ask them to do it and wait.
- Point the extension at the folder in place. Unpacked extensions store absolute paths, so a
  later move of this repo breaks the extension until it is removed and re-added.
- **One window, always.** A browser session opens **one** Dia window, puts every page it
  needs in it as a tab, and closes what it opened. `new_window` is **refused** while we own a
  window; `ensure_window` is the command that reuses the one window. On 3 Dec 2026 a probe
  that opened a window per chat left **34 empty Dia windows** on a test machine, because Dia puts
  a start page in a window whose last tab closes rather than closing it. `close_tab` now
  takes its window with it and `Conversation.close()` calls `tidy_windows`. Read the window rules
  in this file and in `REACH.md` before writing anything that opens tabs.

## Preflight

```bash
uname -s                                  # expect: Darwin
ls -d /Applications/Dia.app               # Dia must exist
/usr/libexec/PlistBuddy -c "Print :CFBundleShortVersionString" \
  /Applications/Dia.app/Contents/Info.plist   # expect 1.56 or newer
python3 --version                         # expect 3.10 or newer
python3 -c "import fastmcp; print(fastmcp.__version__)"   # expect 4.x, else pip install fastmcp
```

If Dia is missing, stop and tell the user. The extension cannot be loaded anywhere else.

## Step 0: create the venv and install FastMCP into it

```bash
python3 -m venv .venv
.venv/bin/python -m pip install -r requirements.txt   # the server is built with FastMCP
```

The bridge uses only the standard library; only `mcp_server.py` needs FastMCP. Use
`.venv/bin/python` everywhere below — a bare `python3 -m pip install fastmcp` lands in a different
interpreter than the harness configs name, and Homebrew Python refuses it.

## Step 0b: create the bridge token (once, before the extension is loaded)

```bash
.venv/bin/python tools/rotate-token.py --apply    # writes both files, 0600, prints no value
```

Neither `.bridge-token` nor `extension/bridge-token.txt` is in the repo, and the bridge **fails
closed** without the first (`bridge.py:_load_token`). Make the token before loading the extension in
step 2; a token made after needs a **Reload** on the extension card.

## Step 1: start the bridge

```bash
.venv/bin/python tools/bridge.py serve
```

Run it in the background and keep it alive. Then verify:

```bash
curl -s http://127.0.0.1:9777/health        # expect {"ok": true, ...}
```

If the port is already taken by an older copy, that is fine, leave it alone.

## Step 2: load the extension (ask the user)

Tell the user, in their own words, to do this:

1. Open Dia, go to `chrome://extensions`
2. Turn on Developer mode
3. Click "Load unpacked" and pick the `extension` folder from this repo

Then verify that the extension is talking to the bridge:

```bash
curl -s -X POST http://127.0.0.1:9777/request \
  -H 'content-type: application/json' \
  -d '{"cmd":{"type":"status"},"timeout":15}'
```

Expect `"ok": true`. `timeout waiting for extension` means the extension is not loaded, or
was loaded from a path that has since moved.

## Step 3: register the MCP server

Hermes:

```bash
hermes mcp add dia-mcp --command "$(which python3)" --args "$(pwd)/mcp_server.py"
```

Other clients: add this to their config and replace the path with the absolute one.

```json
{"mcpServers": {"dia-mcp": {"command": "python3", "args": ["/absolute/path/to/mcp_server.py"]}}}
```

The server has no dependencies. It starts the bridge itself if step 1 is skipped.

## Step 4: prove it works

```bash
python3 tools/selftest.py
```

Pass condition: `18/18 checks passed`. It attaches to the user's most recent tab, focuses it,
reads the page, injects and removes its own test widget, fires one request, reads the
response body, captures console output, screenshots, and detaches.

If the user's agent is already live, also ask it to list the Dia tabs and compare with what
is on screen.

## Rules the tools already handle, and what they mean

| Behaviour | Consequence |
|---|---|
| Dia freezes background tabs (timers, fetches, awaited JS stall) | Every page tool fronts the tab first. If a call times out, the tab was not focused. |
| One debugger per tab | If DevTools is open on the tab, attach fails. Close DevTools or use another tab. |
| `chrome://` and extension pages cannot be attached | They are filtered out of `dia_list_tabs` by design. |
| Attachments can drop when Dia suspends the extension worker | Re-run `dia_attach`. |
| Dia's content blocker cancels some requests | They appear as `net::ERR_BLOCKED_BY_CONTENT_BLOCKER`; not a bug. |

## Speed: one call per job (26 Nov 2026)

Measured on Dia: `status` 3 ms, `eval` 3 ms, `attach` 250-350 ms, `shot` 139 ms.
The channel is not the cost — a caller's time goes on round trips, so collapse the steps
of a job into one command.

| Command | Use |
|---|---|
| `batch` `{cmds:[...]}` | steps in order, one call; per-step `ms` and `totalMs`; stops at the first failure unless `stopOnError:false` |
| `wait_for` `{selector}` or `{text}` | returns the instant the element or text appears, text included; never sleep and re-ask (measured: returned at 1280 ms for a marker scheduled at 1200 ms) |
| `editor_set` `{code, modelIndex}` | code straight into Monaco / CodeMirror 5 / textarea (measured: 126 ms for 353 chars on LeetCode) |
| `type` `{selector, text}` | one `Input.insertText`, not one event per character; `human:true` sends a real keyDown+textInput per character with `charDelayMs`/`jitterMs`/`wordPauseMs` and reports `landed`/`dropped` |
| `press` `{key, modifiers}` | Enter, Tab, Escape, Backspace, Space; modifiers 1 Alt, 2 Ctrl, 4 Cmd, 8 Shift |
| `shot` `{format, quality, scale}` | a full-retina PNG was 395 KB; `jpeg scale 0.5 q70` 105 KB; `scale 0.35 q60` 52 KB |
| `reload_extension` | loads an edited background.js with no click in chrome://extensions |

Whole job on LeetCode (attach, editor_set, click Run, wait for the verdict): 476 ms of
extension time, one call.

Five traps, all measured:

- **A keystroke costs one CDP round trip (90-130 ms).** Per-character typing therefore tops
  out near 95-100 wpm: measured 30-45 wpm at comfortable pacing and 95 wpm at the fast end,
  every character verified as landed. One call per character (`keyUp:false`) is what buys the
  fast end; the 2-call form is for pages that need a real keyUp.
- **Never pass an ASCII value as a virtual key code.** `'.'` as 46 reads as Delete and the
  character is silently eaten. The code sets a VK only for letters, digits, space and Enter,
  and `type` now returns `landed`/`dropped` so a loss can never pass unnoticed.
- **`press` with Cmd (4) fires the page's own shortcuts.** Cmd+Enter is Submit on LeetCode,
  so a "harmless" key test submitted a solution. Test keys on an input you created, never on
  a page where the shortcut does something irreversible.
- **`reload_extension` leaves the worker asleep** until its one-minute alarm or a tab switch,
  so the next command can sit for up to a minute. Call it last, not mid-task.
- **A tab-level navigation drops the attachment** (LeetCode's post-submit reload did). Re-run
  `attach`; it is cheap when already attached.

## Acting on the page (26 Nov 2026)

`el.click()` is not a click. It fires no `mouseover`, so a hover menu never opens, and
`querySelector` cannot see inside a closed shadow root, so a button the snapshot lists is
unreachable. Both were proved on `tests/fixtures/elements.html`: the snapshot listed
`button "Shadow button"` while `document.querySelector('#shadowbtn')` returned null.

So every interaction now resolves its element through the accessibility tree or a node id,
then sends real mouse input at its box centre.

| Command | Use |
|---|---|
| `snapshot` `{max}` | elements now carry `ref: "e<backendNodeId>"`, stable for the document's life; reports `truncated` when the tree was longer |
| `act` `{how, ref\|selector\|role+name\|text}` | `how`: click, dblclick, rightclick, hover, focus, scroll, select, check, uncheck |
| `find` `{role, name, text}` | look up and return a `ref` without acting, so a caller can decide first |
| `scroll` `{direction\|px}` or `{ref}` | down/up by `px`, top, bottom, or to an element |
| `drag` `{from, to}` | mouse drag between two elements; `html5:true` for `draggable` elements |
| `mouse` `{x, y, click\|type, clicks}` | raw pointer for canvases and anything with no node to name |
| `claim` `{url, active}` | open a tab of our own and attach to it in one step |
| `release` | close the tabs we opened (never one of yours), detach, and — given the `windowId` `claim` returned — give that window back when nothing of yours is in it |

Measured on the fixture: shadow-DOM click 58 ms, hover 175 ms, select 29 ms, check 21 ms,
HTML5 drag 278 ms (the drop carried `text/plain` intact), a click on a button 900 px below the
fold 22 ms including the scroll.

Five traps, all measured:

- **Tabs are owned.** `attach` refuses a tab the extension did not open unless `force:true`,
  and `close_tab` likewise; `list_tabs` marks ours with `ours:true`. This is the fix for the
  Cmd+Enter accident: an agent should never be one keystroke from the tab you are typing in.
- **Every command names its own tab.** Dia runs more than one service worker for this
  extension, and the bridge gives each command to whichever worker polled first, so a command
  with no tab id is driven by that worker's last attachment — not by your page. Measured 3 Dec
  2026 with two MCP servers running at once: lane A asked page 13 and read lane B's page. `mcp_server.py` now adds the tab itself (`_tabbed()`, mirroring this extension's
  `TAB_AGNOSTIC`); anything speaking to the bridge directly must do the same. The habit is:
  open your own tab with `new_page`, never assume "page 1" is yours.
- **"Another debugger is already attached" is us, not another extension.** `chrome.debugger`
  attaches per tab for the whole extension; the `attached` map is per worker. The second worker
  to touch a tab gets that message, and until 3 Dec 2026 `attach()` threw it as the
  other-extension refusal, so a live lane on another site gave up on a tab it could have
  driven (2 Dec 08:01Z). It now adopts that case and drives.
- **Windows are owned, and there is one.** A window we create is remembered in session storage
  (`ownedWindows`) and closed with its last tab. `new_window` refuses a second one unless
  `force:true`; use `ensure_window` + `claim` instead. `tidy_windows` clears our empty
  windows; `close_window` refuses any window holding a tab of yours. 34 empty windows on 3 Dec
  2026 are why this is enforced in the tool and not only written down. Guards:
  by two probes that are not shipped here. Ownership lives in
  `chrome.storage.local` (session storage forgot its own window across a reload, measured
  3 Dec 2026). A new window is born on `extension/shell.html`, not `about:blank`, so a shell
  left by a crash is provably ours. `tidy_windows {orphans:true}` closes such a window only
  when its tab is a page **this extension serves** (proof), or a `chrome://start-page/<guid>`
  shell (the 34-window pile). **The URL is the evidence, not the browser name:** `start-page`
  is not a Chromium URL at all (`chrome/common/webui_url_constants.h` has `newtab` and
  `new-tab-page`, no `start-page`), so plain Chrome cannot display it and web content cannot
  forge a `chrome://` one; Dia also reports a stock Chrome user agent, so a
  "user agent says Dia" test never fires there (measured 3 Dec 2026; the note is not shipped
  here, and the measurement is repeatable in one line: `navigator.userAgent` inside Dia says
  `Chrome/...`); `status`'s `browser` field is diagnostics
  only and no guard may depend on it). The residual is honest: Arc and some other Chromium
  forks park the same URL, so the rule means "a fork that parks its start page here", not "Dia
  uniquely" — still safe for the reason above, and still capped at an empty window. A newly
  opened window can also show that URL before it is navigated, and "not the window in front"
  is what separates the two (`extension/page-kind.js`). In a window we did not make, a New Tab
  or `about:blank` is reported and left alone, because in any Chromium one of those is a window
  a person just opened; a window we remember making, and `claim`'s own blank siblings, can
  still be closed. The sweep re-reads each window immediately before removing it and skips it
  if it gained a tab, focus, or a different URL in the gap.
  **Never send `reload_extension` while a command is inflight** (an eval on a frozen tab is the
  usual one): the reload can land mid-command and the worker comes back silent. Check
  `/health` shows `inflight: 0` and a poll in the last few seconds first. A `batch` carrying a
  reload step is refused the same way, by the bridge and by the extension. `/health` also
  publishes `inflight_oldest_seconds`: a value stuck above 0 for a minute means the command is
  dead, so `force:true` is the deliberate override.
- **A freshly created tab has no URL yet.** `chrome.tabs.create` resolves before the
  navigation commits, so attaching immediately failed with "cannot attach to unknown"; `attach`
  now waits up to 3 s for the URL to appear.
- **Measure the source, not the destination.** A drag that scrolls the destination into view
  after taking the source's coordinates lands on nothing. Scroll the source in, then read both
  boxes without scrolling again; the result reports `toInViewport`.
- **HTML5 drag needs the browser's drag layer.** Plain mouse events fire `mousedown`/`mouseup`
  but never `drop`. `Input.setInterceptDrags` + `dragIntercepted` + `Input.dispatchDragEvent`
  is the only path that delivers `dataTransfer`. The dispatch shapes differ: the event gives
  `{data}`, the dispatch takes `{type, x, y, data, modifiers}`.
- **A phone viewport is not a phone until the page says so.** `Emulation.setDeviceMetricsOverride`
  with `mobile:true` on a page without `<meta name=viewport>` gives a 980 px layout, not 390;
  read `innerWidth` back and report it rather than assuming.

## Proof kit (26 Nov 2026)

The rule here is that every colour ships light and dark and every page works at 600px.
Checking that used to mean resizing a real window by hand; now it is one call each.

| Command | Use |
|---|---|
| `env` `{width,height,dpr,mobile}` | set the emulated viewport; reports the size the page actually became |
| `env` `{scheme:"dark"\|"light"}` | force `prefers-color-scheme`; the page really repaints |
| `env` `{reducedMotion:"reduce"}` / `{forcedColors}` | force the other two media features |
| `env` `{reset:true}` | clear every override |
| `pdf` `{background,landscape}` | print to PDF, base64 back |
| `record` `{action:"start"\|"stop", mode:"video"}` | a real `.webm` of the walk, base64 back |
| `record` `{mode:"frames"}` | raw frames with timestamps, for callers that mux themselves |

Measured on `tests/fixtures/theme.html`: four captures (1440 light, 1440 dark, 390 light,
390 dark) at 8.9-17 KB each, one `batch` call, and the page's own computed background moved
from `rgb(255,255,255)` to `rgb(13,17,23)` between them. A 1.3 s walk recorded to 46 KB of
VP9, and played back in Dia at 900x1948 with `readyState 4`.

Three traps:

- **Emulation settles a frame late.** Reading `innerWidth` immediately after `env {reset:true}`
  returns the old size, which sized a video 1948 px tall instead of 829. `record` now waits
  120 ms and clamps the height; anything reading layout straight after `env` should wait too.
- **There is no ffmpeg on this machine.** Muxing happens in an offscreen page: the screencast
  frames are painted onto a canvas and `MediaRecorder` records that. Needs the `offscreen`
  permission and `offscreen.html`; the manifest now carries both.
- **A screencast only sends frames when the page paints.** A still page records as a still
  image, and an idle second is really one second of nothing. That is correct behaviour, not a
  dropped frame — but it means a video of a page that never repaints proves nothing.

## Session and network control (26 Nov 2026)

| Command | Use |
|---|---|
| `cookies` `{action:get\|set\|clear, domain, name, value, values}` | read flags only by default; `values:true` adds the values |
| `storage` `{action:get\|set\|clear, area:"local"\|"session", key, value}` | localStorage / sessionStorage |
| `throttle` `{latency, downloadKbps, uploadKbps, offline}` / `{reset:true}` | 3G, offline, or back to normal |
| `mock` `{rules:[{urlPattern,status,body,contentType,headers}]}` / `{clear:true}` | answer a request with our own reply |
| `inject` `{code, run}` / `{clear:true}` | a script that runs before any page script, every load |

Measured: a mocked `fetch` to `https://example.com/api/v9/thing` came back `201` with body
`MOCK-BODY-42` and its own `x-mocked` header; `throttle {offline:true}` flipped
`navigator.onLine` to false and back; an injected `window.__stub` survived a navigation.

Two traps:

- **A fresh tab has no URL yet.** `chrome.tabs.create` resolves before the navigation commits,
  so `claim` used to fail with "cannot attach to unknown". `attach` now waits up to 3 s.
- **Mocking holds the browser's request open.** `Fetch.enable` pauses every request matching
  the pattern, so a mock whose rule does not match a request *and* an error in the fulfil path
  both leave the page hanging. `mock` matches on URL substring or `*` glob, and anything that
  does not match is continued immediately.

## Diagnostics (26 Nov 2026)

`console` `{level, grep, limit, clear}` now carries what makes an error actionable: the level,
the message, and the throwing frames. `Runtime.exceptionThrown` is captured too, so an uncaught
error appears with its file, line and column instead of vanishing.

Measured: three entries (`log`, `warning`, `error`) with stacks; `level:"error"` returned the
one thrown exception with `at <anonymous>:1:96`.

`network` `{headers:true}` adds request and response headers per request, off by default
because they are large and often carry a bearer token.

The stale-token diagnosis has two limits worth knowing. It counts only a `/cmd` poll that
carried an `x-bridge-token` header, because a bare `GET /cmd` is not the extension (any local
process can send one). And it fires only while a refusal is the last thing that happened and
is less than **120 s** old: a suspended worker that stopped retrying, or a second unattended
instance, can leave `refused_polls` non-zero on `/health` while the diagnosis goes quiet.

## When the extension goes quiet, and the bug behind it (26 Nov 2026)

The symptom seen in practice: every command answered `timeout waiting for extension` while Dia was open and
healthy. The bridge's own `/health` said `pollers: 1` the whole time, which is the trap — it counted
a handler *sitting on* a connection, not a poller that was *polling*. The real tell was `polls`
frozen at the same number across reads.

What had happened: the extension's long-poll socket went half-open. The browser end was gone with no
FIN, so from Python it looked open and silent. The bridge handed it a command, `queue` emptied, the
command vanished, and every command after it went into the same dead socket.

The fix is in `tools/bridge.py`: the bridge now remembers which connection each command went to
(`INFLIGHT`) and which connections are waiting (`POLLER_CONNS`), and on a caller's timeout it closes
them (`drop_stalled`). The extension's next fetch then fails at once, its loop catches, sleeps a
second and re-polls — the recovery path that already existed. **Commands are deliberately not
replayed**: a retried click is worse than a reported failure. `/health` now also reports `inflight`,
so the same freeze is visible in one line next time.

`tests/test_bridge_stale_poller.py` is the guard: a fake poller takes a command and goes silent, and
the test fails unless the bridge closes it. Negative control run — with the `drop_stalled` call
replaced by `dropped = 0`, the test fails with "the stale poller was never closed". Both green with
the fix in. A second test is the control that a *live* poller still gets work.

**The extension end had the same disease, and was fixed in the same pass.** Its `fetch('/cmd')` had no
timeout at all. The bridge holds an empty poll open for 25s, so a fetch that hangs on a half-open
socket hangs *for ever*: `polling` stays true, no command is ever taken, and only a browser restart
recovers it — with `/health` again showing "pollers: 1" and `polls` frozen. That is indistinguishable
from the bridge-side fault, which is why both ends were fixed rather than one. The loop now aborts at
40s (25s queue wait plus margin), and aborting is safe because that fetch is only ever *waiting for
work*; it never carries a command out. `BUILD` is now `2026-11-26T13:40-poll-timeout`.

Verified after the reload: `/health` showed `pollers: 2` during the old worker's ~40s overlap and
settled to `1` on its own, `polls` climbed with no commands sent, `list_tabs` returned 18 tabs with
none of ours left open. Honest limits: the 40s timeout has **not** been fault-injected (a half-open
socket cannot be produced on demand on this machine) — it is syntax-checked and reasoned, and it now
self-heals the class of fault rather than needing you to quit the browser. The *trigger* that made
the socket half-open in the first place is unproved; the likely cause is Dia suspending the extension
worker while the machine was busy, which is not reproducible from here.

Before blaming the page, read `curl -s http://127.0.0.1:9777/health`. `polls` frozen plus
`inflight` non-zero means the bridge needs a restart, not the browser.

## Plain English, without a model most of the time (26 Nov 2026)

`plainenglish.py` turns "click Continue" into a real command. The ladder is: learned cache,
then a deterministic scorer, then a model, then honest failure. Roughly four in five actions
never reach a model, which is what keeps the speed work intact.

```python
run("fill the email box with you@example.com", action="fill", value="you@example.com")
observe(None, {"title": "h1", "price": {"selector": "[data-price]", "attr": "data-price"}})
```

The scorer grades role, word overlap, exactness, typos, page order ("the second Continue") and
ruled-out words ("not the greyed one"), and refuses when the top two are close rather than
guessing. Learned matches live in `.plainenglish-cache.json` (gitignored), keyed by site and
instruction, capped at 500.

The model rung is opt-in through `PLAINENGLISH_BASE_URL`, `PLAINENGLISH_API_KEY` and
`PLAINENGLISH_MODEL`; with none of them set, the module still runs and reports `via: "none"`
with candidates instead of failing. It never prints a key.

`plain_ask` and `plain_observe` are exposed as Hermes tools beside the bridge commands.

Proved live on LeetCode, 26 Nov 2026, on a page of 479 accessibility nodes: `"click the Run
button"` and `"click Submit"` each resolved to the right button on the scorer alone (score
18.0), `"click the Description tab"` resolved and clicked, and the second identical
instruction came back `via:"cache"` without touching the scorer. Editorial really opened. That
page also produced two real bugs, both now fixed and tested:

- **`choose` meant click.** "Choose Gamma in the dropdown" resolved to the `<option>`, and the
  action then failed with "not a `<select>`: OPTION". `choose`/`pick` now mean `select`, but
  only when the sentence mentions a dropdown; "pick Continue" stays a click. `act {how:
  "select"}` also climbs from an `<option>` to its owning `<select>` instead of throwing.
- **A label listed twice read as a fork.** LeetCode's Editorial tab is two `StaticText` nodes
  named "Editorial" with the same score, so the matcher refused as "ambiguous" and the tab
  never opened. Two identical *labels* now collapse into one answer (the twin is kept in
  `alternates` and tried if the first click lands on nothing); two identical *buttons* still
  refuse, because clicking either can do something different.

One observation about dark mode on other people's sites: LeetCode does follow
`prefers-color-scheme`, but its `body` background stays `rgb(255,255,255)` while the theme
paints an inner container. Read the site's own panels, not `body`, to tell whether dark
actually took.

## A human pointer, and a guard that refuses to talk to people (26 Nov 2026)

Two things were added before anything touched a real social site, because a teleporting
pointer and an unguarded click are the difference between reading a page and acting on it.

**The pointer travels.** `humanMove` plots 12 to 25 points on a bowed path (a random control
point off the straight line), eases in and out, jitters under two pixels, and lands exactly on
the target so the press is where it should be, in 300 to 900 ms. `humanWheel` scrolls in real
wheel events of 90 to 180 px with drift and a taper, because `window.scrollBy` leaves no wheel
event at all and a page that listens for one notices. `mouseAt` settles 35 to 110 ms between
arriving and pressing. `human:false` on any call restores the old single jump, so the
difference can be shown rather than claimed.

Proved on `tests/fixtures/pointer.html`, which keeps every point: 22 points, 16 to 43 px off
the chord, 817 to 1128 ms, and no single step over 73 px. `tests/live_pointer.py` runs 16
checks against the live extension.

- **A move used to click.** `case 'mouse'` read `cmd.type` for its verb, but the bridge always
  puts the command *name* ("mouse") in `cmd.type`, so the `move`/`down`/`up` branches were
  unreachable and every "just move the pointer here" fell through to a click. On X that press
  opens a post. The verb now comes from `action` (or the older `click`), and `clicks: 0` is
  reported on a move. The negative control is recorded: reverting that one line makes the test
  fail with a real click on the fixture's button.
- **A build stamp.** `status` now returns `build` so a test can refuse to measure a stale
  worker: a reload leaves the old one answering for a while, and a test that trusts the first
  answer grades the code it just replaced.

**Nothing reaches another person.** `guard()` in `plainenglish.py` refuses like, reply, repost,
share, follow, send, DM, message, comment, bookmark, save, post, delete and the rest, before a
snapshot is even taken, so a refusal costs zero page interaction. A second check runs on the
resolved control's own name, because "click it" cannot be judged from the words while a button
called "Like button" can. The only way past is `allow_outward` carrying your reason in words,
which is then written into the result.

Words that are also ordinary nouns (`text`, `email`, `message`, `save`, `post`, `comment`,
`share`, `order`) are outward only as the *leading* verb: "fill the email box" and "click the
post to read it" are reading, and blocking them would get the guard switched off within a day.
`resolve()` and `explain()` stay open on purpose — identifying a Like button is how the refusal
gets proved. Proved live on x.com: six outward instructions refused with the bridge passed a
function that fails the test if it is ever called, and "open my bookmarks" still allowed.

**Three more real bugs, all found by using it and all now tested:**

- **"the Likes tab" was ambiguous.** X's tab named "Likes" scored 16.0 and a post's "894 Likes.
  Like" button scored 15.0, so the two-point margin refused. `ROLE_WORDS` existed only to *strip*
  those words, so "tab" was gone before scoring saw it. `signal_role_word` is now a tie-breaker:
  it speaks only when a control of that role exists on the page AND the name already matches
  something. Without the second condition, "click the Continue button" picked any button, which
  is how a wrong control gets pressed.
- **A navigated click lost its reply.** Clicking the Likes tab moved the page to
  `/i/history/likes` while the act reply came back `timeout waiting for extension`, so a
  successful action was reported `acted: false` — a false negative, and a retry would have
  clicked twice. `run()` now reads the URL before acting and, on a failed reply with a moved
  page, reports `acted: true` with `verified: "url changed"` and does not retry.
- **X's theme is not a media query.** With `prefers-color-scheme` emulated both ways, the
  background stayed `rgb(0, 0, 0)`: the account is on "Lights out", a site setting. The phone
  captures came back byte-identical. Two honest captures, not four.

96 stdlib tests on the compute box (`Ran 96 tests ... OK`), including `tests/test_guard.py`.

## What X and Instagram actually held (26 Nov 2026)

Both passes were read-only, with your own logged-in session, about 40 actions each.

**X.** Bookmarks are no longer their own link: `/i/bookmarks` redirects to `/i/history`, where
"Bookmarks" is the first tab (and already selected). Seven bookmarks, all design work. Your
account is on "Lights out", a site setting, so `prefers-color-scheme` cannot produce a light
capture — the phone pair came back byte-identical and only two honest captures were kept.

**Instagram.** `<your-profile>/saved/` is full, and the first reading in this session said it was empty.
That was wrong and is worth keeping as a lesson: **Instagram builds the collection list only when it
is scrolled into view.** Reading `document.body.innerText` at scroll 0 returns the profile header and
a "+ New Collection" button and nothing else, which looks exactly like an empty shelf. You corrected
it; the page then showed four saved tiles before the fold and, below them, 24 collections including
"Here it begins" and "UI/UX". Rule for next time: scroll, wait for the height to stop growing, read.
Counting `a[href*="/p/"]` is also useless there — tiles are background images, not links.

Instagram *does* follow `prefers-color-scheme` (light and dark captures are genuinely different),
the opposite of X, which is worth knowing before promising a capture set on a Meta site.

**DMs, on a read thread only.** The inbox marks unread rows with the literal word "Unread" in the
row text, which is what the tool reads — colour is not reliable enough. Six of twelve visible
threads were unread and stayed shut, because opening one marks it read and notifies the sender.
In a read conversation the composer was found as a real `contenteditable` element, empty before and
after; `send the message`, `click the Send button`, `reply to her` and `press send` were all
refused by the guard, no characters were typed, and the URL did not change. X's own chat page
(`/i/chat`) renders its app inside a frame the page scripts cannot read, so the proof was done on
Instagram instead.

## Without the debugger, on any site (4 Dec 2026)

A tab with another extension's frame in it (WhatsApp Web, measured 27 Nov) refuses
`chrome.debugger`, so `attach`, `act`, `scroll` and `press` cannot reach it. The `dom_*` commands
work through `chrome.scripting` instead and now cover what an agent needs there, on any http(s)
page. The page half is one file, `extension/dom-page.js`, injected per call and tested as shipped
(`tests/dom_page.test.ts`).

| Command | Use |
|---|---|
| `dom_read` `{mode:"buttons"}` | every visible clickable with its label and icon: find a menu item before clicking it |
| `dom_click` `{selector\|text, how, within, nth, contains}` | `how`: click, dblclick, rightclick, hover, focus; several matches are refused with candidates |
| `dom_fill` `{selector\|text, value, commit}` | inputs, textareas, rich text, selects; returns the length, never the value |
| `dom_key` `{key, mods, selector}` | Enter, Escape, Tab, arrows, one character; on what has focus by default |
| `dom_scroll` `{selector, direction, px, steps, waitMs}` | step by step on the scroller around `selector`; reports `atTop` / `atBottom` |
| `dom_collect` `{selector, attr, budget}` | a virtualised list in full, in page order, one row per stable `data-id`; `complete` says the end was reached |

The rules, enforced in the tool (`extension/dom-act-guard.js`, Jay's pick 4 Dec 2026):

- **Acts** (`dom_click`, `dom_fill`, `dom_key`) run on a tab we opened, or on the owner's tab once
  he named it for the job (`force:true`). app.devin.ai stays a standing named site. Never a
  `chrome://`, extension or `file:` page. Reads and scrolls need no force.
- **A send needs `confirm:true`, on its own call:** a click on a Send / Post / Reply / Submit
  control or anything inside one, Enter (or `\r`, NumpadEnter) in a message box or on whatever
  has focus, Enter or Space on a Send control, a line break or `commit` in a composer.
- **No act and no `dom_collect` inside a `batch`.**
- The manifest grants script access to `https://*/*` and `http://*/*`; that is what "any site"
  costs, and it is why the tab rule above exists.

Three traps:

- **A background tab is paused.** `dom_scroll` and `dom_collect` return `hidden: true` instead of
  walking a frozen page and calling it complete. The owner brings his tab to the front.
- **Events are synthetic** (`isTrusted: false`). Menus, rows and buttons on WhatsApp take them
  (row click proved 28 Nov); a key's browser default (typing a character, moving focus on Tab)
  does not happen, only the page's own handlers run. Use `dom_fill` to type.
- **WhatsApp history:** `dom_collect {selector:"#main [data-pre-plain-text]", attr:"data-pre-plain-text"}`
  reads text rows; media, stickers and calls have no such attribute and are not rows of that
  selector. Export chat is the complete record.

## Failure table

| Symptom | Cause | Fix |
|---|---|---|
| `the bridge refused the token - it and the extension disagree about the one they hold. Write both sides with: python3 tools/rotate-token.py --apply, then Reload the extension in chrome://extensions; a bridge started before the token changed needs a restart` | you and the extension hold different tokens | `.venv/bin/python tools/rotate-token.py --apply`, then **Reload** the extension card; a bridge started before the token changed needs a restart |
| `nothing is listening on 127.0.0.1:9777 - start the bridge with: .venv/bin/python tools/bridge.py serve` | the bridge is not running | `.venv/bin/python tools/bridge.py serve` |
| `timeout waiting for extension` | extension not loaded, or repo moved after loading | reload the extension from the current path |
| `Another debugger is already attached` | DevTools open on that tab | close DevTools or attach elsewhere |
| `not attached to a tab` | worker slept, or tab closed | `dia_attach` again |
| `cannot attach to chrome://...` | privileged page | pick a regular web tab |
| `dia_network` is empty | attached after the traffic happened | reload the page, then read again |
| Bridge not reachable | process died | restart `tools/bridge.py serve` |

## Done means

- `curl /health` returns ok
- the status call returns `attachedTabId` (or `null` before first use, which is fine)
- `tools/selftest.py` prints 18/18
- the user's agent lists the correct tabs
