// Offline unit tests for extension/worker-identity.js and the identity wiring in
// extension/background.js. No browser, no network, no bridge token.
//
// Run on a compute box (mini-arm): bun test tests/worker_identity.test.ts
import { describe, test, expect } from "bun:test";
import { readFileSync } from "node:fs";
import {
  DEFAULT_BRIDGE_URL,
  PROFILE_LABEL_MAX,
  sanitizeProfileLabel,
  validateBridgeUrl,
  pollPath,
  loadIdentity,
} from "../extension/worker-identity.js";

const BACKGROUND = readFileSync(new URL("../extension/background.js", import.meta.url), "utf8");
const MANIFEST = JSON.parse(readFileSync(new URL("../extension/manifest.json", import.meta.url), "utf8"));

function memoryStorage(initial: Record<string, unknown> = {}) {
  const data: Record<string, unknown> = { ...initial };
  let sets = 0;
  return {
    data,
    get sets() { return sets; },
    async get(keys: string[] | null) {
      if (!keys) return { ...data };
      const out: Record<string, unknown> = {};
      for (const k of keys) if (k in data) out[k] = data[k];
      return out;
    },
    async set(obj: Record<string, unknown>) {
      sets += 1;
      Object.assign(data, obj);
    },
  };
}

describe("sanitizeProfileLabel", () => {
  test("trims, strips control chars and caps at 40 chars", () => {
    expect(sanitizeProfileLabel("  Work  ")).toBe("Work");
    expect(sanitizeProfileLabel("Ar\u0000dia\n\tpersonal")).toBe("Ardiapersonal");
    expect(sanitizeProfileLabel("\u0007\u001f\u007f")).toBe("");
    expect(sanitizeProfileLabel("a".repeat(60))).toBe("a".repeat(PROFILE_LABEL_MAX));
    expect(PROFILE_LABEL_MAX).toBe(40);
  });

  test("non-strings become empty", () => {
    expect(sanitizeProfileLabel(undefined)).toBe("");
    expect(sanitizeProfileLabel(null)).toBe("");
    expect(sanitizeProfileLabel(42)).toBe("");
    expect(sanitizeProfileLabel({})).toBe("");
  });
});

describe("validateBridgeUrl", () => {
  test("accepts loopback HTTP with explicit port, normalized", () => {
    expect(validateBridgeUrl("http://127.0.0.1:9777")).toBe("http://127.0.0.1:9777");
    expect(validateBridgeUrl("  http://localhost:9999  ")).toBe("http://localhost:9999");
    expect(validateBridgeUrl("http://[::1]:9778")).toBe("http://[::1]:9778");
    expect(validateBridgeUrl("http://127.0.0.1:1")).toBe("http://127.0.0.1:1");
    expect(validateBridgeUrl("http://127.0.0.1:65535")).toBe("http://127.0.0.1:65535");
    expect(validateBridgeUrl("http://127.0.0.1:9777/")).toBe("http://127.0.0.1:9777");
  });

  test("rejects non-loopback, non-http, missing or bad ports", () => {
    expect(validateBridgeUrl("https://127.0.0.1:9777")).toBeNull();
    expect(validateBridgeUrl("http://example.com:9777")).toBeNull();
    expect(validateBridgeUrl("http://localhost.evil.com:9777")).toBeNull();
    expect(validateBridgeUrl("http://127.0.0.2:9777")).toBeNull();
    expect(validateBridgeUrl("http://0.0.0.0:9777")).toBeNull();
    expect(validateBridgeUrl("http://127.0.0.1")).toBeNull();
    expect(validateBridgeUrl("http://localhost")).toBeNull();
    expect(validateBridgeUrl("http://127.0.0.1:0")).toBeNull();
    expect(validateBridgeUrl("http://127.0.0.1:65536")).toBeNull();
    expect(validateBridgeUrl("http://127.0.0.1:abc")).toBeNull();
    expect(validateBridgeUrl("ws://127.0.0.1:9777")).toBeNull();
    expect(validateBridgeUrl("not a url")).toBeNull();
    expect(validateBridgeUrl("")).toBeNull();
    expect(validateBridgeUrl(null)).toBeNull();
  });

  test("rejects credentials, paths, queries and fragments", () => {
    expect(validateBridgeUrl("http://user:pass@127.0.0.1:9777")).toBeNull();
    expect(validateBridgeUrl("http://user@localhost:9777")).toBeNull();
    expect(validateBridgeUrl("http://127.0.0.1:9777/cmd")).toBeNull();
    expect(validateBridgeUrl("http://127.0.0.1:9777/?x=1")).toBeNull();
    expect(validateBridgeUrl("http://127.0.0.1:9777?x=1")).toBeNull();
    expect(validateBridgeUrl("http://127.0.0.1:9777#frag")).toBeNull();
  });
});

describe("pollPath", () => {
  test("includes worker and omits profile when label is empty", () => {
    expect(pollPath("0123456789abcdef", "")).toBe("/cmd?ack=1&scoped=1&worker=0123456789abcdef");
    expect(pollPath("0123456789abcdef", "   ")).toBe("/cmd?ack=1&scoped=1&worker=0123456789abcdef");
  });

  test("appends the URL-encoded sanitized profile label", () => {
    expect(pollPath("0123456789abcdef", "Work")).toBe(
      "/cmd?ack=1&scoped=1&worker=0123456789abcdef&profile=Work",
    );
    expect(pollPath("0123456789abcdef", "Ardia & Co / 2")).toBe(
      "/cmd?ack=1&scoped=1&worker=0123456789abcdef&profile=Ardia%20%26%20Co%20%2F%202",
    );
    expect(pollPath("0123456789abcdef", "  A\u0000B  ")).toBe(
      "/cmd?ack=1&scoped=1&worker=0123456789abcdef&profile=AB",
    );
  });

  test("sanitizes label before encoding so the signed request matches", () => {
    const long = "x".repeat(50);
    expect(pollPath("aaaaaaaaaaaaaaaa", long)).toBe(
      "/cmd?ack=1&scoped=1&worker=aaaaaaaaaaaaaaaa&profile=" + "x".repeat(40),
    );
  });
});

describe("loadIdentity", () => {
  test("generates and persists a stable 16-hex workerId on first run", async () => {
    const storage = memoryStorage();
    const first = await loadIdentity(storage as any);
    expect(first.workerId).toMatch(/^[0-9a-f]{16}$/);
    expect(first.profileLabel).toBe("");
    expect(first.bridgeUrl).toBe(DEFAULT_BRIDGE_URL);
    expect(storage.data.workerId).toBe(first.workerId);
    expect(storage.sets).toBe(1);

    const second = await loadIdentity(storage as any);
    expect(second.workerId).toBe(first.workerId);
    expect(storage.sets).toBe(1);
  });

  test("reads stored label and bridge URL, sanitizing and validating them", async () => {
    const storage = memoryStorage({
      workerId: "0123456789abcdef",
      profileLabel: "  Work\u0007 profile  ",
      bridgeUrl: "http://localhost:9888",
    });
    const id = await loadIdentity(storage as any);
    expect(id).toEqual({
      workerId: "0123456789abcdef",
      profileLabel: "Work profile",
      bridgeUrl: "http://localhost:9888",
    });
    expect(storage.sets).toBe(0);
  });

  test("replaces a malformed stored workerId and falls back on a bad bridge URL", async () => {
    const storage = memoryStorage({
      workerId: "not-hex",
      profileLabel: "A".repeat(80),
      bridgeUrl: "https://evil.example:9777",
    });
    const id = await loadIdentity(storage as any);
    expect(id.workerId).toMatch(/^[0-9a-f]{16}$/);
    expect(id.workerId).not.toBe("not-hex");
    expect(id.profileLabel).toBe("A".repeat(40));
    expect(id.bridgeUrl).toBe(DEFAULT_BRIDGE_URL);
    expect(storage.data.workerId).toBe(id.workerId);
  });
});

describe("background.js identity wiring", () => {
  test("no fixed BRIDGE constant remains; identity is loaded from storage", () => {
    expect(BACKGROUND).not.toMatch(/const BRIDGE\s*=\s*['"]http:\/\/127\.0\.0\.1:9777['"]/);
    expect(BACKGROUND).not.toContain("signedFetch(fetch, BRIDGE");
    expect(BACKGROUND).toContain("import { loadIdentity, pollPath, sanitizeProfileLabel } from './worker-identity.js'");
    expect(BACKGROUND).toContain("loadIdentity(chrome.storage.local)");
  });

  test("pollLoop signs and fetches pollPath(workerId, profileLabel) against the stored bridgeUrl", () => {
    expect(BACKGROUND).toMatch(/signedFetch\(fetch,\s*identity\.bridgeUrl,\s*await bridgeToken\(\),\s*pollPath\(identity\.workerId,\s*identity\.profileLabel\)/);
    expect(BACKGROUND).toContain("pollPath(identity.workerId, identity.profileLabel)");
  });

  test("storage changes reload identity and wake the poller with 'settings'", () => {
    expect(BACKGROUND).toContain("chrome.storage.onChanged.addListener");
    expect(BACKGROUND).toMatch(/chrome\.storage\.onChanged\.addListener[\s\S]{0,400}wake\('settings'\)/);
  });

  test("status includes workerId and profileLabel without secrets", () => {
    const statusBlock = BACKGROUND.slice(BACKGROUND.indexOf("case 'status'"), BACKGROUND.indexOf("case 'list_tabs'"));
    expect(statusBlock).toContain("workerId: identity.workerId");
    expect(statusBlock).toContain("profileLabel: identity.profileLabel");
    const count = statusBlock.split("workerId: identity.workerId").length - 1;
    expect(count).toBeGreaterThanOrEqual(2); // scoped and legacy status replies
    expect(statusBlock).not.toMatch(/token/i);
  });

  test("scopedCommand allows optional targetWorker / targetProfile with validation", () => {
    const scoped = BACKGROUND.slice(BACKGROUND.indexOf("function scopedCommand"), BACKGROUND.indexOf("function needsScopedWire"));
    expect(scoped).toContain("'targetWorker'");
    expect(scoped).toContain("'targetProfile'");
    expect(scoped).toMatch(/targetWorker[\s\S]{0,220}\/\^\[0-9a-f\]\{16\}\$\//);
    expect(scoped).toContain("invalid scoped target fields");
  });
});

describe("manifest.json", () => {
  test("exposes the options page and optional loopback host permissions", () => {
    expect(MANIFEST.options_ui).toEqual({ page: "options.html", open_in_tab: true });
    expect(MANIFEST.optional_host_permissions).toEqual([
      "http://127.0.0.1/*",
      "http://localhost/*",
    ]);
    expect(MANIFEST.host_permissions).toContain("http://127.0.0.1:9777/*");
  });
});
