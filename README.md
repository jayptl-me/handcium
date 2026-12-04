# pagehands

**Dia Browser MCP server.** Let an AI agent use the Dia browser you already have open: your
tabs, your logins, your session. No debug port, no restart, no second browser.

The tool is called **pagehands**; the repo and the distribution are still `dia-mcp`, and the
MCP server entry keeps that name until the rename (Jay's pick, 4 Dec 2026: the public name is
`pagehands`, because "Dia" is The Browser Company's product and ours should not lean on it).

`dia-mcp` is the Dia equivalent of `chrome-devtools-mcp`. It exposes the Chrome DevTools
Protocol of a **live** Dia tab over MCP, so any agent client (Claude Desktop, Cursor, Hermes,
VS Code) can read pages, click, type, inspect network traffic and console errors, and take
screenshots. Built with [FastMCP](https://gofastmcp.com).

Also searched for as: pagehands, Dia MCP, Dia Browser MCP, Dia MCP DevTools, Dia MCP server,
Dia DevTools MCP.

```
your agent  →  mcp_server.py  →  bridge.py (127.0.0.1:9777)  →  Dia extension  →  chrome.debugger  →  your tab
```

The browser is never launched or restarted. Dia stays exactly as it is.

**Many agents at once, each in its own tab**, and how a new harness gets connected: see
[REACH.md](REACH.md) — the wiring, the one config entry, and the six facts an agent needs
before its first call.

## Requirements

| | |
|---|---|
| System | macOS or Windows (Dia ships for both) |
| Browser | Dia 1.56 or newer, already open |
| Python | 3.11 or newer, plus `fastmcp` |
| Agent | any MCP client: OpenCode/T3, Codex, Claude Code, Kilo, Antigravity, Hermes, Cursor, Zed, Vibe |

## Setup

> This README describes the code on the project's development branch. The published `main` may
> lag behind it. If `tools/setup.py` is missing from your clone, you have the older copy: stop
> before loading the extension and check for an update.

Six steps, about two minutes. Steps 1-5 are commands; step 6 needs your hands.

### The short path

```bash
git clone https://github.com/damnitjoshua/dia-mcp.git
cd dia-mcp
ls tools/setup.py      # must exist; if it does not, your clone is older than this README

python3 -m venv .venv                    # optional: setup.py makes its own venv without it
.venv/bin/python tools/setup.py          # Windows: .venv\Scripts\python tools\setup.py
.venv/bin/python tools/bridge.py serve   # step 3 below; leave it running
```

That `ls` proves one thing only: your clone is new enough to have the file in it. It says nothing
about whether the bridge is safe to trust — that check needs the bridge running, and it is
[step 4](#4-it-refuses-a-request-that-carries-no-token).

**Or install it as a package and get a command instead of a path:**

```bash
.venv/bin/python -m pip install .
.venv/bin/dia-mcp        # the same server `python mcp_server.py` starts
```

Either way the harness entry still names an interpreter and a path or command; `tools/register.py`
writes the path form, which works whether or not you installed the package.

`tools/setup.py` does steps 1, 2 and 5 for you — the venv, `requirements.txt`, the bridge token through
`tools/rotate-token.py --apply`, and the `dia` entry in every harness it finds here — then stops and
prints the one click left to you (step 6). It is idempotent and never prints a secret.

`tools/setup.py` exits **0** when every config it found is now correct, or already was; it exits **1**
when something needs your hands: a file it refused to rewrite, a `dia` entry pointing at another
checkout, or a step that failed.

A refused harness file (`refusing: ... nothing was written`) is left byte-identical because writing it
could lose something — it is not JSON, or its `mcpServers` is not an object. Nothing was lost and
nothing was written; fix that one key by hand and run it again. An entry that is already there but
names another clone prints `already, but it points at ...`; `python3 tools/setup.py --replace` is the
one command that repoints it.

The one `python3` above is your system Python creating the venv; every command after it runs the
venv's own python, which is the interpreter your harness configs must name. Steps 1, 2, 3 and 5 below
are the same work by hand, one piece at a time, if you want to see or control each part. Step 4 is a
check, not a build: it needs the bridge from step 3 running.

### 1. Get the code and its own Python (by hand)

```bash
git clone https://github.com/damnitjoshua/dia-mcp.git
cd dia-mcp

python3 -m venv .venv
.venv/bin/python -m pip install -r requirements.txt    # Windows: .venv\Scripts\python -m pip install -r requirements.txt
```

Skip this whole step if you ran `tools/setup.py`: it creates the venv and installs
`requirements.txt` itself. Do it by hand only when you want the venv before setup runs.

Use `.venv/bin/python` for every command below. A bare `python3 -m pip install fastmcp` puts FastMCP
in a *different* interpreter than the one your harness configs will name, and on Homebrew Python it
is refused outright — so the venv is not a preference, it is the path that works.

### 2. Create the bridge token — once

The bridge and the extension share one local secret, and **neither file is in the repo**:

```bash
.venv/bin/python tools/rotate-token.py --apply
```

It writes `.bridge-token` (what the bridge reads) and `extension/bridge-token.txt` (what the
extension reads), both `0600`, and prints neither value. Do this **before** you load the extension in
step 6 — the extension reads that file from its own package at load time, so a token made afterwards
needs a reload. Without it the bridge refuses to start (`bridge.py:_load_token` fails closed) and every
call answers `403`.

### 3. Start the bridge

```bash
.venv/bin/python tools/bridge.py serve
```

Leave it running. This is the local channel between the extension and your agent. If you skip
it, the MCP server starts it for you on first use.

Run it with the venv's python, the same interpreter your harness names for the server. If you keep
it alive with a launchd job, a systemd unit or a shortcut, that job must name this interpreter too:
a bridge on the system Python is a second runtime for one product, and a bug that shows on one and
not the other costs an hour to find. (Measured on the maintainer's Mac, 4 Dec 2026: the launchd job
said `/usr/bin/python3` at 3.9.6 while every harness config used the venv at 3.12.)

### 4. It refuses a request that carries no token

The bridge is a server on loopback, so the question that matters is not whether it starts but
whether it says no to something that has no token — and whether a web page could reach it. One
paste answers both, and it is the check that must pass **before** the extension is loaded (step 6).
It needs nothing but `curl`.

```bash
# --- bridge safety check: one paste, needs only curl ------------------------
# 403 = safe: it refused a request that carried no token.
# Any 2xx = it answered whoever could reach loopback: an older copy. Stop there.
BRIDGE_PORT=${BRIDGE_PORT:-9777}
BRIDGE_URL="http://127.0.0.1:$BRIDGE_PORT"

UNSAFE="THIS BRIDGE IS UNSAFE: it answered without a token. You are running an older copy. Do not load the extension against it."

code=$(curl -s -o /dev/null -w '%{http_code}' --max-time 5 \
  -X POST "$BRIDGE_URL/request" \
  -H 'content-type: application/json' \
  -d '{"cmd":{"type":"status"},"timeout":1}')

case "$code" in
  000) echo "bridge check could not run: nothing answered on $BRIDGE_URL - start the bridge first."
       exit 1 ;;
  2*)  echo "$UNSAFE"
       exit 1 ;;
esac

# A cross-origin preflight must not be answered either. Headers and status come
# back in one read, so nothing but curl is needed.
preflight=$(curl -s -o /dev/null -D - -w '<<%{http_code}>>' --max-time 5 \
  -X OPTIONS "$BRIDGE_URL/request" \
  -H 'Origin: https://evil.example' \
  -H 'Access-Control-Request-Method: POST')

case "$preflight" in
  *'<<2'*|*[Aa]ccess-[Cc]ontrol-[Aa]llow-[Oo]rigin*) echo "$UNSAFE"
       exit 1 ;;
esac

echo "bridge check passed - it refused a request with no token"
```

The line you want is `bridge check passed - it refused a request with no token`. There are two
other possible lines, and both mean stop:

| What it printed | What it means | What to do |
|---|---|---|
| `THIS BRIDGE IS UNSAFE: ...` | it answered a request that carried no token, so an older copy is running | update the checkout, restart `tools/bridge.py serve`, run this again. Do not load the extension against it. |
| `bridge check could not run: ...` | nothing answered on that port | start it: `.venv/bin/python tools/bridge.py serve` |

On a bridge started before 20 Nov 2026 — the published copy with no token and
`access-control-allow-origin: *` — the first request comes back `200` and this check stops you
before the extension ever talks to it. If you run the bridge on another port, put
`BRIDGE_PORT=9799` in front of the paste.

### 5. Register the MCP server in your harness

```bash
.venv/bin/python tools/register.py --doctor     # interpreter, bridge, extension, harnesses
.venv/bin/python tools/register.py --list       # every harness, its file, its shape
.venv/bin/python tools/register.py --write opencode   # or codex, claude, kilo, antigravity
```

It backs the file up first, refuses to write anything that does not still parse, and refuses an
interpreter that cannot `import fastmcp`. Hermes is registered by its own CLI:
`hermes mcp add dia --command <this .venv python> --args <this repo>/mcp_server.py`.

### 6. Add the extension to Dia

1. Open Dia and go to `chrome://extensions`
2. Turn on **Developer mode** in the top right corner
3. Click **Load unpacked**
4. Choose the `extension` folder inside this repo

One time step. Dia keeps it after a restart. If you made the token *after* loading it, press
**Reload** on the extension card.

### If your client is not one of the five

`tools/register.py --list` prints every client it knows and the file it needs. If yours is missing,
add this block by hand and replace both paths with this checkout's absolute paths:

```json
{ "mcpServers": { "dia": { "command": "/abs/path/.venv/bin/python",
                           "args": ["/abs/path/mcp_server.py"] } } }
```

Hermes takes one command instead, and its own CLI asks which tools to expose:

```bash
hermes mcp add dia --connect-timeout 60 --command "$(pwd)/.venv/bin/python" --args "$(pwd)/mcp_server.py"
```

Then run `/reload-mcp` in a session, or start a new one.

Any other MCP client, add this and replace the path:

```json
{
  "mcpServers": {
    "dia-mcp": {
      "command": "/absolute/path/to/.venv/bin/python",
      "args": ["/absolute/path/to/mcp_server.py"]
    }
  }
}
```

## Check that it works

The safety check is step 4 above, before the extension is loaded: a bridge you have not proved safe
should never meet the extension. This is the other check — that the bridge can drive your browser.

### It can drive your browser

Ask your agent: "call list_pages and tell me the page ids". You should see the tabs that are
open right now.

Or test the bridge directly:

```bash
.venv/bin/python tools/selftest.py
```

It prints one line per check and ends with `18/18 checks passed`. Any other count means a check
above it failed, and the line printed under that check carries the reason.

With no Dia, or a bridge whose extension is not loaded, it still prints one line per check, but the
ones that cannot run say `cannot run without Dia` and the run ends `0 of 18 checks passed` — the count
and the word `Dia` are how "not installed yet" is told apart from "broken".

| The selftest says | What it means | What to do |
|---|---|---|
| `the bridge refused the token - it and the extension disagree about the one they hold. Write both sides with: python3 tools/rotate-token.py --apply, then Reload the extension in chrome://extensions; a bridge started before the token changed needs a restart` | you and the extension hold different tokens | run it with the venv's python, `.venv/bin/python tools/rotate-token.py --apply`, then **Reload** the extension card; a bridge started before the token changed needs a restart |
| `nothing is listening on 127.0.0.1:9777 - start the bridge with: .venv/bin/python tools/bridge.py serve` | the bridge is not running | run the command it names; the MCP server starts the bridge for you on first use |

## Testing

Four ways to prove it works, cheapest first. None of them need Chrome.

```bash
.venv/bin/python tests/test_server.py          # 15 tests, no extra dependencies
.venv/bin/python tests/test_server.py --live   # the same, plus two calls into the running browser
.venv/bin/python tools/parity_test.py          # 20 checks across the chrome-devtools-mcp surface
.venv/bin/python tools/selftest.py             # 18 checks of the bridge itself
```

`tests/test_server.py` follows the testing pattern FastMCP documents: a `fastmcp.Client`
wired to the server object, async tests, assertions on schemas and on returned values. The
bridge is stubbed, so it runs offline in a second. Install `pytest` and `pytest-asyncio`,
set `asyncio_mode = auto`, and `pytest tests/` runs the same file.

The MCP Inspector is the reference client and worth one pass before a release:

```bash
# what a client sees
npx @modelcontextprotocol/inspector --cli .venv/bin/python mcp_server.py \
  --method tools/list --format json | jq '.result.tools | length'

# one real call
npx @modelcontextprotocol/inspector --cli .venv/bin/python mcp_server.py \
  --method tools/call --tool-name list_pages --format json | jq -r '.result.content[0].text'

# or click around in the browser UI
npx @modelcontextprotocol/inspector .venv/bin/python mcp_server.py
```

The server runs with FastMCP's banner off, so those JSON pipelines stay clean. Note that a
failing tool call prints its reason on stderr and leaves stdout empty, so in a script check the
exit code before piping into `jq`.

`curl -s http://127.0.0.1:9777/health` reports `pollers` and `last_poll_seconds_ago`. A
single poller a few seconds old means the extension is alive; a growing age means Dia has
suspended its worker, which wakes on its own again when you click a tab.

## Tools

The names and arguments are the same as `chrome-devtools-mcp`, so instructions and prompts
written for that server work here unchanged. Pages are addressed by `pageId` and elements by
`uid` from `take_snapshot`, exactly as there.

**Pages**

| Tool | What it does |
|---|---|
| `list_pages` | Open pages as `pageId: title (url)` |
| `new_page` | Open a URL in a new tab and select it |
| `close_page` | Close a page |
| `select_page` | Make a page current; also focuses the tab |
| `navigate_page` | Navigate, back, forward, or reload |

**Inspection**

| Tool | What it does |
|---|---|
| `take_snapshot` | Elements with `uid`s to act on |
| `get_css_styles` | CSS rules that apply to a `uid` |

**Interaction**

| Tool | What it does |
|---|---|
| `click` | Click a `uid`, single or double |
| `fill` | Type into an input, textarea, or contenteditable |
| `fill_form` | Fill several fields at once |
| `hover` | Move the mouse over a `uid` |
| `drag` | Drag one `uid` onto another |
| `press_key` | Key or combination, for example `Control+A` |
| `type_text` | Type into whatever has focus |
| `upload_file` | Attach a local file to a file input |
| `handle_dialog` | Accept or dismiss a JS dialog |
| `wait_for` | Wait until text appears |

**Network and console**

| Tool | What it does |
|---|---|
| `list_network_requests` | Requests with status, type, size, URL |
| `get_network_request` | One request with headers and response body |
| `list_console_messages` | Console output and JS errors |
| `get_console_message` | One message in full |

**Emulation and capture**

| Tool | What it does |
|---|---|
| `emulate` | Network, CPU, geolocation, user agent, media, viewport, headers |
| `resize_page` | Viewport size (emulated, because Dia rejects window resizing) |
| `take_screenshot` | Page, `uid`, or full page; inline or to a file |
| `evaluate_script` | Run a function in the page and return the value |

**Present for parity, unavailable on Dia** (each fails with a clear message)

| Tool | Why |
|---|---|
| `lighthouse_audit` | Lighthouse needs to drive its own browser |
| `performance_start_trace`, `performance_stop_trace`, `performance_analyze_insight` | tracing needs browser-level events the extension cannot reach |
| `screencast_start`, `screencast_stop` | continuous frame streaming |
| `take_heapsnapshot` | heap profiler chunks (this also fails on Dia via chrome-devtools-mcp) |

**Extras beyond chrome-devtools-mcp**

| Tool | What it does |
|---|---|
| `dia_status` | Attachment state, buffered traffic, page map |
| `dia_detach` | Disconnect and clear the debug banner |
| `dia_cdp` | Raw CDP command escape hatch |

## dia mcp vs Chrome DevTools MCP

`chrome-devtools-mcp` is the official Chrome server. It is excellent, and on most tasks it is
the right tool. The difference is where it gets its browser.

| | chrome-devtools-mcp | dia-mcp |
|---|---|---|
| Browser it controls | Chrome, launched by the server | The Dia window you already have open |
| Setup cost | none, it starts its own instance | one `Load unpacked` click |
| Your existing tabs and logins | no, unless you relaunch with `--remote-debugging-port` | yes, immediately |
| Restart required | yes, for your own session | never |
| Headless | yes | no, Dia is a GUI app |
| Several tabs at once | yes, routed by page id | yes — one tab per caller; the extension keeps a map of attachments, and every command carries its tab id (a command without one used another session's tab until 3 Dec 2026) |
| Windows it opens | its own browser window | **one** window, reused, closed with its last tab |

### What dia mcp does the same

Same tool names, same arguments, same `pageId` and `uid` semantics. The differences are
under the hood:

| | chrome-devtools-mcp | dia-mcp |
|---|---|---|
| Page addressing | `pageId` 1..N | `pageId` 1..N |
| Element addressing | `uid` from `take_snapshot` | `uid` from `take_snapshot` |
| Snapshot shape | indented accessibility tree | flat `uid role "name"` list |
| Click and typing | synthesised input events | `element.click()`, native value setter, plus real `Input` events for hover, drag and keys |
| One-shot HTTP calls | `get_network_request` | same, with the body included |
| Failures | tool error | `ToolError` with the reason |

### What dia mcp does not do

Every unavailable tool still exists in the list and fails with an explicit reason, so an agent
that expects the full surface gets a clear answer instead of a missing tool.

| Missing | Why | Workaround |
|---|---|---|
| Launch or own a browser | Dia cannot take a debug flag without a restart | use `chrome-devtools-mcp` for throwaway browsing |
| `lighthouse_audit` | Lighthouse needs to drive its own browser instance | run Lighthouse in Chrome |
| `performance_start_trace`, `performance_stop_trace`, `performance_analyze_insight` | tracing needs browser-level events the extension cannot reach | the DevTools Performance panel |
| `screencast_start`, `screencast_stop` | continuous frame streaming | `take_screenshot` in a loop |
| `take_heapsnapshot` | heap profiler chunks; this also fails on Dia through chrome-devtools-mcp | the DevTools Memory panel |
| Parallel work on many tabs | one `chrome.debugger` attachment at a time | act on one page, then `select_page` another |
| `chrome://` pages | the protocol forbids it | none |
| Working while DevTools is open on the tab | one debugger per tab | close DevTools on that tab |

### What about chrome-devtools-mcp pointed at Dia?

It mostly works. Launch Dia once with `--remote-debugging-port=9222`, then run that server
with `--browserUrl http://127.0.0.1:9222`. In testing on Dia 1.56, 28 of its 32 tools worked.
`resize_page` and `take_heapsnapshot` failed, and background tabs behave oddly until they are
focused. The catch is the flag: Dia ignores it when the browser is already running, so your
session has to be closed and reopened. If you are fine with that, that route gives you more
tools. If you want to attach to the browser you are in, use this repo.

## FAQ

**Is this a fork of chrome-devtools-mcp?**
No. It is a small MCP server built with FastMCP, a local bridge, and a browser extension. It
uses the same underlying protocol, `chrome.debugger`.

**Does it need `--remote-debugging-port`?**
No. That flag only works at launch. Dia accepts the request through an extension instead, so
no restart is needed.

**Can it see sites I am logged into?**
Yes, that is the point, and the trade-off. The agent only reaches the tab you attach to, and
only while the bridge is running. Call `dia_detach`, or stop the bridge, when you are done.

**Does it work with Claude Desktop, Cursor, or Hermes?**
Yes. It is a plain stdio MCP server, so any client that speaks MCP can run it.

**Windows or Linux?**
Windows yes — Dia shipped for Windows on 6 Oct 2026 (it is Chromium-based, so the extension and
the bridge are unchanged; use `.venv\Scripts\python` for the commands above). Linux is not
supported: there is no Dia for Linux, and the extension needs a Chromium browser with
`chrome.debugger` allowed.

**Why does a call time out on a tab I am not looking at?**
Dia freezes background tabs, so timers and requests stall there. Every page tool focuses the
tab first. If you still see a timeout, the extension is not loaded, or the repo moved after
it was loaded.

## What is in this repo

| Path | Role |
|---|---|
| `extension/` | The Dia extension. Drives one tab at a time through `chrome.debugger` |
| `tools/bridge.py` | Local bridge, also usable from a terminal as `cmd`, `eval`, `shot` |
| `mcp_server.py` | FastMCP server your agent connects to; starts the bridge if needed |
| `requirements.txt` | The one Python dependency: `fastmcp` |
| `tools/selftest.py` | 18 live checks against your own browser |
| `AGENTS.md` | Instructions for an AI agent to do this setup for you |

## License

MIT. Use it, change it, ship it, sell it. Keep the copyright notice with the code.
