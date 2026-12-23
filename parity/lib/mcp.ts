// Minimal MCP client over stdio (newline-delimited JSON-RPC 2.0). Written from the MCP spec only.
import type { Subprocess } from "bun";

export type RpcResult = { result?: any; error?: { code: number; message: string; data?: any } };

export class McpClient {
  private proc: Subprocess<"pipe", "pipe", "pipe">;
  private nextId = 1;
  private pending = new Map<number, (r: RpcResult) => void>();
  stderr = "";
  exited: Promise<number>;

  constructor(cmd: string[], env: Record<string, string | undefined>) {
    this.proc = Bun.spawn(cmd, { stdin: "pipe", stdout: "pipe", stderr: "pipe", env: env as any });
    this.exited = this.proc.exited;
    this.pump();
    this.pumpErr();
  }

  private async pump() {
    const dec = new TextDecoder();
    let buf = "";
    for await (const chunk of this.proc.stdout) {
      buf += dec.decode(chunk, { stream: true });
      let nl: number;
      while ((nl = buf.indexOf("\n")) >= 0) {
        const line = buf.slice(0, nl).trim();
        buf = buf.slice(nl + 1);
        if (!line) continue;
        let msg: any;
        try { msg = JSON.parse(line); } catch { continue; }
        if (typeof msg.id === "number" && this.pending.has(msg.id)) {
          this.pending.get(msg.id)!(msg);
          this.pending.delete(msg.id);
        }
      }
    }
  }

  private async pumpErr() {
    const dec = new TextDecoder();
    for await (const chunk of this.proc.stderr) this.stderr += dec.decode(chunk, { stream: true });
  }

  private send(obj: unknown) {
    this.proc.stdin.write(JSON.stringify(obj) + "\n");
    this.proc.stdin.flush();
  }

  request(method: string, params: unknown = {}, timeoutMs = 30000): Promise<RpcResult> {
    const id = this.nextId++;
    return new Promise((resolve, reject) => {
      const t = setTimeout(() => { this.pending.delete(id); reject(new Error(`timeout waiting for ${method}`)); }, timeoutMs);
      this.pending.set(id, (r) => { clearTimeout(t); resolve(r); });
      this.send({ jsonrpc: "2.0", id, method, params });
    });
  }

  notify(method: string, params: unknown = {}) { this.send({ jsonrpc: "2.0", method, params }); }

  async initialize() {
    const r = await this.request("initialize", {
      protocolVersion: "2025-06-18",
      capabilities: {},
      clientInfo: { name: "parity", version: "0" },
    });
    this.notify("notifications/initialized");
    return r;
  }

  async listTools(): Promise<any[]> {
    const r = await this.request("tools/list");
    return r.result?.tools ?? [];
  }

  async call(name: string, args: Record<string, unknown> = {}, timeoutMs = 30000) {
    const r = await this.request("tools/call", { name, arguments: args }, timeoutMs);
    if (r.error) return { isError: true, text: r.error.message, content: [] as any[], raw: r };
    const content = r.result?.content ?? [];
    const text = content.filter((c: any) => c.type === "text").map((c: any) => c.text).join("\n");
    return { isError: !!r.result?.isError, text, content, raw: r };
  }

  /** Close stdin (the harness ending its session) and wait for the process to exit. */
  async close(waitMs = 8000): Promise<number | null> {
    try { this.proc.stdin.end(); } catch {}
    const t = new Promise<null>((r) => setTimeout(() => r(null), waitMs));
    const code = await Promise.race([this.exited, t]);
    if (code === null) this.proc.kill();
    return code;
  }

  kill() { this.proc.kill(); }
}
