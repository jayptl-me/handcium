// A command that hangs must not block every command after it (1 Dec 2026).
// Seen live: dom_read on a background tab Dia had frozen never returned, the extension's
// single poll loop waited on it for ever, and the next list_tabs was never even taken.
// Run with: bun test tests/run_limits.test.ts
import { expect, test } from "bun:test";
import { collectBudgetMs, commandLimitMs, frozenTabRefusal, runWithLimit } from "../extension/run-limits.js";

test("a hung command gives up at its limit and says it may still finish", async () => {
  const t0 = Date.now();
  const never = new Promise(() => {});
  await expect(runWithLimit(never, 150, "dom_read")).rejects.toThrow(/did not finish.*may still finish/);
  expect(Date.now() - t0).toBeLessThan(1000);
});

test("a command that finishes in time returns its result", async () => {
  expect(await runWithLimit(Promise.resolve(7), 1000, "status")).toBe(7);
});

test("limits: wait_for and tab_go get room for their own wait; others a default", () => {
  expect(commandLimitMs({ type: "dom_read" })).toBe(45000);
  expect(commandLimitMs({ type: "wait_for", timeout: 50 })).toBe(60000);
  expect(commandLimitMs({ type: "tab_go", wait: 0 })).toBe(15000);
  expect(commandLimitMs({ type: "tab_go" })).toBe(30000);
  expect(commandLimitMs({ type: "wait_for", timeout: 9999 })).toBe(300000);
  expect(commandLimitMs(null)).toBe(45000);
  expect(commandLimitMs({ type: "tab_go", wait: "abc" })).toBe(30000);
  expect(commandLimitMs({ type: "wait_for", timeout: "abc" })).toBe(25000);
});

test("page work on a frozen or discarded tab is refused with a plain next step", () => {
  expect(frozenTabRefusal({ id: 5, frozen: true }, "dom_read")).toContain("tab_go");
  expect(frozenTabRefusal({ id: 5, discarded: true }, "dom_click")).toContain("discarded");
  expect(frozenTabRefusal({ id: 5 }, "dom_read")).toBe(null);
  // Tab-level commands are how you recover, so they are never refused.
  expect(frozenTabRefusal({ id: 5, frozen: true }, "tab_go")).toBe(null);
  expect(frozenTabRefusal({ id: 5, discarded: true }, "close_tab")).toBe(null);
  expect(frozenTabRefusal(null, "dom_read")).toBe(null);
});

// dom_collect walks a long chat step by step (4 Dec 2026). Its in-page budget must end before
// the command's own limit, or the loop moves on and the rows already read are lost.
test("dom_collect's budget ends inside its command limit", () => {
  for (const b of [undefined, 5, 40, 100, 9999]) {
    const cmd = { type: "dom_collect", budget: b };
    expect(collectBudgetMs(cmd)).toBeLessThan(commandLimitMs(cmd) - 5000);
    expect(collectBudgetMs(cmd)).toBeGreaterThanOrEqual(5000);
  }
  expect(collectBudgetMs({ type: "dom_collect" })).toBe(40000);
  expect(collectBudgetMs({ type: "dom_collect", budget: 9999 })).toBe(240000);
});

test("dom_scroll's limit covers its steps and waits", () => {
  const cmd = { type: "dom_scroll", steps: 50, waitMs: 5000 };
  expect(commandLimitMs(cmd)).toBeGreaterThan(50 * 5000);
  expect(commandLimitMs({ type: "dom_scroll" })).toBe(45000);
});
