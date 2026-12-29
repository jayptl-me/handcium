// Behavioral test for keepalive alarm wake wiring (restored after worker_lifecycle cut).
import { expect, test } from "bun:test";
import { readFileSync } from "node:fs";

const SRC = readFileSync(new URL("../extension/background.js", import.meta.url), "utf8");

test("keepalive alarm invokes wake(\x27alarm\x27) and ignores unrelated alarms", () => {
  const line = SRC.split("\n").find((l) => l.includes("chrome.alarms.onAlarm.addListener("));
  expect(line).toBeDefined();
  const calls: unknown[][] = [];
  let listener: ((a: { name: string }) => void) | null = null;
  const chrome = { alarms: { onAlarm: { addListener: (fn: (a: { name: string }) => void) => { listener = fn; } } } };
  const wake = (...args: unknown[]) => { calls.push(args); };
  const fn = new Function("chrome", "wake", line!);
  fn(chrome, wake);
  expect(listener).not.toBeNull();
  listener!({ name: "other" });
  expect(calls).toEqual([]);
  listener!({ name: "keepalive" });
  expect(calls).toEqual([["alarm"]]);
});
