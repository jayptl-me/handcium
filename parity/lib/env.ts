// Starts the system under test: one bridge (HTTP) and MCP server processes (stdio), with a throwaway token.
// Configure with env (all optional except one of ROOT or the two CMDs):
//   DIAMCP_ROOT        repo root of the implementation under test (Python today)
//   DIAMCP_PY          python for the Python implementation (default python3)
//   DIAMCP_BRIDGE_CMD  JSON array, e.g. ["/x/diamcp","bridge","serve"]  (default: PY ROOT/tools/bridge.py serve)
//   DIAMCP_SERVER_CMD  JSON array, e.g. ["/x/diamcp","mcp"]             (default: PY ROOT/mcp_server.py)
//   DIAMCP_PORT        bridge port (default 9777; the bridge listens there)
import { mkdtempSync, writeFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { randomBytes } from "node:crypto";
import { McpClient } from "./mcp";
import { FakeExtension, type Cmd, type Reply } from "./fake_ext";

const ROOT = process.env.DIAMCP_ROOT ?? "";
const PY = process.env.DIAMCP_PY ?? "python3";
export const PORT = Number(process.env.DIAMCP_PORT ?? 9777);
export const BASE = `http://127.0.0.1:${PORT}`;

export function bridgeCmd(): string[] {
  return process.env.DIAMCP_BRIDGE_CMD ? JSON.parse(process.env.DIAMCP_BRIDGE_CMD) : [PY, join(ROOT, "tools/bridge.py"), "serve"];
}
export function serverCmd(): string[] {
  return process.env.DIAMCP_SERVER_CMD ? JSON.parse(process.env.DIAMCP_SERVER_CMD) : [PY, join(ROOT, "mcp_server.py")];
}

export class Rig {
  dir = mkdtempSync(join(tmpdir(), "diamcp-parity-"));
  tokenPath = join(this.dir, ".bridge-token");
  token = randomBytes(24).toString("hex");
  bridge?: ReturnType<typeof Bun.spawn>;
  bridgeLog = "";
  servers: McpClient[] = [];
  exts: FakeExtension[] = [];

  constructor() {
    writeFileSync(this.tokenPath, this.token, { mode: 0o600 });
    // Today's Python server reads <root>/.bridge-token and ignores DIA_BRIDGE_TOKEN_PATH (probe P3, 6 Dec),
    // so a box copy of the repo gets the same throwaway token there. Never point DIAMCP_ROOT at a live checkout.
    if (ROOT && !process.env.DIAMCP_SERVER_CMD) writeFileSync(join(ROOT, ".bridge-token"), this.token, { mode: 0o600 });
  }

  env(extra: Record<string, string> = {}): Record<string, string | undefined> {
    return { ...process.env, DIA_BRIDGE_TOKEN_PATH: this.tokenPath, DIA_BRIDGE_URL: BASE, DIA_WAKE: "0", ...extra };
  }

  async startBridge(extra: Record<string, string> = {}) {
    this.bridge = Bun.spawn(bridgeCmd(), { env: this.env(extra) as any, stdout: "pipe", stderr: "pipe" });
    const dec = new TextDecoder();
    (async () => { for await (const c of this.bridge!.stderr as any) this.bridgeLog += dec.decode(c); })();
    (async () => { for await (const c of this.bridge!.stdout as any) this.bridgeLog += dec.decode(c); })();
    for (let i = 0; i < 100; i++) {
      try { const r = await fetch(`${BASE}/health`, { headers: { "x-bridge-token": this.token } }); if (r.ok) return; } catch {}
      await Bun.sleep(100);
    }
    throw new Error(`bridge did not answer /health on ${PORT}: ${this.bridgeLog}`);
  }

  async server(extra: Record<string, string> = {}) {
    const c = new McpClient(serverCmd(), this.env(extra));
    this.servers.push(c);
    await c.initialize();
    return c;
  }

  ext(responder: (c: Cmd) => Reply | Promise<Reply>, ack = true) {
    const e = new FakeExtension(BASE, this.token, responder, ack).start();
    this.exts.push(e);
    return e;
  }

  async health(): Promise<any> {
    const r = await fetch(`${BASE}/health`, { headers: { "x-bridge-token": this.token } }); const body = await r.text();
    try { return JSON.parse(body); } catch { return { __status: r.status, __raw: body.slice(0, 400) }; }
  }

  async raw(path: string, init: RequestInit & { token?: string | null } = {}) {
    const headers: Record<string, string> = { "content-type": "application/json" };
    const tok = init.token === undefined ? this.token : init.token;
    if (tok) headers["x-bridge-token"] = tok;
    // A fresh connection per call: today's bridge leaves a refused request's body unread, which then
    // corrupts the next request on a reused connection (probe P7). The suite must not depend on that.
    headers["connection"] = "close";
    const r = await fetch(`${BASE}${path}`, { ...init, headers, keepalive: false } as any);
    const body = await r.text();
    let json: any = null; try { json = JSON.parse(body); } catch {}
    return { status: r.status, body, json };
  }

  async stop() {
    for (const e of this.exts) e.stop();
    for (const s of this.servers) s.kill();
    if (this.bridge) { this.bridge.kill(); await this.bridge.exited; }
    // let the port close before the next rig
    for (let i = 0; i < 50; i++) { try { await fetch(`${BASE}/health`, { headers: { "x-bridge-token": this.token } }); await Bun.sleep(100); } catch { break; } }
    rmSync(this.dir, { recursive: true, force: true });
  }
}

/** A plausible Dia: two tabs, attach ok, CDP methods answered from a small table. */
export const TABS = [
  { tabId: 101, windowId: 17, ours: true, ownerVerified: true, title: "One", url: "https://one.test/", active: true },
  { tabId: 202, windowId: 17, ours: true, ownerVerified: true, title: "Two", url: "https://two.test/", active: false },
];
export function dia(overrides: Record<string, (c: Cmd) => Reply | Promise<Reply>> = {}) {
  return (c: Cmd): Reply | Promise<Reply> => {
    if (overrides[c.type]) return overrides[c.type](c);
    switch (c.type) {
      case "list_tabs": return { ok: true, result: TABS };
      case "attach": return { ok: true, result: { tabId: c.tabId, ownerVerified: true } };
      case "activate_tab": return { ok: true, result: { tabId: c.tabId } };
      case "ensure_window": return { ok: true, result: { windowId: 17 } };
      case "status": return { ok: true, result: { build: "parity", scopedBrowserCommands: true,
        scopedProtocol: "handcium.scoped.v1", attached: c.tabId ?? null } };
      default: return { ok: true, result: {} };
    }
  };
}
