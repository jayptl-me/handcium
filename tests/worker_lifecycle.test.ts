// Row 16 (4 Dec 2026): after `reload_extension` the worker answered twice and then went
// silent: the bridge showed `pollers: 0 … last_poll_seconds_ago: 209.0`, and `open -a Dia`
// was what brought it back. Nothing recorded WHICH event recovered it, so the candidate fix
// ("restart the loop from the alarm or the startup event") was a guess about the browser.
//
// `status` now answers three facts about this worker: when it started, what last woke it, and
// which alarms the browser still holds. With those, a reload is readable instead of mysterious:
// `wakeReason` says whether the keepalive alarm fired, or a window focus, or a message.
//
// A static read, like this repo's other wiring checks, because `background.js` needs a browser
// and cannot be imported here. What is asserted is the thing that was missing: the fields exist,
// and NO wake call site forgets to say why it woke the worker.
//
// Run with: bun test tests/worker_lifecycle.test.ts
import { expect, test } from "bun:test";
import { readFileSync } from "node:fs";

const SRC = readFileSync(new URL("../extension/background.js", import.meta.url), "utf8");

/** The event wiring at the bottom of the worker: every `wake(...)` call outside a comment. */
function wakeCalls(): string[] {
  return SRC.split("\n")
    .map((line) => line.trim())
    .filter((line) => /(^|[^.\w])wake\(/.test(line) && !line.startsWith("//"))
    .filter((line) => !line.startsWith("function wake"));
}

test("status reports the worker's own lifecycle", () => {
  // Read the reply, not the file: these three lines are what a probe sees after a reload.
  expect(SRC).toContain("workerStartedAt: WORKER_STARTED_AT");
  expect(SRC).toContain("wakeReason, wakingSince");
  expect(SRC).toContain("alarms: await chrome.alarms.getAll()");
});

test("every wake call site says what woke the worker", () => {
  const calls = wakeCalls();
  // Guard against a vacuous pass: the wiring has to be there before "all of them name a reason"
  // can mean anything.
  expect(calls.length).toBeGreaterThanOrEqual(8);
  const silent = calls.filter((line) => /(^|[^.\w])wake\(\s*\)/.test(line));
  expect(silent).toEqual([]);
});

test("the keepalive alarm is the one that names 'alarm'", () => {
  // The alarm is the mechanism row 16's fix would rest on, so its reason must be its own name.
  const alarm = wakeCalls().filter((line) => line.includes("onAlarm"));
  expect(alarm).toEqual([expect.stringContaining("wake('alarm')")]);
});

test("the worker has one loop, and only wake() starts it", () => {
  // That a second start does nothing is proved in bridge_loop.test.ts.
  expect(SRC.match(/createBridgeLoop\(/g)?.length).toBe(1);
  expect(SRC.match(/bridgeLoop\.start\(\)/g)?.length).toBe(1);
  expect(SRC).toContain("polling: bridgeLoop.active, heartbeat: keepAwake.running");
});
