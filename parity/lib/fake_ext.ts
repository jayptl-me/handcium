// A fake extension: long-polls the bridge's /cmd?ack=1&scoped=1 (the real
// worker's poll, background.js), acks, records the command, posts a canned
// /result. Scoped commands arrive as the versioned envelope; the fake
// unwraps them so tests keep seeing the inner command, and acks/results
// carry the scopedProtocol marker the bridge requires of scoped leases.
export type Cmd = Record<string, any> & { id: string; type: string };
export type Reply = { ok: true; result: unknown } | { ok: false; error: string } | null; // null = never answer
const SCOPED_PROTOCOL = "handcium.scoped.v1";

export class FakeExtension {
  cmds: Cmd[] = [];
  polls = 0;
  private stopped = false;
  private ctl = new AbortController();
  constructor(
    private base: string,
    private token: string,
    public responder: (c: Cmd) => Reply | Promise<Reply>,
    private ack = true,
  ) {}

  start() { this.loop(); return this; }

  private async loop() {
    while (!this.stopped) {
      let res: Response;
      try {
        res = await fetch(`${this.base}/cmd${this.ack ? "?ack=1&scoped=1" : ""}`, {
          headers: { "x-bridge-token": this.token }, signal: this.ctl.signal,
        });
        this.polls++;
      } catch { if (this.stopped) return; await Bun.sleep(100); continue; }
      if (res.status !== 200) { await res.text().catch(() => ""); if (res.status !== 204) await Bun.sleep(100); continue; }
      const wire = (await res.json()) as Cmd & { command?: Record<string, any> };
      const scoped = wire.type === SCOPED_PROTOCOL;
      const cmd: Cmd = scoped
        ? { ...(wire.command || {}), id: wire.id, lease: wire.lease }
        : wire;
      this.cmds.push(cmd);
      if (this.ack && cmd.lease !== undefined) {
        await this.post("/ack", scoped
          ? { id: cmd.id, lease: cmd.lease, scopedProtocol: SCOPED_PROTOCOL }
          : { id: cmd.id, lease: cmd.lease });
      }
      Promise.resolve(this.responder(cmd)).then((reply) => {
        if (reply) this.post("/result", scoped
          ? { id: cmd.id, lease: cmd.lease, scopedProtocol: SCOPED_PROTOCOL, ...reply }
          : { id: cmd.id, ...reply });
      });
    }
  }

  async post(path: string, body: unknown) {
    try {
      const r = await fetch(`${this.base}${path}`, {
        method: "POST", headers: { "x-bridge-token": this.token, "content-type": "application/json" },
        body: JSON.stringify(body),
      });
      return { status: r.status, body: await r.text() };
    } catch (e) { return { status: 0, body: String(e) }; }
  }

  ofType(t: string) { return this.cmds.filter((c) => c.type === t); }
  stop() { this.stopped = true; this.ctl.abort(); }
}
