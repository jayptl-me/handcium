#!/usr/bin/env node
// Loads the extension into a real browser with an empty profile, runs `handcium selftest`, then
// uses the MCP tools on a small test page.
//
//   node scripts/browser-check.mjs /path/to/browser
//
// Uses the bridge's normal port, so close any browser and bridge that already use Handcium.

import { spawn, spawnSync } from 'node:child_process';
import { existsSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { createServer } from 'node:http';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';

const root = resolve(import.meta.dirname, '..');
const handcium = join(root, 'bin', process.platform === 'win32' ? 'handcium.exe' : 'handcium');
const browserPath = process.argv[2];
if (!browserPath || !existsSync(browserPath)) fail(`no browser at ${browserPath}`);
if (!existsSync(handcium)) fail('build first: go build -o bin/ ./cmd/handcium');

const rest = (ms) => new Promise((done) => setTimeout(done, ms));
const run = (...args) => {
  const r = spawnSync(handcium, args, { cwd: root, encoding: 'utf8', timeout: 90_000 });
  return { ok: r.status === 0, text: `${r.stdout || ''}${r.stderr || ''}` };
};

const token = join(root, 'extension', 'bridge-token.txt');
if (!existsSync(token) || !readFileSync(token, 'utf8').trim()) {
  const made = run('rotate-token', '--apply');
  if (!made.ok) fail(made.text);
}

const profile = mkdtempSync(join(tmpdir(), 'handcium-browser-'));
const bridge = spawn(handcium, ['bridge', 'serve'], { cwd: root, stdio: 'ignore' });
// Released browsers ignore --load-extension. They do accept an unpacked extension over a
// private pipe, which only the program that started the browser can use.
const browser = spawn(browserPath, [
  `--user-data-dir=${profile}`,
  '--remote-debugging-pipe',
  '--enable-unsafe-extension-debugging',
  '--no-first-run',
  '--no-default-browser-check',
  '--headless=new',
  ...(process.platform === 'linux' ? ['--no-sandbox', '--disable-dev-shm-usage'] : []),
  'about:blank',
], { stdio: ['ignore', 'ignore', 'pipe', 'pipe', 'pipe'] });
let complaints = '';
browser.stderr.setEncoding('utf8').on('data', (chunk) => { complaints = (complaints + chunk).slice(-3000); });
browser.on('error', (e) => finish(1, `could not start: ${e.message}`));

let closing = false;
browser.on('exit', (code, signal) => { if (!closing) finish(1, `the browser closed early (${signal || code})\n${complaints}`); });

const waiting = new Map();
let partial = '';
let nextId = 0;
browser.stdio[4].setEncoding('utf8').on('data', (chunk) => {
  const parts = (partial + chunk).split('\0');
  partial = parts.pop();
  for (const part of parts) {
    const message = JSON.parse(part);
    waiting.get(message.id)?.(message);
  }
});
browser.stdio[3].on('error', () => {});
function ask(method, params = {}, wait = 30_000) {
  const id = ++nextId;
  return new Promise((done, stop) => {
    const timer = setTimeout(() => stop(new Error(`${method} got no answer`)), wait);
    waiting.set(id, (m) => {
      clearTimeout(timer);
      if (m.error) stop(new Error(`${method}: ${m.error.message}`));
      else done(m.result);
    });
    browser.stdio[3].write(`${JSON.stringify({ id, method, params })}\0`);
  });
}

try {
  console.log((await ask('Browser.getVersion', {}, 120_000)).product);
  await ask('Extensions.loadUnpacked', { path: join(root, 'extension') }, 120_000);
  // A new bridge waits about a minute in case another browser profile is still connecting.
  let result;
  for (const until = Date.now() + 100_000; Date.now() < until; await rest(4000)) {
    result = run('selftest');
    if (!result.text.includes('could not run')) break;
  }
  console.log(result.text.trim());
  finish(result.ok && await useTools() ? 0 : 1);
} catch (e) {
  finish(1, e.message);
}

async function useTools() {
  const page = `<!doctype html><title>Handcium check</title><style>.box{width:90px;height:60px;color:rgb(1,2,3)}</style>
    <button onclick="document.title='answer '+confirm('Sure?')">Ask</button>
    <button id=from class=box aria-label=From>From</button><button id=to class=box aria-label=To>To</button>
    <div draggable=true role=button aria-label=Card ondragstart="event.dataTransfer.setData('text/plain','card')">Card</div>
    <div role=button aria-label=Tray ondragover="event.preventDefault()" ondrop="this.dataset.got=event.dataTransfer.getData('text/plain')">Tray</div>
    <input type=file aria-label=Upload>
    <script>console.error('check message');fetch('/data');
    document.querySelector('#from').onmousedown=()=>{window.held=1};
    document.querySelector('#to').onmouseup=()=>{window.dropped=window.held}</script>`;
  const site = createServer((q, a) => {
    a.setHeader('content-type', q.url === '/data' ? 'application/json' : 'text/html');
    a.end(q.url === '/data' ? '{"hello":"there"}' : page);
  });
  await new Promise((done) => site.listen(0, '127.0.0.1', done));
  const files = mkdtempSync(join(tmpdir(), 'handcium-files-'));
  writeFileSync(join(files, 'note.txt'), 'hi');
  const server = spawn(handcium, ['serve'], { cwd: root, stdio: ['pipe', 'pipe', 'ignore'], env: { ...process.env, HANDCIUM_FILE_ROOT: files } });
  const replies = new Map();
  let rest_ = '';
  server.stdout.setEncoding('utf8').on('data', (chunk) => {
    const lines = (rest_ + chunk).split('\n');
    rest_ = lines.pop();
    for (const line of lines.filter(Boolean)) { const m = JSON.parse(line); replies.get(m.id)?.(m); }
  });
  let n = 0;
  const say = (method, params) => new Promise((done, stop) => {
    const id = ++n;
    replies.set(id, done);
    setTimeout(() => stop(new Error(`${method} ${params.name || ''} got no answer`)), 100_000).unref();
    server.stdin.write(`${JSON.stringify({ jsonrpc: '2.0', id, method, params })}\n`);
  });
  const use = async (name, args = {}) => {
    const { result, error } = await say('tools/call', { name, arguments: args });
    const text = error?.message || (result.content || []).map((c) => c.text || '').join('\n');
    if (error || result.isError) throw new Error(`${name}: ${text}`);
    return text;
  };
  const js = async (code, ...args) => JSON.parse(await use('evaluate_script', { function: code, args })).result;
  const uid = async (label) => {
    const row = (await use('take_snapshot', {})).split('\n').find((l) => l.includes(label));
    const id = row?.match(/\d+_\d+/)?.[0];
    if (!id) throw new Error(`no ${label} in the snapshot`);
    return id;
  };
  const pair = async (a, b) => {
    const text = await use('take_snapshot', {});
    const find = (label) => text.split('\n').find((l) => l.includes(label))?.match(/\d+_\d+/)?.[0];
    return { fromUid: find(a), toUid: find(b) };
  };
  const resizeAndRestore = async () => {
    const before = await js('() => innerWidth');
    await use('resize_page', { width: 390, height: 844 });
    const small = await js('() => innerWidth');
    await use('resize_page', {});
    // Some browsers redraw a background tab only now and then.
    let after = await js('() => innerWidth');
    for (const until = Date.now() + 6000; after !== before && Date.now() < until;) {
      await rest(250);
      after = await js('() => innerWidth');
    }
    return (small === 390 && after === before) || { before, small, after, seen: await js('() => document.visibilityState') };
  };
  let passed = 0;
  let total = 0;
  const check = async (name, work) => {
    total++;
    try {
      const got = await work();
      if (got !== true) throw new Error(`got ${JSON.stringify(got)}`);
      passed++;
      console.log(`[PASS] ${name}`);
    } catch (e) { console.log(`[FAIL] ${name}: ${e.message.slice(0, 300)}`); }
  };
  try {
    await say('initialize', { protocolVersion: '2025-06-18', capabilities: {}, clientInfo: { name: 'browser-check', version: '1' } });
    server.stdin.write('{"jsonrpc":"2.0","method":"notifications/initialized"}\n');
    await use('new_page', { url: `http://127.0.0.1:${site.address().port}/` });
    await use('navigate_page', { type: 'reload' });
    await use('wait_for', { text: ['Tray'], timeout: 10_000 });
    await check('network requests', async () => {
      const row = (await use('list_network_requests')).split('\n').findLast((l) => l.includes('/data'));
      const shown = await use('get_network_request', { reqid: Number(row?.match(/reqid=(\d+)/)?.[1]) });
      return shown.includes('"hello":"there"') || shown;
    });
    await check('console messages', async () => (await use('list_console_messages', { types: ['error'] })).includes('check message'));
    await check('script on an element', async () => await js('(el, x) => el.getAttribute("aria-label") + x', { uid: await uid('Card') }, '!') === 'Card!');
    await check('CSS rules', async () => (await use('get_css_styles', { uid: await uid('From') })).includes('.box'));
    await check('drag with the mouse', async () => { await use('drag', await pair('From', 'To')); return await js('() => window.dropped === 1'); });
    await check('drag and drop', async () => { await use('drag', await pair('Card', 'Tray')); return await js('() => document.querySelector("[aria-label=Tray]").dataset.got === "card"'); });
    await check('resize and restore', resizeAndRestore);
    await check('dark mode', async () => { await use('emulate', { colorScheme: 'dark' }); return await js('() => matchMedia("(prefers-color-scheme: dark)").matches'); });
    await check('file upload', async () => { await use('upload_file', { uid: await uid('Upload'), filePath: 'note.txt' }); return await js('() => document.querySelector("input").files[0]?.name === "note.txt"'); });
    await use('new_page', { url: `http://127.0.0.1:${site.address().port}/` });
    await use('select_page', { pageId: 2, bringToFront: true });
    await use('select_page', { pageId: 1 });
    await check('resize in a hidden tab', resizeAndRestore);
    await check('mouse in a hidden tab', async () => {
      const seen = await js('() => { window.dropped = window.held = 0; return document.visibilityState; }');
      const started = Date.now();
      await use('hover', { uid: await uid('From') });
      await use('drag', await pair('From', 'To'));
      const seconds = (Date.now() - started) / 1000;
      const dropped = await js('() => window.dropped === 1');
      await use('close_page', { pageId: 2 });
      return (dropped && seconds < 8) || { seen, seconds, dropped };
    });
    await check('dialog', async () => {
      const started = Date.now();
      const clicked = await use('click', { uid: await uid('Ask') });
      if (!clicked.includes('Sure?')) return clicked;
      const blocked = await use('take_snapshot').catch((e) => e.message);
      if (!blocked.includes('handle_dialog')) return blocked;
      await use('handle_dialog', { action: 'dismiss' });
      if (Date.now() - started > 15_000) return 'too slow';
      return await js('() => document.title === "answer false"');
    });
    await use('close_session');
  } catch (e) { total++; console.log(`[FAIL] ${e.message.slice(0, 300)}`); }
  server.kill();
  site.close();
  rmSync(files, { recursive: true, force: true });
  console.log(`\n${passed}/${total} tool checks passed`);
  return passed === total;
}

function finish(code, why) {
  if (closing) return;
  closing = true;
  if (why) console.error(why);
  browser.kill();
  bridge.kill();
  setTimeout(() => {
    try { rmSync(profile, { recursive: true, force: true, maxRetries: 5 }); } catch { /* the system clears its own temp folder */ }
    process.exit(code);
  }, 1500);
}

function fail(why) {
  console.error(why);
  process.exit(2);
}
