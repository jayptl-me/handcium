// Starts the system under test: one bridge (HTTP) and MCP server processes (stdio), with a throwaway token.
// Configure with env (all optional):
//   HANDCIUM_BIN         path to the handcium binary (default: "handcium")
//   HANDCIUM_BRIDGE_CMD  JSON array, e.g. ["/x/handcium","bridge","serve"]  (default: [BIN, "bridge", "serve"])
//   HANDCIUM_SERVER_CMD  JSON array, e.g. ["/x/handcium","serve"]           (default: [BIN, "serve"])
//   HANDCIUM_PORT        bridge port (default: a fresh ephemeral port per run, so parallel
//                        suites never share 9777; set HANDCIUM_PORT to pin one, e.g. 9777 to
//                        reproduce the old fixed-port collision). The Go bridge honours
//                        HANDCIUM_BRIDGE_PORT (legacy DIA_BRIDGE_PORT); Rig.env() sets it from
//                        this port for both processes.
import { mkdtempSync, writeFileSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { randomBytes } from "node:crypto";
import { McpClient } from "./mcp";
import { FakeExtension, type Cmd, type Reply } from "./fake_ext";

const BIN = process.env.HANDCIUM_BIN ?? "handcium";
/** Pick a free ephemeral port once per process (bind :0, read back, close).
 *  Two suites on one box then never share the bridge port: before this, every
 *  suite pinned 9777, the Go bridge no-opped via alreadyServing, and the
 *  loser suite tested against the winner's bridge (wrong token, shared
 *  /health counters) - the load-flake. HANDCIUM_PORT overrides when set. */
function pickPort(): number {
  if (process.env.HANDCIUM_PORT) return Number(process.env.HANDCIUM_PORT);
  const srv = Bun.listen({
    hostname: "127.0.0.1", port: 0,
    socket: { data() {}, open() {}, close() {}, error() {} },
  });
  const p = srv.port;
  srv.stop(true);
  return p;
}

export const PORT = pickPort();
export const BASE = `http://127.0.0.1:${PORT}`;

export function bridgeCmd(): string[] {
  return process.env.HANDCIUM_BRIDGE_CMD ? JSON.parse(process.env.HANDCIUM_BRIDGE_CMD) : [BIN, "bridge", "serve"];
}
export function serverCmd(): string[] {
  return process.env.HANDCIUM_SERVER_CMD ? JSON.parse(process.env.HANDCIUM_SERVER_CMD) : [BIN, "serve"];
}

export class Rig {
  dir = mkdtempSync(join(tmpdir(), "handcium-parity-"));
  tokenPath = join(this.dir, ".bridge-token");
  token = randomBytes(24).toString("hex");
  bridge?: ReturnType<typeof Bun.spawn>;
  bridgeLog = "";
  servers: McpClient[] = [];
  exts: FakeExtension[] = [];

  constructor() {
    writeFileSync(this.tokenPath, this.token, { mode: 0o600 });
  }

  env(extra: Record<string, string> = {}): Record<string, string | undefined> {
    // HANDCIUM_BRIDGE_PORT moves the Go bridge's listen Addr (and its
    // already-serving probe); DIA_BRIDGE_URL points the MCP server at the same
    // per-run port. The bridge inherits both via startBridge's env.
    //
    // The other four names stay on the legacy DIA_ spelling on purpose:
    // probe.ts overrides DIA_BRIDGE_URL and deletes DIA_WAKE to prove a truly
    // unset wake, and envcompat gives HANDCIUM_ precedence - renaming them here
    // would make those overrides silently stop taking effect.
    return { ...process.env, DIA_BRIDGE_TOKEN_PATH: this.tokenPath, DIA_BRIDGE_TOKEN_FILE: this.tokenPath, HANDCIUM_BRIDGE_PORT: String(PORT), DIA_BRIDGE_URL: BASE, DIA_WAKE: "0", ...extra };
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
