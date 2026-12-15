// Outside-in parity suite for dia-mcp. Asserts behaviour from diamcp-spec-2026-12-06.md only:
// the MCP server over stdio, the bridge over HTTP, a fake extension polling the bridge. No Dia needed.
// Run: DIAMCP_ROOT=<repo> DIAMCP_PY=<python> bun test parity/   (or DIAMCP_SERVER_CMD / DIAMCP_BRIDGE_CMD)
import { describe, test, expect, beforeEach, afterEach } from "bun:test";
import { Rig, dia, TABS, BASE } from "./lib/env";
import { signedFetch } from "../extension/bridge-auth.js";

const T = 60_000;
// DIAMCP_LEGACY=1 marks a run against today's Python code: tests for its two known defects are skipped.
const LEGACY = process.env.DIAMCP_LEGACY === "1";
let r: Rig;
beforeEach(async () => { r = new Rig(); await r.startBridge(); });
afterEach(async () => { await r.stop(); });

const EXPECTED_TOOLS = [
  "list_pages", "select_page", "new_page", "close_page", "navigate_page", "take_snapshot", "take_screenshot",
  "click", "hover", "drag", "fill", "fill_form", "type_text", "press_key", "upload_file", "handle_dialog",
  "wait_for", "evaluate_script", "get_css_styles", "list_network_requests", "get_network_request",
  "list_console_messages", "get_console_message", "emulate", "resize_page", "lighthouse_audit",
  "performance_start_trace", "performance_stop_trace", "performance_analyze_insight", "screencast_start",
  "screencast_stop", "take_heapsnapshot", "dia_status", "dia_detach", "dia_cdp", "dia_claim", "dia_release",
  "dia_close_session", "dia_dom",
];
const UNAVAILABLE = ["lighthouse_audit", "performance_start_trace", "performance_stop_trace",
  "performance_analyze_insight", "screencast_start", "screencast_stop", "take_heapsnapshot"];

describe("bridge HTTP (spec 2)", () => {
  test("GET /health requires a token and carries the diagnosis fields", async () => {
    expect((await r.raw("/health", { token: null })).status).toBe(403);
    const h = await r.health();
    for (const k of ["ok", "queued", "leases", "leased_oldest_seconds", "pollers", "polls", "last_poll_seconds_ago", "inflight", "inflight_oldest_seconds",
      "refused_polls", "last_refused_seconds_ago", "refused_since_poll"]) expect(h).toHaveProperty(k);
    expect(h.ok).toBe(true);
    expect(h.inflight).toBe(0);
  });

  test("every other endpoint refuses a missing or wrong token with 403", async () => {
    const bare = await r.raw("/cmd", { token: null });
    expect(bare.status).toBe(403);
    expect(bare.json.ok).toBe(false);
    expect(bare.json.error).toContain("missing or bad x-bridge-token");
    expect(bare.json.error).toContain("hold different tokens");
    expect(bare.json.error).toContain("rotate-token.py --apply");
    expect((await r.raw("/request", { method: "POST", token: "0".repeat(48), body: "{}" })).status).toBe(403);
    expect((await r.raw("/ack", { method: "POST", token: null, body: "{}" })).status).toBe(403);
    expect((await r.raw("/result", { method: "POST", token: null, body: "{}" })).status).toBe(403);
  });

  test("a poll with a wrong token is counted on /health; a bare tokenless GET is not", async () => {
    await r.raw("/cmd", { token: null });
    expect((await r.health()).refused_polls).toBe(0);
    await r.raw("/cmd", { token: "f".repeat(48) });
    const h = await r.health();
    expect(h.refused_polls).toBe(1);
    expect(h.refused_since_poll).toBe(true);
  });

  test("invalid Host and untrusted Origin are rejected with 403 and do not increment refused_polls", async () => {
    // Untrusted web Origin on /cmd with bad token -> 403, refused_polls stays 0.
    const badOrigin = await fetch(`${BASE}/cmd`, {
      headers: { Origin: "https://evil.example", "x-bridge-token": "f".repeat(48), connection: "close" },
    });
    expect(badOrigin.status).toBe(403);
    expect((await r.health()).refused_polls).toBe(0);

    // Non-loopback Host header via raw socket -> 403, refused_polls stays 0.
    let rawResp = "";
    const sock = await Bun.connect({
      hostname: "127.0.0.1",
      port: Number(new URL(BASE).port),
      socket: { data(_s, d) { rawResp += new TextDecoder().decode(d); } },
    });
    sock.write("GET /cmd HTTP/1.1\r\nHost: evil.example\r\nx-bridge-token: bad\r\nConnection: close\r\n\r\n");
    await Bun.sleep(300);
    sock.end();
    expect(rawResp).toContain("403");
    expect((await r.health()).refused_polls).toBe(0);
  });

  test("extension HMAC mutual auth round-trips /cmd, /ack, and /result without sending x-bridge-token", async () => {
    const reqP = r.raw("/request", {
      method: "POST",
      body: JSON.stringify({ cmd: { type: "status" }, timeout: 10 }),
    });
    const polled = await signedFetch(fetch, BASE, r.token, "/cmd?ack=1", { method: "GET" });
    expect(polled).not.toBeNull();
    expect(polled!.status).toBe(200);
    const cmd = polled!.json();
    expect(cmd.type).toBe("status");

    const acked = await signedFetch(fetch, BASE, r.token, "/ack", {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({ id: cmd.id, lease: cmd.lease }),
    });
    expect(acked).not.toBeNull();
    expect(acked!.status).toBe(200);

    const posted = await signedFetch(fetch, BASE, r.token, "/result", {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({ id: cmd.id, ok: true, result: "hmac-parity-ok" }),
    });
    expect(posted).not.toBeNull();
    expect(posted!.status).toBe(200);

    const res = await reqP;
    expect(res.status).toBe(200);
    expect(res.json).toMatchObject({ ok: true, result: "hmac-parity-ok" });
  }, T);

  test("/request round-trips through a poller; the bridge mints the id", async () => {
    const e = r.ext((c) => ({ ok: true, result: { echo: c.type, n: c.n } }));
    const res = await r.raw("/request", { method: "POST", body: JSON.stringify({ cmd: { type: "status", id: "mine", n: 7 }, timeout: 10 }) });
    expect(res.status).toBe(200);
    expect(res.json.ok).toBe(true);
    expect(res.json.result).toEqual({ echo: "status", n: 7 });
    expect(e.cmds[0].id).not.toBe("mine");
    expect(String(res.json.id)).toBe(String(e.cmds[0].id));
    expect(e.cmds[0]).toHaveProperty("lease");
  }, T);

  test("an error result from the extension reaches the caller as ok:false", async () => {
    r.ext(() => ({ ok: false, error: "tab is gone" }));
    const res = await r.raw("/request", { method: "POST", body: JSON.stringify({ cmd: { type: "status" }, timeout: 10 }) });
    expect(res.json.ok).toBe(false);
    expect(res.json.error).toContain("tab is gone");
  }, T);

  test("a request no poller started is withdrawn, and its late ack is refused", async () => {
    const res = await r.raw("/request", { method: "POST", body: JSON.stringify({ cmd: { type: "status" }, timeout: 1 }) });
    expect(res.json.ok).toBe(false);
    expect(res.json.started).toBe(false);
    expect(res.json.withdrawn).toBe(true);
    expect((await r.health()).inflight).toBe(0);
    // the queue is empty afterwards: a fresh poller gets nothing for it
    const e = r.ext(() => ({ ok: true, result: 1 }));
    await Bun.sleep(1500);
    expect(e.cmds.length).toBe(0);
    const late = await r.raw("/ack", { method: "POST", body: JSON.stringify({ id: res.json.id ?? "x", lease: "x" }) });
    expect(late.json?.ok === true).toBe(false);
  }, T);

  test("reload_extension while a command is in flight is refused with 409 (bare and inside a batch)", async () => {
    r.ext(() => null); // takes the command and never answers
    const held = r.raw("/request", { method: "POST", body: JSON.stringify({ cmd: { type: "status" }, timeout: 6 }) });
    for (let i = 0; i < 30 && (await r.health()).inflight === 0; i++) await Bun.sleep(100);
    expect((await r.health()).inflight).toBeGreaterThan(0);
    for (const cmd of [{ type: "reload_extension" }, { type: "batch", cmds: [{ type: "batch", cmds: [{ type: "reload_extension" }] }] }]) {
      const res = await r.raw("/request", { method: "POST", body: JSON.stringify({ cmd, timeout: 2 }) });
      expect(res.status).toBe(409);
      expect(res.body).toContain("/health shows inflight 0");
      expect(res.body).toContain("force:true");
    }
    await held;
  }, T);
});

describe("bridge delivery rules (spec 2.3, probe P8)", () => {
  test("a confirming poller that never acks loses the command to the next poll, with a new lease", async () => {
    const req = r.raw("/request", { method: "POST", body: JSON.stringify({ cmd: { type: "status" }, timeout: 20 }) });
    const first = (await r.raw("/cmd?ack=1")).json;
    const second = (await r.raw("/cmd?ack=1")).json;
    expect(second.id).toBe(first.id);
    expect(second.lease).not.toBe(first.lease);
    const late = await r.raw("/ack", { method: "POST", body: JSON.stringify({ id: first.id, lease: first.lease }) });
    expect(late.status).toBe(409);
    expect(late.json.ok).toBe(false);
    expect((await r.raw("/ack", { method: "POST", body: JSON.stringify({ id: second.id, lease: second.lease }) })).json.ok).toBe(true);
    expect((await r.raw("/ack", { method: "POST", body: JSON.stringify({ lease: 1 }) })).status).toBe(400);
    await r.raw("/result", { method: "POST", body: JSON.stringify({ id: second.id, ok: true, result: "done" }) });
    expect((await req).json).toMatchObject({ ok: true, result: "done" });
  }, T);

  test("a started request that times out says started:true, withdrawn:false", async () => {
    r.ext(() => null);
    const res = await r.raw("/request", { method: "POST", body: JSON.stringify({ cmd: { type: "status" }, timeout: 2 }) });
    expect(res.json).toMatchObject({ ok: false, started: true, withdrawn: false });
    expect(res.json.error).toContain("timeout waiting for extension");
  }, T);

  // Known defect D2 (probe P7): a refused request's body is left unread and poisons the next request on
  // the same keep-alive connection (501 "Unsupported method ('{}GET')"). Skipped for the legacy run only.
  test.skipIf(LEGACY)("a refused POST with a body does not poison the next request on the same connection", async () => {
    let got = "";
    const sock = await Bun.connect({ hostname: "127.0.0.1", port: Number(new URL(BASE).port), socket: { data(_s, d) { got += new TextDecoder().decode(d); } } });
    sock.write("POST /request HTTP/1.1\r\nHost: 127.0.0.1\r\nContent-Type: application/json\r\nContent-Length: 2\r\nx-bridge-token: bad\r\n\r\n{}");
    await Bun.sleep(300);
    sock.write(`GET /health HTTP/1.1\r\nHost: 127.0.0.1\r\nx-bridge-token: ${r.token}\r\n\r\n`);
    await Bun.sleep(600); sock.end();
    expect(got).toContain("403");
    expect(got).not.toContain("501");
  }, T);
});

describe("MCP server over stdio (spec 3)", () => {
  test("serves exactly the 39 tools", async () => {
    r.ext(dia());
    const s = await r.server();
    const names = (await s.listTools()).map((t: any) => t.name).sort();
    expect(names).toEqual([...EXPECTED_TOOLS].sort());
  }, T);

  test("list_pages prints '## Pages' and one 'N: title (url)' line per tab", async () => {
    r.ext(dia());
    const s = await r.server();
    const res = await s.call("list_pages");
    expect(res.isError).toBe(false);
    expect(res.text.startsWith("## Pages")).toBe(true);
    TABS.forEach((t, i) => expect(res.text).toContain(`${i + 1}: ${t.title} (${t.url})`));
  }, T);

  test("an unknown pageId is an error and attaches nothing", async () => {
    const e = r.ext(dia());
    const s = await r.server();
    await s.call("list_pages");
    const res = await s.call("select_page", { pageId: 99 });
    expect(res.isError).toBe(true);
    expect(res.text).toContain("unknown pageId 99");
    expect(e.ofType("attach").length).toBe(0);
  }, T);

  test("naming a live page attaches to its tab", async () => {
    const e = r.ext(dia());
    const s = await r.server();
    await s.call("list_pages");
    await s.call("select_page", { pageId: 2 });
    expect(e.ofType("attach").map((c) => c.tabId)).toContain(202);
  }, T);

  test("tools that need a real devtools front end refuse in one sentence", async () => {
    r.ext(dia());
    const s = await r.server();
    for (const n of UNAVAILABLE) {
      const res = await s.call(n, {});
      expect(res.isError).toBe(true);
      expect(res.text).toContain("not available when driving Dia");
    }
  }, T);

  test("every command from one server carries the same 12-hex agent id", async () => {
    const e = r.ext(dia());
    const s = await r.server();
    await s.call("list_pages");
    await s.call("select_page", { pageId: 1 });
    const agents = new Set(e.cmds.map((c) => c.agent));
    expect(agents.size).toBe(1);
    expect([...agents][0]).toMatch(/^[0-9a-f]{12}$/);
  }, T);

  test("two servers carry different agent ids", async () => {
    const e = r.ext(dia());
    const a = await r.server(); const b = await r.server();
    await a.call("list_pages"); await b.call("list_pages");
    expect(new Set(e.cmds.map((c) => c.agent)).size).toBe(2);
  }, T);

  test("wait_for polls the page with eval and gives up after its own timeout", async () => {
    const e = r.ext(dia());
    const s = await r.server();
    await s.call("list_pages");
    const res = await s.call("wait_for", { text: ["hello"], timeout: 1500 });
    expect(res.isError).toBe(true);
    expect(res.text).toContain("appeared within 1500");
    const evals = e.ofType("eval");
    expect(evals.length).toBeGreaterThan(0);
    expect(String(evals[0].expression)).toContain("hello");
  }, T);

  test("dia_dom refuses an unknown action and sends nothing", async () => {
    const e = r.ext(dia());
    const s = await r.server();
    const before = e.cmds.length;
    const res = await s.call("dia_dom", { action: "explode", tab_id: 101 });
    expect(res.isError).toBe(true);
    expect(e.cmds.slice(before).filter((c) => String(c.type).startsWith("dom_")).length).toBe(0);
  }, T);

  // The scoped protocol has no direct DOM command: every dia_dom action
  // refuses and sends nothing (tools2.go registers it unavailable).
  test("dia_dom read refuses and sends no dom_read", async () => {
    const e = r.ext(dia());
    const s = await r.server();
    const res = await s.call("dia_dom", { action: "read", tab_id: 101 });
    expect(res.isError).toBe(true);
    expect(e.ofType("dom_read").length).toBe(0);
  }, T);

  test("dia_claim never sends force", async () => {
    const e = r.ext(dia({ ensure_window: () => ({ ok: true, result: { windowId: 5 } }), claim: (c) => ({ ok: true, result: { tabId: 303, windowId: c.windowId ?? 5, ours: true, ownerVerified: true } }) }));
    const s = await r.server();
    await s.call("dia_claim", { url: "https://claim.test/" });
    const claims = e.ofType("claim");
    expect(claims.length).toBeGreaterThan(0);
    for (const c of claims) expect(c.force).toBeUndefined();
  }, T);

  // Spec 2.7. Today's Python server sends NO release when stdin closes: its token read fails during
  // interpreter shutdown (probe P6, 6 Dec). Known defect D1: skipped for the legacy run only.
  test.skipIf(LEGACY)("ending the session sends exactly one release for its own agent", async () => {
    const e = r.ext(dia());
    const s = await r.server();
    await s.call("list_pages");
    const agent = e.cmds[0].agent;
    await s.close();
    await Bun.sleep(800);
    expect(e.ofType("release").filter((c) => c.agent === agent).length).toBe(1);
  }, T);

  test("dia_release sends one release for this agent and returns the extension's answer", async () => {
    const e = r.ext(dia({ release: () => ({ ok: true, result: {
      closed: [7], detached: [], failedToClose: [], failedToDetach: [], unattributed: [],
    } }) }));
    const s = await r.server();
    const res = await s.call("dia_release", {});
    expect(res.isError).toBe(false);
    expect(JSON.parse(res.text).closed).toEqual([7]);
    expect(JSON.parse(res.text).complete).toBe(true);
    expect(e.ofType("release").length).toBe(1);
  }, T);

  test("DIA_CALL_TIMEOUT bounds a page command the extension never answers", async () => {
    const e = r.ext(dia({ eval: () => null }));
    const s = await r.server({ DIA_CALL_TIMEOUT: "3" });
    await s.call("list_pages");
    const st = performance.now();
    const res = await s.call("evaluate_script", { function: "() => 1" });
    const took = (performance.now() - st) / 1000;
    expect(res.isError).toBe(true);
    // A started command whose reply never lands is unconfirmed, never
    // replayed: the bridge answers ERR_SCOPED_UNCONFIRMED.
    expect(res.text).toContain("ERR_SCOPED_UNCONFIRMED");
    expect(res.text).toContain("do not replay");
    expect(took).toBeGreaterThan(2.5);
    expect(took).toBeLessThan(15);
    expect(e.ofType("eval").length).toBe(1); // a started command is never re-sent
  }, T);
});
