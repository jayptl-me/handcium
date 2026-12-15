// Who may release a tab, and who may not (4 Dec 2026, pagehands P1).
//
// Measured today: 14 live `mcp_server.py` processes share ONE global `ownedTabs` set
// (`extension/background.js:66`), so `release` (`:830-845`) closes every agent's tabs.
// Nothing can safely be released until ownership has an identity, and this is the identity:
// `owners: Map<tabId, agentId>` beside the union, with the union left exactly as it was
// because it is the refusal's witness (`background.js:855-858`).
//
// The rules the test holds down:
//   - a tab records the agent that claimed it, and the last claim wins;
//   - a release naming an agent closes only that agent's tabs;
//   - a release naming NO agent closes every owned tab - the legacy path, kept because the
//     probes call `release` with no agent and their live proofs must keep working;
//   - a tab nobody owns is not released by anyone: the recovery is the legacy path or a
//     person, never another process's guess, because a wrong guess closes someone's work;
//   - a tab that stops being ours leaves the union AND the map in one call (`forgetTab`,
//     pagehands P2), so a reused tab id cannot inherit an owner that already closed it.
//
// Run with: bun test tests/owners.test.ts
import { expect, test } from "bun:test";
import { readFileSync, readdirSync } from "node:fs";
import { join } from "node:path";
import { adoptUnattributed, dropOwner, forgetTab, RECOVERED_OWNER, recordOwner, tabsForRelease, unattributedFor } from "../extension/owners.js";

const HERE = import.meta.dir;
const BACKGROUND = readFileSync(join(HERE, "..", "extension", "background.js"), "utf8");
const EXTENSION = join(HERE, "..", "extension");

// The text of one `case '<name>'` block, up to the next case. A source assertion is the only
// way to prove the wiring exists: these functions are correct on their own, and a release
// that never calls them is a release that still closes everyone's tabs. `background.js` itself
// cannot be imported here - its switch needs chrome, a bridge and a browser - so the claim
// path is asserted where a fixture is built, which is what stops a fixture passing on a
// wiring that has been dropped.
function caseBlock(name: string): string {
  const start = BACKGROUND.indexOf("case '" + name + "'");
  expect(start).toBeGreaterThan(-1);
  const next = BACKGROUND.indexOf("case '", start + 1);
  return BACKGROUND.slice(start, next === -1 ? BACKGROUND.length : next);
}

// These two lines are what `case 'claim'` must do: add to the union, then record the owner.
function claimInto(
  ownedTabs: Set<number>,
  owners: Map<number, string>,
  tabId: number,
  agent: string,
) {
  expect(caseBlock("claim")).toContain("recordOwner(");
  ownedTabs.add(tabId);
  recordOwner(owners, tabId, agent);
}

// One owned-tab union and one owners map, the shape the extension holds after:
// A claimed 1, B claimed 2, and someone emitted 3 the old way (a tab that predates this
// change: owned, but with no owner recorded).
function fixture() {
  const ownedTabs = new Set<number>([3]);
  const owners = new Map<number, string>();
  claimInto(ownedTabs, owners, 1, "agent-A");
  claimInto(ownedTabs, owners, 2, "agent-B");
  return { ownedTabs, owners };
}

test("claim by A then claim by B: owners names A then B, and both tabs stay in the union", () => {
  const ownedTabs = new Set<number>();
  const owners = new Map<number, string>();

  claimInto(ownedTabs, owners, 1, "agent-A");
  expect(owners.get(1)).toBe("agent-A");

  claimInto(ownedTabs, owners, 2, "agent-B");
  expect(owners.get(2)).toBe("agent-B");

  // The union is the refusal's witness and must keep every tab we opened, whoever owns it.
  expect([...ownedTabs].sort()).toEqual([1, 2]);
  expect(owners.get(1)).toBe("agent-A");
});

test("the last claim of a tab owns it", () => {
  const owners = new Map<number, string>();
  recordOwner(owners, 7, "agent-A");
  recordOwner(owners, 7, "agent-B");
  expect(owners.get(7)).toBe("agent-B");
});

test("a release by A returns only A's tabs: not B's, not B's window tab", () => {
  const { ownedTabs, owners } = fixture();
  // 2 is B's claimed tab; 3 is a tab with no owner at all.
  expect(tabsForRelease(ownedTabs, owners, "agent-A")).toEqual([1]);
});

test("an agentless release fails closed and returns no tabs", () => {
  const { ownedTabs, owners } = fixture();
  expect(tabsForRelease(ownedTabs, owners, undefined)).toEqual([]);
  expect(tabsForRelease(ownedTabs, owners, "")).toEqual([]);
  expect(tabsForRelease(ownedTabs, owners, undefined, true)).toEqual([]);
  expect(tabsForRelease(ownedTabs, owners, "", true)).toEqual([]);
});

test("a tab with no owner is not released by A: the legacy path or a person, never a guess", () => {
  const { ownedTabs, owners } = fixture();
  const released = tabsForRelease(ownedTabs, owners, "agent-A");
  expect(released).not.toContain(3);
  expect(released).not.toContain(2);
});

test("dropOwner after a close: a later A-release no longer names that tab", () => {
  const { ownedTabs, owners } = fixture();
  ownedTabs.delete(1);            // `close_tab` deletes from the union...
  dropOwner(owners, 1);           // ...and drops the owner in the same pass
  expect(owners.has(1)).toBe(false);
  expect(tabsForRelease(ownedTabs, owners, "agent-A")).toEqual([]);
  // B is untouched: one agent's close is not another's.
  expect(tabsForRelease(ownedTabs, owners, "agent-B")).toEqual([2]);
});

test("forgetTab: one call drops the tab from the union AND the owner map", () => {
  // pagehands P2 (4 Dec 2026): these were two lines at every call site, and the union half is
  // the one people remember. A tab left in the map is one `tabsForRelease` still hands to an
  // agent that closed it, so the browser's reuse of tab ids makes it someone else's tab.
  const { ownedTabs, owners } = fixture();
  forgetTab(ownedTabs, owners, 1);
  expect(ownedTabs.has(1)).toBe(false);
  expect(owners.has(1)).toBe(false);
  // B's tab is untouched: forgetting one tab is not forgetting the window.
  expect(ownedTabs.has(2)).toBe(true);
  expect(owners.get(2)).toBe("agent-B");
  expect(tabsForRelease(ownedTabs, owners, "agent-A")).toEqual([]);
});

test("a tab id reused after forgetTab does not inherit the agent that closed it", () => {
  const { ownedTabs, owners } = fixture();
  forgetTab(ownedTabs, owners, 1);
  // The browser hands tab 1 to a new tab; nobody has claimed it, so nobody may release it.
  ownedTabs.add(1);
  expect(tabsForRelease(ownedTabs, owners, "agent-A")).toEqual([]);
  recordOwner(owners, 1, "agent-C");
  expect(tabsForRelease(ownedTabs, owners, "agent-A")).toEqual([]);
  expect(tabsForRelease(ownedTabs, owners, "agent-C")).toEqual([1]);
});

test("recordOwner leaves the map alone for an agent that is not a name", () => {
  const owners = new Map<number, string>();
  recordOwner(owners, 4, "");
  recordOwner(owners, 5, undefined as unknown as string);
  expect(owners.size).toBe(0);
});

// A reload empties `owners` while the union is restored from storage, so a live process's tabs
// become ours and unattributable: `release` with its agent closes nothing and, before this, said
// nothing, so the caller believed it had cleaned up (measured 4 Dec, run 1 of
// logs/read-race-ext-live.log: `A=[] B=[]`, two tabs left open).
test("a release by A reports the owned tabs it cannot attribute, and closes none of them", () => {
  const { ownedTabs, owners } = fixture();
  // 3 was never claimed; it is ours and nobody's.
  expect(unattributedFor(ownedTabs, owners, "agent-A")).toEqual([3]);
  // Still not released by A: the report is a report, not a close.
  expect(tabsForRelease(ownedTabs, owners, "agent-A")).toEqual([1]);
});

test("another agent's tab is attributed, so it is never reported as unattributed", () => {
  const { ownedTabs, owners } = fixture();
  const reported = unattributedFor(ownedTabs, owners, "agent-A");
  expect(reported).not.toContain(2);   // B's
  expect(reported).not.toContain(1);   // A's own
});

test("the legacy path reports nothing: it closes every owned tab already", () => {
  const { ownedTabs, owners } = fixture();
  expect(unattributedFor(ownedTabs, owners, undefined)).toEqual([]);
  expect(unattributedFor(ownedTabs, owners, "")).toEqual([]);
});

test("wiring: claim records an owner, release asks tabsForRelease and forgets the tab", () => {
  expect(caseBlock("claim")).toContain("recordOwner(");
  expect(caseBlock("release")).toContain("tabsForRelease(");
  // pagehands P2: the removal goes through forgetTab, which drops the union entry AND the
  // owner in one call. A bare `dropOwner(` alone would leave the union holding the tab.
  expect(caseBlock("release")).toContain("forgetTab(");
  // And the reply carries the tabs it could not attribute, or a caller after a reload believes
  // it cleaned up while its tabs stay open.
  expect(caseBlock("release")).toContain("unattributedFor(");
  expect(caseBlock("release")).toContain("unattributed");
  // close_tab must forget the owner too, or a reused tab id inherits it.
  expect(caseBlock("close_tab")).toContain("forgetTab(");
});

// Every tab removal in the extension goes through forgetTab, so no call site can drop the tab
// from the union and leave the owner map holding it. Asserted on the source because the switch
// needs chrome, a bridge and a browser; a new bare delete is exactly the regression this stops.
test("no bare ownedTabs.delete( anywhere in extension/*.js outside owners.js", () => {
  const files = readdirSync(EXTENSION).filter((f) => f.endsWith(".js"));
  expect(files.length).toBeGreaterThan(5);
  const offenders = files
    .filter((f) => f !== "owners.js")
    .filter((f) => readFileSync(join(EXTENSION, f), "utf8").includes("ownedTabs.delete("));
  expect(offenders).toEqual([]);
  // And the function is really used where tabs are forgotten, not merely imported.
  const forgetCalls = (BACKGROUND.match(/forgetTab\(/g) || []).length;
  expect(forgetCalls).toBeGreaterThanOrEqual(8);
  const lease = readFileSync(join(EXTENSION, "window-lease.js"), "utf8");
  expect(lease).toContain("forgetTab(");
});

test("wiring: ensure_window records the tab it makes and leases the window to this agent only", () => {
  const block = caseBlock("ensure_window");
  expect(block).toContain("recordOwner(");
  // P2 (15 Dec 2026): a scoped ensure records the ephemeral window lease for
  // the caller, allocated under the window lock. The lease map is never
  // persisted - saveOwned below writes only the tab/window unions.
  expect(block).toContain("windowOwners.set(");
  expect(block).toContain("withWindowAllocLock(");
  const saveStart = BACKGROUND.indexOf("function saveOwned()");
  expect(saveStart).toBeGreaterThan(-1);
  expect(BACKGROUND.slice(saveStart, BACKGROUND.indexOf("\n}", saveStart))).not.toContain("windowOwners");
});

// Worker-start adoption (5 Dec 2026, Jay's pick "Adopt at startup"). A restart wipes `owners`
// while the union is restored from storage, so every tab a live process claimed before it is
// ours and owned by nobody: `release` by that agent closes nothing and reports nothing, and the
// tabs pile up in the shared window (the leak `release-report.md` made visible but did not fix).
// Adoption re-owns them under the reserved `recovered` id — a bookkeeping claim only.

test("worker start adopts owned-but-unattributed tabs under `recovered`", () => {
  const { ownedTabs, owners } = fixture();
  expect(RECOVERED_OWNER).toBe("recovered");
  const adopted = adoptUnattributed(ownedTabs, owners);
  // 3 is the tab with no owner; 1 and 2 belong to live agents.
  expect(adopted).toEqual([3]);
  expect(owners.get(3)).toBe("recovered");
  // The union is untouched: adoption is a claim, never a close.
  expect([...ownedTabs].sort()).toEqual([1, 2, 3]);
});

test("a tab with a live owner is never re-owned by adoption", () => {
  const { ownedTabs, owners } = fixture();
  const adopted = adoptUnattributed(ownedTabs, owners);
  expect(adopted).not.toContain(1);
  expect(adopted).not.toContain(2);
  expect(owners.get(1)).toBe("agent-A");
  expect(owners.get(2)).toBe("agent-B");
});

test("a tab not in ownedTabs is never adopted, and adoption adds nothing to the union", () => {
  // Only tabs the extension opened are ever claimed, and adoption cannot open one: it iterates
  // the union and never writes to it. The map already holds a real record for 8, a tab the union
  // does not hold (review round 2: the old row asserted on an id that appeared nowhere and could
  // not fail) - adoption must leave that record exactly as it found it.
  const ownedTabs = new Set<number>([9]);
  const owners = new Map<number, string>([[8, "agent-X"]]);
  const adopted = adoptUnattributed(ownedTabs, owners);
  expect(adopted).toEqual([9]);
  expect(owners.get(8)).toBe("agent-X");        // untouched: not this worker's to rewrite
  expect(owners.get(8)).not.toBe(RECOVERED_OWNER);
  expect([...ownedTabs]).toEqual([9]);
  // An empty union adopts nothing, whatever the map already says.
  expect(adoptUnattributed(new Set<number>(), owners)).toEqual([]);
});

test("adoption is one pass: a second adoption over the same map adopts nothing", () => {
  const { ownedTabs, owners } = fixture();
  expect(adoptUnattributed(ownedTabs, owners)).toEqual([3]);
  expect(adoptUnattributed(ownedTabs, owners)).toEqual([]);
  expect(owners.get(3)).toBe("recovered");
});

test("a release by a live agent closes no recovered tab, and still reports it", () => {
  const { ownedTabs, owners } = fixture();
  adoptUnattributed(ownedTabs, owners);
  // The refusal property is untouched: another agent's tab - and now a recovered one - is not
  // this caller's to close.
  expect(tabsForRelease(ownedTabs, owners, "agent-A")).toEqual([1]);
  // But the caller still hears about it: silence after a reload was the measured defect
  // (release-report.md, `A=[] B=[]`, two tabs left open).
  expect(unattributedFor(ownedTabs, owners, "agent-A")).toContain(3);
  expect(unattributedFor(ownedTabs, owners, "agent-A")).not.toContain(2);
});

test("an explicit includeRecovered closes recovered tabs - and never another agent's", () => {
  // "Adopted at startup so they release normally later": the report alone left the leftovers
  // closable only by the legacy agentless path, which closed everything even before adoption
  // (review round 2, finding 2). The flag is the one way an identified agent may close them.
  const { ownedTabs, owners } = fixture();
  adoptUnattributed(ownedTabs, owners);
  // Plain: A closes 1, never 2, never 3 - byte-identical to the parent commit's behaviour.
  expect(tabsForRelease(ownedTabs, owners, "agent-A")).toEqual([1]);
  // Opted in: A's own tab plus the recovered leftover.
  expect(tabsForRelease(ownedTabs, owners, "agent-A", true).sort()).toEqual([1, 3]);
  // Still never another live agent's tab, flag or no flag.
  expect(tabsForRelease(ownedTabs, owners, "agent-A", true)).not.toContain(2);
  // No agent at all fails closed, flag or no flag.
  expect(tabsForRelease(ownedTabs, owners, undefined, true)).toEqual([]);
  expect(tabsForRelease(ownedTabs, owners, "", true)).toEqual([]);
});

test("the reserved id cannot be claimed: recordOwner refuses `recovered`", () => {
  // Review round 2, finding 7: without this, any caller could claim a tab AS `recovered` and
  // then sweep it - the id has to mean "nobody live", not "a name you can take". Adoption
  // writes the id itself, so the refusal costs the one path that must work nothing.
  const owners = new Map<number, string>();
  recordOwner(owners, 4, RECOVERED_OWNER);
  expect(owners.size).toBe(0);
  recordOwner(owners, 4, "agent-A");
  expect(owners.get(4)).toBe("agent-A");
});

// The restore chain that runs once when the worker loads (`const ownedReady ...`), between its
// two anchors. That block is the one place adoption may live: it is per-worker-start, not per
// command.
function restoreBlock(): string {
  const start = BACKGROUND.indexOf("const ownedReady");
  expect(start).toBeGreaterThan(-1);
  const end = BACKGROUND.indexOf("function saveOwned", start);
  expect(end).toBeGreaterThan(start);
  return BACKGROUND.slice(start, end);
}

test("wiring: the worker-start restore adopts, no command path adopts, and the BUILD moved", () => {
  expect(restoreBlock()).toContain("adoptUnattributed(");
  // Exactly one call in background.js: the import line carries no call, so a second match would
  // be an adoption on a command path - every poll, instead of once per worker start.
  expect((BACKGROUND.match(/adoptUnattributed\(/g) || []).length).toBe(1);
  for (const name of ["claim", "release", "create_tab", "attach", "close_tab"]) {
    expect(caseBlock(name)).not.toContain("adoptUnattributed(");
  }
  // An agent's release reaches the flag only through the command: `tabsForRelease` is handed
  // `cmd.includeRecovered`, so a plain release can never close a recovered tab (finding 2).
  expect(caseBlock("release")).toContain("tabsForRelease(ownedTabs, owners, cmd.agent, cmd.includeRecovered === true)");
  // dom_click, dom_fill, and dom_key must require cmd.agent and never fall back to ownedTabs.has(tabId).
  const domActBlock = caseBlock("dom_key");
  expect(domActBlock).toContain("owners.get(tabId) === cmd.agent");
  expect(domActBlock).not.toContain("ownedTabs.has(tabId)");
  // The behaviour change carries its own BUILD stamp (background.js:1-9): the last stamp must
  // not survive it, or a live test cannot tell which build answered.
  expect(BACKGROUND).not.toContain("2026-12-05-worker-lifecycle");
  expect(BACKGROUND).not.toContain("const BUILD = '2026-12-05-adopt-unattributed'");
  expect(BACKGROUND).not.toContain("const BUILD = '2026-12-06-create-tab-agnostic'");
});
