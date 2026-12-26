# Changelog

## Unreleased

- Helper windows open in the Dock instead of on the screen you are working on.
- Browsers that show such a window anyway (Ardia does) get a background tab in a window you already
  have open: never in front, never focused, never a new window.
- A hidden tab is kept awake, also in browsers that freeze it from the first second (Ardia on Linux).
- Reloading the extension no longer takes an agent's tab away from it. A tab whose agent is gone is
  closed after fifteen minutes, unless someone is looking at it.
- A pop-up opened by an agent's hidden page belongs to that agent, and your own tab comes back.
- Opening a tab that fails no longer leaves the tab behind.
Preparing the first downloadable release.

- Agents load a much smaller tool list and get shorter page snapshots. `take_snapshot`
  can search a page, limit its length or return only what changed.
- Network, console, drag, dialog, emulation, resize, CSS and upload tools work again, on an
  agent's own tabs only. `evaluate_script` accepts page elements again.
- Only tools that work are listed. `HANDCIUM_ALL_TOOLS=1` lists the rest.
- Works with any Chromium browser and with several browser profiles at once.
- The bridge starts when an agent needs it and stops when nobody does.
- The self-test closes the window it opened, in every browser.
- A page that is slow to answer no longer makes opening a tab fail.
- A click that opens a dialog returns at once and says so, instead of waiting 30 seconds.
- Drags finish in browsers that slow down background tabs.
- A resized page goes back to its own size in a hidden tab too.
- Setup recognises an unpacked release and ignores unrelated Go projects.
- The bridge refuses redirects, so its token cannot be passed on.
- `HANDCIUM_BROWSER` also accepts Vivaldi, Opera and Ardia.
- The extension is tested in real browsers on Linux, macOS and Windows every week.
- Checks run on Linux, macOS and Windows, and releases come with SHA-256 checksums.

Older `dia` names in settings and commands still work.
