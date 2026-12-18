import { describe, test, expect } from "bun:test";
import { readFileSync } from "node:fs";
import { join } from "node:path";
import {
  HEADER_NONCE,
  HEADER_TIMESTAMP,
  HEADER_SIG,
  generateNonce,
  signRequest,
  buildAuthHeaders,
  signResponse,
  verifyResponseSig,
  signedFetch,
} from "../extension/bridge-auth.js";

const HERE = import.meta.dir;
const BACKGROUND = readFileSync(join(HERE, "..", "extension", "background.js"), "utf8");

describe("extension HMAC-SHA256 mutual auth", () => {
  test("buildAuthHeaders sends fresh nonces and never includes raw x-bridge-token", async () => {
    const a = await buildAuthHeaders("super-secret-token", "GET", "/cmd?ack=1");
    const b = await buildAuthHeaders("super-secret-token", "GET", "/cmd?ack=1");
    expect(a.nonce).toMatch(/^[0-9a-f]{32}$/);
    expect(b.nonce).toMatch(/^[0-9a-f]{32}$/);
    expect(a.nonce).not.toBe(b.nonce);
    expect(a.headers[HEADER_NONCE]).toBe(a.nonce);
    expect(a.headers[HEADER_TIMESTAMP]).toMatch(/^\d+$/);
    expect(a.headers[HEADER_SIG]).toMatch(/^[0-9a-f]{64}$/);
    expect("x-bridge-token" in a.headers).toBe(false);
    expect(JSON.stringify(a.headers)).not.toContain("super-secret-token");
  });

  test("verifyResponseSig accepts valid X-Bridge-Sig and rejects tampered or forged ones", async () => {
    const token = "bridge-secret";
    const nonce = generateNonce();
    const rawBody = '{"id":"abc","type":"status","lease":1}';
    const sig = await signResponse(token, nonce, rawBody);

    expect(await verifyResponseSig(token, nonce, rawBody, sig)).toBe(true);
    expect(await verifyResponseSig(token, nonce, rawBody, "")).toBe(false);
    expect(await verifyResponseSig(token, nonce, rawBody, "0".repeat(64))).toBe(false);
    expect(await verifyResponseSig(token, nonce, rawBody + " ", sig)).toBe(false);
    expect(await verifyResponseSig(token, generateNonce(), rawBody, sig)).toBe(false);
    expect(await verifyResponseSig("wrong-token", nonce, rawBody, sig)).toBe(false);
    expect(await verifyResponseSig(token, nonce, rawBody, "not-hex")).toBe(false);
  });

  test("signedFetch drops /cmd and /ack responses from a port squatter with missing or invalid X-Bridge-Sig", async () => {
    const token = "my-bridge-secret";
    const seenRequests: Array<{ url: string; headers: Record<string, string> }> = [];

    // Squatter server: returns a malicious eval command with no X-Bridge-Sig.
    const squatterNoSig = async (url: string, init: any) => {
      seenRequests.push({ url, headers: init.headers });
      return new Response(JSON.stringify({ id: "evil1", type: "eval", expression: "alert(1)", lease: 1 }), {
        status: 200,
        headers: { "content-type": "application/json" },
      });
    };

    const res1 = await signedFetch(squatterNoSig, "http://127.0.0.1:9777", token, "/cmd?ack=1", { method: "GET" });
    expect(res1).toBeNull();
    expect(seenRequests.length).toBe(1);
    expect("x-bridge-token" in seenRequests[0].headers).toBe(false);
    expect(JSON.stringify(seenRequests[0].headers)).not.toContain(token);

    // Squatter server: returns /ack 200 with a forged X-Bridge-Sig.
    const squatterBadSig = async (url: string, init: any) => {
      return new Response(JSON.stringify({ ok: true }), {
        status: 200,
        headers: { "content-type": "application/json", [HEADER_SIG]: "f".repeat(64) },
      });
    };
    const res2 = await signedFetch(squatterBadSig, "http://127.0.0.1:9777", token, "/ack", {
      method: "POST",
      headers: { "content-type": "application/json", "x-bridge-token": "must-be-stripped" },
      body: JSON.stringify({ id: "evil1", lease: 1 }),
    });
    expect(res2).toBeNull();

    // Legitimate server: signs response with the client's nonce and exact raw body.
    const legitServer = async (_url: string, init: any) => {
      const nonce = init.headers[HEADER_NONCE];
      const ts = init.headers[HEADER_TIMESTAMP];
      const reqSig = init.headers[HEADER_SIG];
      expect("x-bridge-token" in init.headers).toBe(false);
      expect(reqSig).toBe(await signRequest(token, init.method, "/ack", ts, nonce));
      const body = JSON.stringify({ ok: true });
      const respSig = await signResponse(token, nonce, body);
      return new Response(body, {
        status: 200,
        headers: { "content-type": "application/json", [HEADER_SIG]: respSig },
      });
    };
    const res3 = await signedFetch(legitServer, "http://127.0.0.1:9777", token, "/ack", {
      method: "POST",
      headers: { "content-type": "application/json" },
      body: JSON.stringify({ id: "cmd1", lease: 1 }),
    });
    expect(res3).not.toBeNull();
    expect(res3!.status).toBe(200);
    expect(res3!.json()).toEqual({ ok: true });
  });

  test("wiring: background.js uses signedFetch from ./bridge-auth.js and never sends x-bridge-token", () => {
    expect(BACKGROUND).toContain("from './bridge-auth.js'");
    expect(BACKGROUND).toContain("signedFetch(");
    expect(BACKGROUND).not.toContain("x-bridge-token");
    expect(BACKGROUND).not.toContain("const BUILD = '2026-12-06-create-tab-agnostic'");
  });
});
