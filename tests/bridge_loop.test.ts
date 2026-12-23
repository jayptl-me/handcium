import { expect, test } from "bun:test";
import { createBridgeLoop, createKeepAwake } from "../extension/bridge-loop.js";

// Runs the loop until `turns` commands were asked for, then parks it for good.
function harness(replies: any[], deliver = (_: any) => true) {
  const log = { taken: 0, handled: [] as any[], sent: [] as any[], slept: [] as number[] };
  let done: () => void;
  const finished = new Promise<void>((r) => { done = r; });
  const loop = createBridgeLoop({
    take: async () => {
      if (log.taken >= replies.length) { done(); return new Promise(() => {}); }
      const next = replies[log.taken++];
      if (next instanceof Error) throw next;
      return next;
    },
    handle: async (c: any) => { log.handled.push(c); return c === "silent" ? null : "answer:" + c; },
    deliver: async (a: any) => { log.sent.push(a); return deliver(a); },
    sleep: async (ms: number) => { log.slept.push(ms); },
  });
  return { loop, log, finished };
}

test("commands are run and answered in order", async () => {
  const h = harness([{ command: "a" }, { command: "b" }]);
  h.loop.start();
  await h.finished;
  expect(h.log.sent).toEqual(["answer:a", "answer:b"]);
  expect(h.log.slept).toEqual([]);
});

test("no work and an unreachable bridge both rest, and the loop goes on", async () => {
  const h = harness([null, new Error("down"), { command: "a" }]);
  h.loop.start();
  await h.finished;
  expect(h.log.slept).toEqual([500, 1000]);
  expect(h.log.sent).toEqual(["answer:a"]);
});

test("an answer the bridge missed is sent once more, a silent command never", async () => {
  let first = true;
  const h = harness([{ command: "a" }, { command: "silent" }], () => { const ok = !first; first = false; return ok; });
  h.loop.start();
  await h.finished;
  expect(h.log.sent).toEqual(["answer:a", "answer:a"]);
  expect(h.log.handled).toEqual(["a", "silent"]);
});

test("a second start does not make a second loop", async () => {
  const h = harness([{ command: "a" }]);
  expect(h.loop.active).toBe(false);
  h.loop.start();
  h.loop.start();
  await h.finished;
  expect(h.loop.active).toBe(true);
  expect(h.log.handled).toEqual(["a"]);
});

test("keep-awake starts once, and can start again after a failed call", () => {
  const ticks: (() => void)[] = [];
  let cleared = 0, fail = false;
  const timers = { setInterval: (f: () => void) => ticks.push(f), clearInterval: () => { cleared++; } };
  const k = createKeepAwake(() => { if (fail) throw new Error("gone"); }, { timers } as any);
  k.start(); k.start();
  expect(ticks.length).toBe(1);
  ticks[0]();
  expect(k.running).toBe(true);
  fail = true; ticks[0]();
  expect([k.running, cleared]).toEqual([false, 1]);
  k.start();
  expect(ticks.length).toBe(2);
});
