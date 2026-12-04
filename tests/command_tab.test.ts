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

test("a caller with no identity keeps the last-attached path", () => {
  const got = pick({ legacyLast: 77 });
  expect(got.tabId).toBe(77);
  expect(got.refusal).toBeNull();
  expect(pick({ legacyLast: null }).tabId).toBeNull();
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
