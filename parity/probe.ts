// R1 black-box probe: drives today's server and bridge, prints one "P<n> ..." line per observation.
import { Rig, dia, BASE } from "./lib/env";
import { writeFileSync, mkdirSync, chmodSync } from "node:fs";
import { join } from "node:path";

const out = (tag: string, v: unknown) => console.log(`${tag} ${typeof v === "string" ? v : JSON.stringify(v)}`);
const strip = (c: any) => { const { id, lease, ...rest } = c; return rest; };
const t0 = () => performance.now();
const secs = (s: number) => Math.round((performance.now() - s) / 100) / 10;

async function withRig<T>(fn: (r: Rig) => Promise<T>, bridgeEnv: Record<string, string> = {}) {
  const r = new Rig();
  await r.startBridge(bridgeEnv);
  try { return await fn(r); } finally { await r.stop(); }
}

const SAMPLE: Record<string, any> = {
  list_pages: {}, select_page: { pageId: 2 }, new_page: { url: "https://three.test/" }, close_page: { pageId: 2 },
  navigate_page: { type: "url", url: "https://x.test/" }, take_snapshot: {}, take_screenshot: {},
  click: { uid: "1_1" }, hover: { uid: "1_1" }, drag: { fromUid: "1_1", toUid: "1_2" }, fill: { uid: "1_1", value: "v" },
  fill_form: { elements: [{ uid: "1_1", value: "v" }] }, type_text: { text: "hi" }, press_key: { key: "Control+A" },
  upload_file: { uid: "1_1", filePath: "/tmp/x.txt" }, handle_dialog: { action: "dismiss", promptText: "p" },
  wait_for: { text: ["hi"], timeout: 1500 }, evaluate_script: { function: "() => 1" }, get_css_styles: { uid: "1_1" },
  list_network_requests: {}, get_network_request: {}, list_console_messages: {}, get_console_message: { msgid: 1 },
  emulate: { viewport: "800x600", colorScheme: "dark" }, resize_page: {}, dia_status: {}, dia_detach: {},
  dia_cdp: { method: "Page.reload", params: { ignoreCache: true } }, dia_claim: { url: "https://claim.test/" },
  dia_release: {}, dia_close_session: {}, dia_dom: { action: "read", tab_id: 101 },
  lighthouse_audit: {}, performance_start_trace: {}, performance_stop_trace: {}, performance_analyze_insight: {},
  screencast_start: {}, screencast_stop: {}, take_heapsnapshot: {},
};

// P1 /health with no poller, then with a poller, then with an inflight command
await withRig(async (r) => {
  out("P1 health.idle", await r.health());
  out("P1 health.badpath", (await r.raw("/nope")).status);
  out("P1 health.cmd-notoken", await r.raw("/cmd", { token: null }));
  out("P1 health.request-wrongtoken", await r.raw("/request", { method: "POST", token: "0".repeat(48), body: "{}" }));
  out("P1 health.after-refused", await r.health());
  const e = r.ext(() => null); // never answers
  await Bun.sleep(400);
  out("P1 health.polling", await r.health());
  const req = r.raw("/request", { method: "POST", body: JSON.stringify({ cmd: { type: "status" }, timeout: 3 }) });
  await Bun.sleep(1200);
  out("P1 health.inflight", await r.health());
  out("P1 request.unanswered", await req);
  out("P1 health.after-timeout", await r.health());
  e.stop();
  out("P1 request.badjson", await r.raw("/request", { method: "POST", body: "not json" }));
  out("P1 request.nocmd", await r.raw("/request", { method: "POST", body: "{}" }));
  out("P1 result.unknown-id", await r.raw("/result", { method: "POST", body: JSON.stringify({ id: "zz", ok: true, result: 1 }) }));
  out("P1 bridgelog", r.bridgeLog.slice(-1500));
});

// P2 tools/list + P3 every tool once against a plausible Dia
await withRig(async (r) => {
  const e = r.ext(dia());
  const s = await r.server();
  const tools = await s.listTools();
  writeFileSync(join(process.env.PROBE_OUT ?? ".", "tools-list.json"), JSON.stringify(tools, null, 1));
  out("P2 tools.count", tools.length);
  out("P2 tools.names", tools.map((t: any) => t.name));
  for (const t of tools) out("P2 schema." + t.name, { req: t.inputSchema?.required ?? [], props: Object.keys(t.inputSchema?.properties ?? {}) });
  for (const t of tools) {
    const before = e.cmds.length;
    const st = t0();
    let res: any;
    try { res = await s.call(t.name, SAMPLE[t.name] ?? {}, 45000); } catch (err) { res = { isError: true, text: String(err) }; }
    const wire = e.cmds.slice(before).map(strip);
    out(`P3 ${t.name}`, { args: SAMPLE[t.name] ?? {}, s: secs(st), isError: res.isError, text: (res.text ?? "").slice(0, 600),
      kinds: (res.content ?? []).map((c: any) => c.type), wire });
  }
  out("P3 server.stderr", s.stderr.slice(-1500));
  // P6 exit release: close stdin
  const before = e.cmds.length;
  const code = await s.close();
  await Bun.sleep(500);
  out("P6 exit", { code, wire: e.cmds.slice(before).map(strip), stderrTail: s.stderr.slice(-400) });
});

// P4 DIA_CALL_TIMEOUT: extension answers tab/attach/cdp but never answers eval
for (const v of ["3", "6", undefined]) {
  await withRig(async (r) => {
    r.ext(dia({ eval: () => null }));
    const s = await r.server(v === undefined ? {} : { DIA_CALL_TIMEOUT: v });
    await s.call("list_pages");
    const st = t0();
    let res: any; try { res = await s.call("evaluate_script", { function: "() => 1" }, 200000); } catch (err) { res = { isError: true, text: String(err) }; }
    out(`P4 call_timeout=${v ?? "unset"}`, { s: secs(st), isError: res.isError, text: res.text?.slice(0, 500), types: r.exts[0].cmds.map((c) => c.type) });
  });
}
// P4b what timeout does the server put on /request? use a recording fake bridge
{
  const seen: any[] = [];
  const fake = Bun.serve({ port: 0, hostname: "127.0.0.1", async fetch(req) {
    const u = new URL(req.url); let body: any = null; try { body = await req.json(); } catch {}
    seen.push({ path: u.pathname, method: req.method, body, hdrs: [...req.headers.keys()].sort() });
    if (u.pathname === "/health") return Response.json({ ok: true, pollers: 1, polls: 5, last_poll_seconds_ago: 0.1, inflight: 0 });
    return Response.json({ ok: true, result: body?.cmd?.type === "list_tabs" ? [{ tabId: 7, title: "t", url: "https://t/" }] : {} });
  } });
  for (const v of ["2", "7", undefined]) {
    seen.length = 0;
    const r = new Rig();
    const s = await r.server({ DIA_BRIDGE_URL: `http://127.0.0.1:${fake.port}`, ...(v ? { DIA_CALL_TIMEOUT: v } : {}) });
    await s.call("list_pages", {}); await s.call("wait_for", { text: ["x"], timeout: 4000 });
    await s.call("dia_dom", { action: "read", tab_id: 7, timeout: 9 });
    await s.close();
    out(`P4b fakebridge call_timeout=${v ?? "unset"}`, seen.map((x) => ({ p: x.path, m: x.method, t: x.body?.timeout, type: x.body?.cmd?.type, cmdTimeout: x.body?.cmd?.timeout, hdrs: x.hdrs })));
    await r.stop().catch(() => {});
  }
  fake.stop(true);
}

// P5 DIA_WAKE: no poller at all; shim open/osascript on PATH to see what the server would run
{
  const shim = join(process.env.PROBE_OUT ?? ".", "shim"); mkdirSync(shim, { recursive: true });
  const log = join(shim, "calls.log");
  for (const n of ["open", "osascript"]) { writeFileSync(join(shim, n), `#!/bin/sh\necho "${n} $*" >> ${log}\n`); chmodSync(join(shim, n), 0o755); }
  for (const v of ["0", "1", undefined]) {
    writeFileSync(log, "");
    await withRig(async (r) => {
      const env: Record<string, string> = { PATH: `${shim}:${process.env.PATH}`, DIA_CALL_TIMEOUT: "4" };
      if (v !== undefined) env.DIA_WAKE = v;
      const s = await r.server(env);
      if (v === undefined) delete (s as any).x;
      const st = t0();
      const res = await s.call("list_pages", {}, 120000).catch((e) => ({ isError: true, text: String(e) }));
      out(`P5 wake=${v ?? "unset(rig sets 0)"}`, { s: secs(st), isError: res.isError, text: res.text?.slice(0, 500), shimCalls: await Bun.file(log).text(), stderr: s.stderr.slice(-300) });
    });
  }
}
// P5b DIA_WAKE truly unset (rig default removed)
{
  const shim = join(process.env.PROBE_OUT ?? ".", "shim"); const log = join(shim, "calls.log"); writeFileSync(log, "");
  const r = new Rig(); await r.startBridge();
  const env = r.env({ PATH: `${shim}:${process.env.PATH}`, DIA_CALL_TIMEOUT: "4" }); delete env.DIA_WAKE;
  const { McpClient } = await import("./lib/mcp");
  const s = new McpClient((await import("./lib/env")).serverCmd(), env); await s.initialize();
  const st = t0(); const res = await s.call("list_pages", {}, 120000).catch((e) => ({ isError: true, text: String(e) }));
  out("P5b wake=unset", { s: secs(st), isError: res.isError, text: res.text?.slice(0, 500), shimCalls: await Bun.file(log).text() });
  s.kill(); await r.stop();
}
// P7 keep-alive: a refused POST with a body, then /health on the SAME connection (raw socket)
await withRig(async (r) => {
  const sock = await Bun.connect({ hostname: "127.0.0.1", port: Number(new URL(BASE).port), socket: {
    data(_s, d) { (globalThis as any).__p7 = ((globalThis as any).__p7 ?? "") + new TextDecoder().decode(d); }, } });
  sock.write("POST /request HTTP/1.1\r\nHost: 127.0.0.1\r\nContent-Type: application/json\r\nContent-Length: 2\r\nx-bridge-token: bad\r\n\r\n{}");
  await Bun.sleep(300);
  sock.write(`GET /health HTTP/1.1\r\nHost: 127.0.0.1\r\nx-bridge-token: ${r.token}\r\n\r\n`);
  await Bun.sleep(500); sock.end();
  const txt: string = (globalThis as any).__p7 ?? "";
  out("P7 keepalive.statuslines", txt.split("\r\n").filter((l) => l.startsWith("HTTP/")));
  out("P7 keepalive.has501", txt.includes("501"));
  // and a refused tokenless GET + wrong-token GET poll, each on its own connection
  await r.raw("/cmd", { token: null }); out("P7 health.after-bare-get", await r.health());
  await r.raw("/cmd", { token: "f".repeat(48) }); out("P7 health.after-badtoken-poll", await r.health());
  const e = r.ext(() => ({ ok: true, result: 1 })); await Bun.sleep(400); e.stop();
  out("P7 health.after-good-poll", await r.health());
});
// P8 ack rules: a confirming poller that never acks; does the command come back with a new lease?
await withRig(async (r) => {
  const seen: any[] = [];
  const st = t0();
  const poll = async () => { const res = await r.raw("/cmd?ack=1"); return res.status === 200 ? res.json : null; };
  const req = r.raw("/request", { method: "POST", body: JSON.stringify({ cmd: { type: "status" }, timeout: 25 }) });
  const first = await poll(); seen.push({ s: secs(st), lease: first?.lease, id: first?.id, keys: first && Object.keys(first) });
  const second = await poll(); seen.push({ s: secs(st), lease: second?.lease, id: second?.id });
  const lateAck = await r.raw("/ack", { method: "POST", body: JSON.stringify({ id: first?.id, lease: first?.lease }) });
  const goodAck = second ? await r.raw("/ack", { method: "POST", body: JSON.stringify({ id: second.id, lease: second.lease }) }) : null;
  const noId = await r.raw("/ack", { method: "POST", body: JSON.stringify({ lease: "x" }) });
  if (second) await r.raw("/result", { method: "POST", body: JSON.stringify({ id: second.id, ok: true, result: "done" }) });
  out("P8 ack.replay", { seen, lateAck: [lateAck.status, lateAck.body], goodAck: goodAck && [goodAck.status, goodAck.body], noId: [noId.status, noId.body], answer: (await req).json });
  // non-confirming poller (no ack=1): never replayed
  const req2 = r.raw("/request", { method: "POST", body: JSON.stringify({ cmd: { type: "status" }, timeout: 8 }) });
  const p1 = await r.raw("/cmd"); const st2 = t0(); const p2 = await r.raw("/cmd");
  out("P8 noack", { first: p1.status, firstKeys: p1.json && Object.keys(p1.json), second: p2.status, secondWait: secs(st2), answer: (await req2).json });
  // how long does an empty poll wait before 204?
  const st3 = t0(); const empty = await r.raw("/cmd?ack=1"); out("P8 emptypoll", { status: empty.status, s: secs(st3) });
});
out("PDONE", BASE);
process.exit(0);
