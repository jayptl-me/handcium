<p align="center">
  <img src="assets/logo.png" width="112" alt="Handcium logo">
</p>

<h1 align="center">Handcium</h1>

<p align="center">
  <strong>Give your AI agent the browser you already have open, with your tabs and your logins.</strong>
</p>

<p align="center">
  <a href="https://github.com/jayptl-me/handcium/actions/workflows/ci.yml"><img src="https://github.com/jayptl-me/handcium/actions/workflows/ci.yml/badge.svg" alt="CI status"></a>
  <a href="https://github.com/jayptl-me/handcium/actions/workflows/browsers.yml"><img src="https://github.com/jayptl-me/handcium/actions/workflows/browsers.yml/badge.svg" alt="Browser test status"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/licence-MIT-blue" alt="MIT licence"></a>
</p>

Most browser tools start a blank browser that is signed in to nothing. Handcium works in your
own, so an agent can read a page behind a login, fill in a form or test the site you are
building.

- **Your tabs stay yours.** Each agent gets its own window and closes only what it opened.
- **Several agents at once.** They share one browser without touching each other's tabs.
- **Several profiles.** Label them `Work` and `Personal`, and tell each agent which to use.
- **Small on tokens.** Agents can search a page or ask only for what changed since last time.
- **Local.** One Go program and one extension. Nothing is sent to a Handcium server, because
  there isn't one.

## Install

You need Go 1.27.5 or newer.

```bash
git clone https://github.com/jayptl-me/handcium
cd handcium
go build -o bin/handcium ./cmd/handcium
./bin/handcium setup
```

`setup` creates a private token and adds Handcium to each supported MCP client it finds.
Then load the extension once:

1. Open `chrome://extensions` and turn on **Developer mode**.
2. Choose **Load unpacked** and pick the `extension/` folder.
3. Start your agent, or run `./bin/handcium bridge serve` in another terminal, then run `./bin/handcium selftest`.

To add a client by hand, have it run `/path/to/handcium serve`.

## Browsers

| Browser | Linux | macOS | Windows |
|---|---|---|---|
| Chrome | Automatic | Automatic | Automatic |
| Edge | Automatic | Automatic | Automatic |
| Brave | Automatic | Automatic | Automatic |
| Vivaldi | Automatic | Automatic | Automatic |
| Opera | Automatic | Automatic | Automatic |
| Chromium | Automatic | | |

"Automatic" means [a workflow](.github/workflows/browsers.yml) installs the current release,
loads the extension and runs the self-test every week, on pull requests and on changes to `main`. The browser badge
above shows the latest result. Arc, Dia and Ardia use the same engine but need an account, so
they can only be checked by hand.

Firefox and Safari don't offer extensions the debugger access that Handcium relies on.

## What an agent can do

| Task | Tools |
|---|---|
| Work with tabs | `new_page` `claim` `list_pages` `select_page` `navigate_page` `close_page` `release` `detach` |
| Read a page | `take_snapshot` `take_screenshot` `wait_for` |
| Use a page | `click` `hover` `drag` `fill` `fill_form` `type_text` `press_key` `upload_file` `handle_dialog` |
| Debug a page | `list_network_requests` `get_network_request` `list_console_messages` `get_console_message` `get_css_styles` |
| Test a page | `emulate` (dark mode, slow network, location and more) `resize_page` |
| Go deeper | `evaluate_script` `cdp` (a short list of safe methods) |
| Check and finish | `status` `close_session` |

An agent can use these only on its own tabs. `fill` and `fill_form` refuse passwords and other
sensitive fields. Request lists leave out cookies and headers.
Uploads come only from one folder: `handcium-mcp` in your temporary folder, unless you set
`HANDCIUM_FILE_ROOT`.

## Commands

| Command | What it does |
|---|---|
| `handcium setup` | Set everything up |
| `handcium serve` | The MCP server that clients start |
| `handcium selftest` | Check that the browser, extension and bridge work together |
| `handcium register --list` | Show which clients would be changed; `--check` verifies them |
| `handcium rotate-token --apply` | Replace the private token |
| `handcium bridge serve` | Run the bridge yourself |

## How it works

```mermaid
flowchart LR
  A[Your agent] -- MCP --> B[handcium serve]
  B -- private token --> C[Bridge<br>127.0.0.1:9777]
  C --> D[Extension]
  D --> E[Your tab]
```

The bridge starts when an agent needs it and stops after 15 quiet minutes, so don't add it to
your login items. Handcium does not start or restart your browser unless you set `HANDCIUM_WAKE=1`.

## Several profiles or agents

Open the extension's **Options** page to name a profile or change the bridge address. When
more than one profile is connected, set `HANDCIUM_TARGET_PROFILE` for each agent so its work
can't land in the wrong one.

- Windows in the same profile share logins. Use separate profiles to keep accounts apart.
- Without a named profile, the first call after the bridge starts can wait up to 65 seconds
  in case another profile is still connecting.
- "Address already in use" usually means the bridge is already running. Check with
  `handcium bridge cmd status`.

| Setting | Use |
|---|---|
| `HANDCIUM_TARGET_PROFILE` | Work only in the profile with this label |
| `HANDCIUM_TARGET_WORKER` | The same, by the profile's fixed ID |
| `HANDCIUM_BRIDGE_ADDR` | Move the bridge to another local address |
| `HANDCIUM_WAKE=1` | On a Mac, bring the browser forward if its extension fell asleep |
| `HANDCIUM_BROWSER` | Which one to wake: `chrome` (default), `edge`, `brave`, `vivaldi`, `opera`, `arc`, `ardia`, `dia` or `chromium` |
| `HANDCIUM_ALL_TOOLS=1` | Also list tools that exist only to explain why they are refused |

## Security

An agent using Handcium acts as you on every site you are signed in to. Connect only agents
you trust. By default the bridge listens on your computer only and refuses requests without the token.
[SECURITY.md](SECURITY.md) covers what is protected and how to report a problem privately.

## Contributing

Start with [CONTRIBUTING.md](CONTRIBUTING.md). To let a supported web chat work on your
computer, see the sister project
[Handcium Harness](https://github.com/jayptl-me/handcium-harness).

Community links: [Code of conduct](CODE_OF_CONDUCT.md), [support](.github/SUPPORT.md),
[security](SECURITY.md), and [changes](CHANGELOG.md).

## Licence

[MIT](LICENSE), by Jay Patel.

Proof that a clean change passes the checks.
