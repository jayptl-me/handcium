// Per-tab CDP capture and interception state isolation.
//
// Run with: bun test tests/tab_state.test.ts
import { expect, test } from "bun:test";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import {
  buildInterceptCommand,
  clearTabCapture,
  deleteTabState,
  getTabState,
  recordDebuggerEvent,
} from "../extension/tab-state.js";

const HERE = import.meta.dir;
const BACKGROUND = readFileSync(join(HERE, "..", "extension", "background.js"), "utf8");

test("network, console, and dialog events stay isolated per tabId", () => {
  const tabStates = new Map();

  recordDebuggerEvent(tabStates, 101, "Network.requestWillBeSent", {
    requestId: "req-1",
    type: "Fetch",
    request: { url: "https://a.example/secret", method: "GET", headers: { Authorization: "Bearer secret-A" } },
  });
  recordDebuggerEvent(tabStates, 101, "Network.responseReceived", {
    requestId: "req-1",
    response: { status: 200, statusText: "OK", mimeType: "application/json", headers: { "set-cookie": "sid=A" } },
  });
  recordDebuggerEvent(tabStates, 101, "Runtime.consoleAPICalled", {
    type: "log",
    args: [{ value: "token-from-A" }],
  });
  recordDebuggerEvent(tabStates, 101, "Page.javascriptDialogOpening", {
    type: "alert",
    message: "dialog-A",
    url: "https://a.example/",
  });

  recordDebuggerEvent(tabStates, 202, "Network.requestWillBeSent", {
    requestId: "req-1", // same requestId on a different tab must not collide
    type: "Fetch",
    request: { url: "https://b.example/public", method: "POST", headers: { Authorization: "Bearer secret-B" } },
  });
  recordDebuggerEvent(tabStates, 202, "Runtime.consoleAPICalled", {
    type: "warn",
    args: [{ value: "msg-from-B" }],
  });

  const stA = getTabState(tabStates, 101);
  const stB = getTabState(tabStates, 202);

  expect([...stA.net.values()].map((r) => r.url)).toEqual(["https://a.example/secret"]);
  expect(stA.net.get("req-1").reqHeaders.Authorization).toBe("Bearer secret-A");
  expect(stA.consoleLog.map((e) => e.text)).toEqual(["token-from-A"]);
  expect(stA.lastDialog?.message).toBe("dialog-A");

  expect([...stB.net.values()].map((r) => r.url)).toEqual(["https://b.example/public"]);
  expect(stB.net.get("req-1").reqHeaders.Authorization).toBe("Bearer secret-B");
  expect(stB.consoleLog.map((e) => e.text)).toEqual(["msg-from-B"]);
  expect(stB.lastDialog).toBeNull();
});

test("attaching Tab B clears only Tab B's capture state and preserves Tab A's", () => {
  const tabStates = new Map();

  recordDebuggerEvent(tabStates, 101, "Network.requestWillBeSent", {
    requestId: "req-a",
    type: "XHR",
    request: { url: "https://a.example/api", method: "GET", headers: {} },
  });
  recordDebuggerEvent(tabStates, 101, "Runtime.consoleAPICalled", {
    type: "log",
    args: [{ value: "log-A" }],
  });
  recordDebuggerEvent(tabStates, 101, "Page.javascriptDialogOpening", {
    type: "confirm",
    message: "confirm-A",
    url: "https://a.example/",
  });

  recordDebuggerEvent(tabStates, 202, "Runtime.consoleAPICalled", {
    type: "log",
    args: [{ value: "stale-B" }],
  });

  // Simulates `case 'attach'` on Tab B.
  clearTabCapture(tabStates, 202);

  const stA = getTabState(tabStates, 101);
  const stB = getTabState(tabStates, 202);
  expect(stA.net.size).toBe(1);
  expect(stA.consoleLog.map((e) => e.text)).toEqual(["log-A"]);
  expect(stA.lastDialog?.message).toBe("confirm-A");

  expect(stB.net.size).toBe(0);
  expect(stB.consoleLog).toEqual([]);
  expect(stB.lastDialog).toBeNull();
});

test("mock rules are scoped per tab and Fetch replies only match the source tab's rules", () => {
  const tabStates = new Map();
  const stA = getTabState(tabStates, 101);
  const stB = getTabState(tabStates, 202);

  stA.mockRules = [{ urlPattern: "*/api/user", status: 201, body: '{"user":"A"}', contentType: "application/json" }];
  stB.mockRules = [];

  const replyA = buildInterceptCommand(stA.mockRules, {
    requestId: "fetch-1",
    request: { url: "https://app.example/api/user" },
  });
  expect(replyA.method).toBe("Fetch.fulfillRequest");
  expect(replyA.params.requestId).toBe("fetch-1");
  expect(replyA.params.responseCode).toBe(201);

  const replyB = buildInterceptCommand(stB.mockRules, {
    requestId: "fetch-2",
    request: { url: "https://app.example/api/user" },
  });
  expect(replyB).toEqual({
    method: "Fetch.continueRequest",
    params: { requestId: "fetch-2" },
  });
});

test("buildInterceptCommand base64-encodes multi-byte UTF-8 mock bodies without unescape", () => {
  const utf8Body = '{"greeting":"café — 日本語 🚀"}';
  const rules = [{ urlPattern: "*/api/utf8", status: 200, body: utf8Body, contentType: "application/json" }];
  const reply = buildInterceptCommand(rules, {
    requestId: "fetch-utf8",
    request: { url: "https://app.example/api/utf8" },
  });
  expect(reply.method).toBe("Fetch.fulfillRequest");
  expect(Buffer.from(reply.params.body, "base64").toString("utf8")).toBe(utf8Body);

  const tabStateSrc = readFileSync(join(HERE, "..", "extension", "tab-state.js"), "utf8");
  expect(tabStateSrc).not.toContain("unescape(");
});

test("detaching or closing a tab deletes its per-tab state entry without affecting other tabs", () => {
  const tabStates = new Map();
  recordDebuggerEvent(tabStates, 101, "Runtime.consoleAPICalled", {
    type: "log",
    args: [{ value: "A" }],
  });
  recordDebuggerEvent(tabStates, 202, "Runtime.consoleAPICalled", {
    type: "log",
    args: [{ value: "B" }],
  });

  expect(deleteTabState(tabStates, 101)).toBe(true);
  expect(tabStates.has(101)).toBe(false);
  expect(tabStates.has(202)).toBe(true);
  expect(tabStates.get(202).consoleLog.map((e) => e.text)).toEqual(["B"]);
});

test("wiring: background.js replaces global CDP singletons with tabStates and cleans up on detach/remove", () => {
  expect(BACKGROUND).toContain("from './tab-state.js'");
  expect(BACKGROUND).toContain("const tabStates = new Map();");
  expect(BACKGROUND).not.toContain("const net = new Map();");
  expect(BACKGROUND).not.toContain("const consoleLog = [];");
  expect(BACKGROUND).not.toContain("let mockRules = [];");
  expect(BACKGROUND).not.toContain("let lastDialog = null;");
  expect(BACKGROUND).not.toContain("let lastDrag = null;");
  expect(BACKGROUND).not.toContain("let initScripts = [];");

  // Event capture routes by source.tabId and Fetch replies use sendTo(tabId, ...).
  expect(BACKGROUND).toContain("recordDebuggerEvent(tabStates, tabId, method, params)");
  expect(BACKGROUND).toContain("handleIntercept(tabId, params)");
  expect(BACKGROUND).toContain("sendTo(tabId, reply.method, reply.params)");

  // Attach clears only the target tab's capture state.
  expect(BACKGROUND).toContain("clearTabCapture(tabStates, tabId);");

  // Cleanup via shared clearAttachment (detachOwned, onDetach, onRemoved, release, close_tab) and onRemoved.
  const deleteCalls = BACKGROUND.match(/deleteTabState\(tabStates,/g) || [];
  expect(deleteCalls.length).toBeGreaterThanOrEqual(2);
  const detachCleanupCalls = BACKGROUND.match(/clearAttachment\(/g) || [];
  expect(detachCleanupCalls.length).toBeGreaterThanOrEqual(3);

  // BUILD was bumped for this change.
  expect(BACKGROUND).not.toContain("const BUILD = '2026-12-11-fail-closed-agent-checks'");
});
