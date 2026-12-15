// Which tab is this command for, when it names none (4 Dec 2026).
//
// The read race the desk measured has two ends. The MCP server's end is fixed: every command is
// stamped with the tab its caller attached to (`mcp_server.py` `_tabbed`, `dc78ff3`). The
// extension's end was still live - a command that names no tab resolved to the worker's
// `lastTabId` (`background.js:643`), which is whatever caller attached *most recently*, so agent A
// asking for a page read got the page agent B had just attached.
//
// What this test holds down:
//   - a named tab wins, and is remembered as that agent's last tab;
//   - an unnamed command from an identified agent resolves to the tab that agent last named;
//   - it never resolves to another agent's tab - it is refused, in one sentence, naming what to do;
//   - a different agent never inherits the first agent's tab;
//   - a stale memory (the tab has been detached) is not used, and the refusal applies;
//   - a tab-agnostic command (`status`, `claim`, the window tools) is not refused for having no tab;
//   - a caller with no identity keeps the old last-attached path, because the live probes and
//     `dia-agent`'s `tabdriver.call()` work that way and their proofs must keep working.
//
// Run with: bun test tests/command_tab.test.ts
import { expect, test } from "bun:test";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import { resolveCommandTab } from "../extension/command-tab.js";
import { recordOwner, tabsForRelease, unattributedFor } from "../extension/owners.js";

const HERE = import.meta.dir;
const BACKGROUND = readFileSync(join(HERE, "..", "extension", "background.js"), "utf8");

const AGENT_A = "aaaaaaaaaaaa";
const AGENT_B = "bbbbbbbbbbbb";

function pick(overrides = {}) {
  return resolveCommandTab({
    tabId: null,
    agent: "",
    tabAgnostic: false,
    lastForAgent: new Map(),
    isAttached: () => true,
    legacyLast: null,
    ...overrides,
  });
}

test("a named tab is that command's tab, and is recorded for its caller", () => {
  const got = pick({ tabId: 42, agent: AGENT_A });
  expect(got.tabId).toBe(42);
  expect(got.record).toBe(AGENT_A);
  expect(got.refusal).toBeNull();

  // A command with no identity may name a tab too; it records nobody.
  const anon = pick({ tabId: 42 });
  expect(anon.tabId).toBe(42);
  expect(anon.record).toBeNull();
});

test("an unnamed command resolves to the tab that caller last named", () => {
  const last = new Map([[AGENT_A, 10]]);
  const got = pick({ agent: AGENT_A, lastForAgent: last });
  expect(got.tabId).toBe(10);
  expect(got.refusal).toBeNull();
});

test("and never to another agent's tab - it is refused, not guessed", () => {
  // This is the measured defect: A's unnamed read used to get B's tab. B is the worker's last
  // attachment, so `legacyLast` is B's tab too - the old fallback had exactly this to offer.
  const last = new Map([[AGENT_B, 20]]);
  const got = pick({ agent: AGENT_A, lastForAgent: last, legacyLast: 20 });
  expect(got.tabId).toBeNull();
  expect(got.refusal).toContain("names no tab");
  expect(got.refusal).toContain("claim");
  // The sentence names the caller, briefly, so a log says who was refused.
  expect(got.refusal).toContain(AGENT_A.slice(0, 8));
});

test("two agents keep their own last tabs, whichever order they attach in", () => {
  const last = new Map([
    [AGENT_A, 10],
    [AGENT_B, 20],
  ]);
  expect(pick({ agent: AGENT_A, lastForAgent: last }).tabId).toBe(10);
  expect(pick({ agent: AGENT_B, lastForAgent: last }).tabId).toBe(20);
});

test("a memory of a tab that is no longer attached is not used", () => {
  const last = new Map([[AGENT_A, 10]]);
  const got = pick({ agent: AGENT_A, lastForAgent: last, isAttached: () => false });
  expect(got.tabId).toBeNull();
  expect(got.refusal).toContain("names no tab");
});

test("a tab-agnostic command with no tab is not refused", () => {
  for (const [label, agnostic] of [["status", true], ["claim", true], ["list_windows", true]]) {
    expect([label, pick({ agent: AGENT_A, tabAgnostic: agnostic }).refusal]).toEqual([label, null]);
  }
});

test("a caller with no identity fails closed for non-agnostic commands", () => {
  const got = pick({ legacyLast: 77, tabAgnostic: false });
  expect(got.tabId).toBeNull();
  expect(got.record).toBeNull();
  expect(got.refusal).not.toBeNull();
  expect(got.refusal).toContain("no agent");

  const emptyAgent = pick({ agent: "", legacyLast: 77, tabAgnostic: false });
  expect(emptyAgent.tabId).toBeNull();
  expect(emptyAgent.refusal).not.toBeNull();

  // Tab-agnostic commands without an agent (e.g. status, list_tabs) still proceed without a tab.
  const agnostic = pick({ legacyLast: 77, tabAgnostic: true });
  expect(agnostic.tabId).toBeNull();
  expect(agnostic.refusal).toBeNull();
});

// ---- the page-create path: an identified caller must be able to open its own tab ----
//
// Measured 6 Dec 2026: `probe/probe_mcp_parallel.py` calls `new_page`, and `create_tab` was not
// tab-agnostic, so `run()` asked the resolver for a tab before the tab existed. An identified
// caller with no tab was refused with the sentence below; the same command with no identity
// worked. A command that *makes* a tab cannot need one first.

// The tab-agnostic set read off the source - the exact feed `run()` gives `resolveCommandTab`.
function tabAgnosticSet(): Set<string> {
  const m = BACKGROUND.match(/const TAB_AGNOSTIC = new Set\(\[([\s\S]*?)\]\);/);
  if (!m) throw new Error("background.js has no TAB_AGNOSTIC set");
  return new Set([...m[1].matchAll(/'([a-z_]+)'/g)].map((x) => x[1]));
}

// One `case '<name>':` block, up to the next case. Same helper shape as tests/owners.test.ts.
function caseBlock(name: string): string {
  const start = BACKGROUND.indexOf("case '" + name + "'");
  expect(start).toBeGreaterThan(-1);
  const next = BACKGROUND.indexOf("case '", start + 1);
  return BACKGROUND.slice(start, next === -1 ? BACKGROUND.length : next);
}

test("the refusal this fixes, reproduced: an identified caller with no tab cannot open a page", () => {
  // Before the fix `create_tab` was not tab-agnostic, so this is what `run()` threw. Quoted whole
  // so a regression reads the same failure the live probe met.
  const got = pick({ agent: AGENT_A, tabAgnostic: false });
  expect(got.refusal).toBe(
    `${AGENT_A.slice(0, 8)} names no tab and has not attached to one here; name a tabId, or ` +
      "claim a tab first. Another caller's tab is never used for it."
  );
});

test("create_tab is tab-agnostic: the caller that makes the tab need not already have one", () => {
  const set = tabAgnosticSet();
  expect(set.has("create_tab")).toBe(true);
  const got = pick({ agent: AGENT_A, tabAgnostic: set.has("create_tab") });
  expect(got.refusal).toBeNull();
  expect(got.tabId).toBeNull(); // it names no tab; it is about to make one
});

test("wiring: create_tab records the creator as owner and as its last named tab", () => {
  const block = caseBlock("create_tab");
  // Owned, or the tab is unattributed and no release closes it.
  expect(block).toContain("recordOwner(owners, tab.id, cmd.agent)");
  // Its next unnamed command is then this tab, the same rule `claim` follows.
  expect(block).toContain("lastTabFor.set(cmd.agent, tab.id)");
});

test("the tab a caller creates belongs to that caller and to no one else", () => {
  const ownedTabs = new Set<number>([55]);
  const owners = new Map<number, string>();
  recordOwner(owners, 55, AGENT_A);
  // B is the worker's most recent attachment; the tab is still A's.
  expect(tabsForRelease(ownedTabs, owners, AGENT_A)).toContain(55);
  expect(tabsForRelease(ownedTabs, owners, AGENT_B)).not.toContain(55);
  expect(unattributedFor(ownedTabs, owners, AGENT_A)).not.toContain(55);
});

// The property this change could break: a tab-agnostic command skips `run()`'s auto-attach, and
// `attach` is where "refuse a tab we did not open" lives. So the set may hold only commands that
// make their own tab (`claim`, `create_tab`, the window tools), that guard the tab themselves
// (`attach`, `close_tab`, `tab_go`), or that touch none (`status`, `list_tabs`). A command that
// acts on an *existing* tab (e.g. `eval`, which reads `attachedTabId`) must stay outside it, or an
// unnamed command from one caller could drive another caller's tab without the attach refusal.
test("negative control: the tab-agnostic set is exactly the reviewed list", () => {
  const safe = new Set([
    "status", "list_tabs", "claim", "release", "attach", "detach", "new_window",
    "list_windows", "close_window", "ensure_window", "tidy_windows", "create_tab",
    "close_tab", "activate_tab", "reload_extension", "dom_read", "dom_open_chat",
    "dom_click", "dom_fill", "dom_key", "dom_scroll", "dom_collect", "dom_search", "dom_type",
    "dom_send", "tab_go",
  ]);
  const unsafe = [...tabAgnosticSet()].filter((n) => !safe.has(n));
  expect(unsafe).toEqual([]);
  // Teeth: widen the set too far (add an existing-tab command) and the same check names it.
  expect([...new Set([...tabAgnosticSet(), "eval"])].filter((n) => !safe.has(n))).toEqual(["eval"]);
});

// ---- the wiring, read off the source: background.js cannot be imported here ----

test("background.js asks the resolver and no longer falls back to the worker's last tab", () => {
  expect(BACKGROUND).toContain("resolveCommandTab({");
  expect(BACKGROUND).toContain("from './command-tab.js'");
  // The exact line that made this a defect. If it comes back, the guard is bypassed.
  expect(BACKGROUND).not.toContain("else if (lastTabId != null) attachedTabId = lastTabId;");
  // And a tab that is gone is nobody's last tab, on every removal path.
  const forgetCalls = BACKGROUND.split("forgetLastTab(").length - 1;
  expect(forgetCalls).toBeGreaterThanOrEqual(4); // 1 definition + detachTab + onDetach + onRemoved
});
