// Offline checks for the options page (extension/options.html and
// extension/options.js): CSP-safe wiring, controls, validation and permission
// request for non-default loopback ports.
//
// Run on a compute box (mini-arm): bun test tests/options_page.test.ts
import { describe, test, expect } from "bun:test";
import { readFileSync, existsSync } from "node:fs";
import { join, dirname } from "node:path";
import { fileURLToPath } from "node:url";

const HERE = dirname(fileURLToPath(import.meta.url));
const EXT = join(HERE, "..", "extension");
const HTML = readFileSync(join(EXT, "options.html"), "utf8");
const JS = readFileSync(join(EXT, "options.js"), "utf8");
const MANIFEST = JSON.parse(readFileSync(join(EXT, "manifest.json"), "utf8"));

describe("options page files", () => {
  test("options.html and options.js exist and are referenced by the manifest", () => {
    expect(existsSync(join(EXT, "options.html"))).toBe(true);
    expect(existsSync(join(EXT, "options.js"))).toBe(true);
    expect(MANIFEST.options_ui.page).toBe("options.html");
    expect(MANIFEST.options_ui.open_in_tab).toBe(true);
  });

  test("options.html loads only an external module script (no inline JS, CSP-safe)", () => {
    expect(HTML).toContain('<script src="options.js" type="module"></script>');
    // No other script tags, no inline event handlers, no javascript: URLs.
    const scripts = HTML.match(/<script\b[^>]*>/gi) || [];
    expect(scripts).toHaveLength(1);
    expect(HTML).not.toMatch(/<script(?![^>]*\bsrc=)[^>]*>/i);
    expect(HTML).not.toMatch(/\son[a-z]+\s*=/i);
    expect(HTML).not.toMatch(/javascript:/i);
  });

  test("options.html has controls for workerId, profileLabel and bridgeUrl plus status", () => {
    for (const id of ["workerId", "profileLabel", "bridgeUrl", "status", "save", "settings-form"]) {
      expect(HTML).toContain(`id="${id}"`);
    }
    expect(HTML).toMatch(/<input[^>]*id="workerId"[^>]*readonly/);
    expect(HTML).toMatch(/<input[^>]*id="profileLabel"[^>]*maxlength="40"/);
    expect(HTML).toMatch(/<label[^>]*for="profileLabel"/);
    expect(HTML).toMatch(/<label[^>]*for="bridgeUrl"/);
  });

  test("options.html is light and dark friendly via prefers-color-scheme", () => {
    expect(HTML).toContain("prefers-color-scheme: dark");
    expect(HTML).toContain("color-scheme: light dark");
  });
});

describe("options.js behaviour", () => {
  test("imports the pure identity helpers instead of duplicating rules", () => {
    expect(JS).toMatch(/from '\.\/worker-identity\.js'/);
    expect(JS).toContain("loadIdentity");
    expect(JS).toContain("sanitizeProfileLabel");
    expect(JS).toContain("validateBridgeUrl");
  });

  test("loads the current identity from chrome.storage.local on init", () => {
    expect(JS).toContain("loadIdentity(chrome.storage.local)");
    expect(JS).toContain("workerIdEl.value = identity.workerId");
    expect(JS).toContain("profileLabelEl.value = identity.profileLabel");
    expect(JS).toContain("bridgeUrlEl.value = identity.bridgeUrl");
  });

  test("validates bridgeUrl and requests optional permission only for non-default ports", () => {
    expect(JS).toContain("const bridgeUrl = validateBridgeUrl(bridgeUrlEl.value)");
    expect(JS).toContain("ensureHostPermission(bridgeUrl)");
    expect(JS).toContain("if (port === 9777) return true;");
    expect(JS).toContain("chrome.permissions.request");
    expect(JS).toContain("chrome.permissions.contains");
    expect(JS).toMatch(/origin\s*=\s*`\$\{new URL\(bridgeUrl\)\.origin\}\/\*`/);
  });

  test("saves sanitized label and validated bridge URL to chrome.storage.local", () => {
    expect(JS).toContain("chrome.storage.local.set({ profileLabel, bridgeUrl })");
    expect(JS).toContain("ev.preventDefault()");
    expect(JS).not.toMatch(/addEventListener\(['"]click['"],\s*['"]/); // no attribute-style handlers
    expect(JS).not.toMatch(/eval\(|new Function\(/);
  });

  test("does not touch bridge-token files or print secrets", () => {
    expect(JS).not.toMatch(/bridge-token|\.bridge-token|x-bridge-token/i);
    expect(HTML).not.toMatch(/bridge-token/i);
  });
});
