// The page half of the debugger-free acts (4 Dec 2026). Injected with
// chrome.scripting.executeScript({files: ['dom-page.js']}) into the extension's isolated world,
// then called by a second executeScript that reads globalThis.__diaDom. A classic script, not a
// module, so the same file loads in a page and in `bun test` (tests/dom_page.test.ts): the tests
// run the code that ships, not a copy of it.
//
// What it decides, in the page, because only the page can see it:
//   - whether an act would send a message (a Send control, or the button around the target;
//     Enter in a message box, or on whatever has focus), so it can refuse without confirm:true;
//   - where a newly seen row goes in a long list walked step by step (dom_collect).
// The tab rule (ours / force) is decided in the worker, in dom-act-guard.js.
(function () {
  const NOSEND = 'this would send a message. Sending needs confirm:true, on its own call, after ' +
    'the person you are acting for has said yes. Nothing was sent.';
  const CLICKABLE = 'button,[role=button],a,[type=submit],[role=link],[role=menuitem]';
  const CONTROLS = 'button,a,[role=button],[role=switch],[role=checkbox],[role=radio],[role=tab],' +
    '[role=option],[role=menuitem],[role=menuitemradio],[role=menuitemcheckbox],[role=link],' +
    '[role=combobox],[role=listitem],[role=row],[role=gridcell],li,label,input,textarea,select,' +
    'summary,[contenteditable=true],[tabindex],[aria-label],[title]';
  const NAMED_KEYS = new Set(['Enter', 'Escape', 'Tab', 'Backspace', 'Delete', 'Space', 'ArrowUp',
    'ArrowDown', 'ArrowLeft', 'ArrowRight', 'Home', 'End', 'PageUp', 'PageDown']);
  const KEY_CODES = { Enter: 13, Escape: 27, Tab: 9, Backspace: 8, Delete: 46, Space: 32,
    ArrowUp: 38, ArrowDown: 40, ArrowLeft: 37, ArrowRight: 39, Home: 36, End: 35, PageUp: 33, PageDown: 34 };

  const attr = (e, n) => (e && e.getAttribute ? e.getAttribute(n) || '' : '');
  const text = (e) => String((e && e.innerText) || '').trim();

  /** The label a person reads on this element. An option's label is its first line. */
  function label(e) {
    const t = (text(e) || attr(e, 'aria-label') || attr(e, 'title') || attr(e, 'placeholder')).trim();
    return attr(e, 'role') === 'option' ? t.split('\n')[0].trim() : t;
  }

  function iconOf(e) {
    if (!e) return '';
    const own = attr(e, 'data-icon');
    if (own) return own;
    const inner = e.querySelector ? e.querySelector('[data-icon]') : null;
    return attr(inner, 'data-icon');
  }

  /**
   * True when activating this element sends a message: it, or the button or link it sits in
   * (a click on a Send button's icon bubbles to the button), is labelled or iconed as a send.
   */
  function isSend(el, L, I) {
    if (!el) return false;
    const around = el.closest ? el.closest(CLICKABLE) : null;
    for (const c of [el, around]) {
      if (!c) continue;
      const words = [attr(c, 'aria-label'), attr(c, 'title'), attr(c, 'data-testid'), label(c)];
      if (words.some((w) => L.test(w))) return true;
      if (I.test(iconOf(c)) || I.test(attr(c, 'data-testid'))) return true;
    }
    return false;
  }

  function searchLike(e) {
    const role = attr(e, 'role');
    if (String(e.type || '').toLowerCase() === 'search' || role === 'searchbox' || role === 'combobox') return true;
    return /search|find|filter/i.test(attr(e, 'aria-label') + ' ' + attr(e, 'placeholder') + ' ' + attr(e, 'name'));
  }

  /** A box a person writes a message in: rich text, a textarea, or a text input that is not a search. */
  function messageBox(e) {
    if (!e || !e.tagName) return false;
    if (e.isContentEditable) return true;
    const tag = String(e.tagName).toUpperCase();
    if (tag === 'TEXTAREA') return true;
    if (tag === 'INPUT') {
      const t = String(e.type || 'text').toLowerCase();
      return ['text', ''].includes(t) && !searchLike(e);
    }
    return false;
  }

  /** The key as a name: '\r' and NumpadEnter are Enter, ' ' is Space. null when unknown. */
  function keyName(k) {
    const s = String(k == null ? '' : k);
    if (s === '\r' || s === '\n' || s === 'Return' || s === 'NumpadEnter') return 'Enter';
    if (s === ' ' || s === 'Spacebar') return 'Space';
    if (NAMED_KEYS.has(s)) return s;
    if (s.length === 1 && s >= ' ') return s;
    return null;
  }

  /** True when this key, sent to target while active has focus, would send a message. */
  function keySends(target, active, key, mods, L, I) {
    const k = keyName(key);
    if (k === 'Enter' || k === 'Space') {
      if (isSend(target, L, I) || isSend(active, L, I)) return true;
    }
    if (k !== 'Enter' || ((Number(mods) || 0) & 8)) return false;
    return messageBox(target) || messageBox(active);
  }

  /**
   * Put the rows seen now into the rows seen so far, in page order. A new row goes before the
   * next row already known after it, else after the last known row before it, else at the end.
   * `out` is [{k, ...}], `known` the set of keys in it; both are changed. Returns how many rows
   * were new.
   */
  function mergeRows(out, known, now) {
    let added = 0;
    for (let i = 0; i < now.length; i++) {
      const x = now[i];
      if (known.has(x.k)) continue;
      let pos = -1;
      for (let j = i + 1; j < now.length && pos < 0; j++) {
        if (known.has(now[j].k)) pos = out.findIndex((y) => y.k === now[j].k);
      }
      if (pos < 0) {
        for (let j = i - 1; j >= 0 && pos < 0; j--) {
          if (known.has(now[j].k)) {
            const at = out.findIndex((y) => y.k === now[j].k);
            if (at >= 0) pos = at + 1;
          }
        }
      }
      if (pos < 0) pos = out.length;
      out.splice(pos, 0, x);
      known.add(x.k);
      added++;
    }
    return added;
  }

  // ---------- page-only parts below: they need a real document ----------

  function visible(e) {
    let r = e.getBoundingClientRect();
    if (!(r.width > 0 && r.height > 0)) return false;
    // elementFromPoint sees only the viewport, so bring an off-screen control in first.
    if (r.top < 0 || r.bottom > innerHeight || r.left < 0 || r.right > innerWidth) {
      e.scrollIntoView({ block: 'center', inline: 'center' });
      r = e.getBoundingClientRect();
    }
    const cs = getComputedStyle(e);
    if (cs.visibility === 'hidden' || Number(cs.opacity) === 0) return false;
    // On top at its centre: a control behind an open dialog is not clickable.
    const hit = document.elementFromPoint(r.left + r.width / 2, r.top + r.height / 2);
    return !!hit && (hit === e || e.contains(hit) || hit.contains(e));
  }

  function state(e) {
    return { tag: e.tagName, text: (e.innerText || attr(e, 'aria-label')).slice(0, 80),
      checked: e.getAttribute('aria-checked') ?? e.getAttribute('data-state') ?? (e.checked === undefined ? null : e.checked),
      expanded: e.getAttribute('aria-expanded') };
  }

  /** Find the one element an act is about. */
  function target(o) {
    const scope = o.within ? document.querySelector(o.within) : document;
    if (!scope) return { why: `nothing matches within: ${o.within}` };
    let all;
    if (o.selector) {
      all = [...scope.querySelectorAll(o.selector)].filter(visible);
    } else {
      const want = String(o.text).trim(), low = want.toLowerCase();
      const hit = (e) => {
        const l = label(e), a = attr(e, 'aria-label').trim();
        return o.contains ? (l.toLowerCase().includes(low) || a.toLowerCase().includes(low)) : (l === want || a === want);
      };
      all = [...scope.querySelectorAll(CONTROLS)].filter(hit).filter(visible);
      // A row and the button inside it both carry the label: keep the innermost.
      all = all.filter((e) => !all.some((x) => x !== e && e.contains(x)));
    }
    if (o.nth != null) return all[o.nth] ? { el: all[o.nth], matches: all.length } : { why: `no match number ${o.nth}`, matches: all.length };
    if (all.length === 1) return { el: all[0], matches: 1 };
    if (!all.length) return { why: 'no visible element matches', matches: 0 };
    return { why: `${all.length} visible elements match; give a selector, within, or nth`, matches: all.length,
      candidates: all.slice(0, 8).map((e, i) => ({ i, tag: e.tagName, label: label(e).slice(0, 60) })) };
  }

  function act(o) {
    // The tab can navigate between the worker's check and this script; check again here.
    if (location.origin !== o.origin) return { done: false, why: `page is now ${location.origin}; nothing was clicked or typed` };
    const L = new RegExp(o.sendLabel, 'i'), I = new RegExp(o.sendIcon, 'i');
    let el;
    if (o.type === 'dom_key' && !o.selector && !o.text) {
      el = document.activeElement || document.body;
    } else {
      const t = target(o);
      if (!t.el) return { done: false, ...t };
      el = t.el;
    }
    const r = el.getBoundingClientRect();
    const base = { bubbles: true, cancelable: true, view: window, pointerType: 'mouse',
      clientX: Math.round(r.left + r.width / 2), clientY: Math.round(r.top + r.height / 2) };
    const fire = (types, extra = {}) => {
      for (const t of types) {
        const Ev = t.startsWith('pointer') ? PointerEvent : MouseEvent;
        el.dispatchEvent(new Ev(t, { ...base, button: 0, ...extra }));
      }
    };

    if (o.type === 'dom_click') {
      const how = o.how;
      if (how !== 'hover' && how !== 'focus' && isSend(el, L, I) && !o.confirm) {
        return { done: false, sent: false, why: NOSEND, label: label(el).slice(0, 60) };
      }
      const before = state(el);
      if (how === 'hover') fire(['pointerover', 'pointerenter', 'mouseover', 'mouseenter', 'pointermove', 'mousemove'], { buttons: 0 });
      else if (how === 'focus') el.focus();
      else if (how === 'rightclick') fire(['pointerover', 'pointerdown', 'mousedown', 'pointerup', 'mouseup', 'contextmenu'], { button: 2, buttons: 2 });
      else {
        // press:'down' opens a select or menu without a release: a release over the open
        // list picks whatever item sits under the pointer (1 Dec 2026, it picked Ultra).
        const seq = o.pressOnly ? ['pointerover', 'pointerdown', 'mousedown']
          : ['pointerover', 'pointerdown', 'mousedown', 'pointerup', 'mouseup', 'click'];
        fire(seq);
        if (how === 'dblclick') { fire(seq); el.dispatchEvent(new MouseEvent('dblclick', { ...base, detail: 2 })); }
      }
      return { done: true, how, pressOnly: o.pressOnly, before, after: state(el), label: label(el).slice(0, 60) };
    }

    if (o.type === 'dom_key') {
      const name = keyName(o.key);
      if (!name) return { done: false, why: `unknown key ${JSON.stringify(o.key)}: use Enter, Escape, Tab, Backspace, Delete, Space, an arrow, Home, End, PageUp, PageDown or one character` };
      if (o.selector || o.text) el.focus();
      const active = document.activeElement;
      if (keySends(el, active, name, o.mods, L, I) && !o.confirm) return { done: false, sent: false, why: NOSEND };
      const key = name === 'Space' ? ' ' : name;
      const kc = KEY_CODES[name] || (key.length === 1 ? key.toUpperCase().charCodeAt(0) : 0);
      const code = name === 'Space' ? 'Space' : (/^[a-z]$/i.test(key) ? 'Key' + key.toUpperCase() : (/^\d$/.test(key) ? 'Digit' + key : key));
      const k = { key, code, keyCode: kc, which: kc, bubbles: true, cancelable: true, composed: true,
        altKey: !!(o.mods & 1), ctrlKey: !!(o.mods & 2), metaKey: !!(o.mods & 4), shiftKey: !!(o.mods & 8) };
      const to = active && active !== document.body && !(o.selector || o.text) ? active : el;
      const down = to.dispatchEvent(new KeyboardEvent('keydown', k));
      if (key.length === 1 || key === 'Enter') to.dispatchEvent(new KeyboardEvent('keypress', k));
      to.dispatchEvent(new KeyboardEvent('keyup', k));
      return { done: true, key: name, mods: o.mods, target: state(to), defaultPrevented: !down };
    }

    // dom_fill
    if (o.value == null) return { done: false, why: 'dom_fill needs value' };
    const tag = String(el.tagName).toUpperCase();
    if (tag === 'SELECT') {
      el.value = o.value;
      el.dispatchEvent(new Event('input', { bubbles: true }));
      el.dispatchEvent(new Event('change', { bubbles: true }));
      return { done: true, selected: el.value === o.value };
    }
    if (!(el.isContentEditable || tag === 'TEXTAREA' || tag === 'INPUT')) {
      return { done: false, why: `${tag} is not a text field; give the selector of the input itself` };
    }
    const box = messageBox(el);
    if (box && el.isContentEditable && /[\r\n]/.test(o.value) && !o.confirm) {
      return { done: false, sent: false, why: 'a line break in a message box can send it. ' + NOSEND };
    }
    if (box && o.commit && !o.confirm) return { done: false, sent: false, why: 'commit presses Enter in a message box. ' + NOSEND };
    el.focus();
    if (el.isContentEditable) {
      const sel = window.getSelection(); const range = document.createRange();
      range.selectNodeContents(el); sel.removeAllRanges(); sel.addRange(range);
      document.execCommand('insertText', false, o.value);
    } else {
      const proto = tag === 'TEXTAREA' ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype;
      Object.getOwnPropertyDescriptor(proto, 'value').set.call(el, o.value);
      el.dispatchEvent(new Event('input', { bubbles: true }));
      el.dispatchEvent(new Event('change', { bubbles: true }));
    }
    if (o.commit) {
      // Finish the way a person does, so pages that save on Enter or on blur save.
      for (const t of ['keydown', 'keyup']) {
        el.dispatchEvent(new KeyboardEvent(t, { key: 'Enter', code: 'Enter', keyCode: 13, which: 13, bubbles: true, cancelable: true }));
      }
      el.blur();
      el.dispatchEvent(new FocusEvent('focusout', { bubbles: true }));
    }
    // Length only: the value may be a secret (a password or API key field).
    return { done: true, length: (el.value ?? el.innerText ?? '').length };
  }

  const scrollable = (e) => e && e.scrollHeight > e.clientHeight + 10 && /auto|scroll|overlay/.test(getComputedStyle(e).overflowY);
  const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
  const HIDDEN = { hidden: true, why: 'the tab is in the background, where the browser pauses its timers and lazy loading. ' +
    'Ask the owner to bring it to the front (or use activate_tab on a tab of ours), then call again.' };

  function scroller(sel) {
    let el = sel ? document.querySelector(sel) : null;
    if (sel && !el) return null;
    while (el && !scrollable(el)) el = el.parentElement;
    return el || document.scrollingElement || document.documentElement;
  }

  async function scroll(o) {
    if (document.visibilityState === 'hidden') return { scrolled: false, ...HIDDEN };
    const box = scroller(o.selector);
    if (!box) return { scrolled: false, why: `nothing matches ${o.selector}` };
    const startTop = box.scrollTop;
    for (let i = 0; i < o.steps; i++) {
      const step = o.px || Math.round(box.clientHeight * 0.8);
      const up = o.dir === 'up' || o.dir === 'top';
      if (o.dir === 'top') box.scrollTop = 0;
      else if (o.dir === 'bottom') box.scrollTop = box.scrollHeight;
      else box.scrollTop += up ? -step : step;
      box.dispatchEvent(new WheelEvent('wheel', { deltaY: up ? -step : step, bubbles: true }));
      if (o.waitMs) await sleep(o.waitMs);
    }
    return { scrolled: true, container: box.id ? '#' + box.id : box.tagName, from: Math.round(startTop),
      scrollTop: Math.round(box.scrollTop), scrollHeight: box.scrollHeight, clientHeight: box.clientHeight,
      atTop: box.scrollTop <= 1, atBottom: box.scrollTop + box.clientHeight >= box.scrollHeight - 2 };
  }

  async function collect(o) {
    if (document.visibilityState === 'hidden') return { complete: false, items: [], ...HIDDEN };
    const t0 = Date.now();
    const rows = () => [...document.querySelectorAll(o.selector)];
    const first = rows()[0];
    if (!first) return { complete: false, items: [], why: `no rows match ${o.selector}` };
    let box = first;
    while (box && !scrollable(box)) box = box.parentElement;
    box = box || document.scrollingElement;
    const read = (e) => {
      const holder = o.idAttr && e.closest ? e.closest(`[${o.idAttr}]`) : null;
      const id = holder ? holder.getAttribute(o.idAttr) : null;
      const meta = o.attr ? e.getAttribute(o.attr) : null;
      const body = (e.innerText || '').slice(0, o.maxChars);
      // A stable id when the page has one: a row whose text grows (a reaction, "edited") stays one row.
      return { k: id || (meta || '') + '\u0001' + body, id, meta, text: body };
    };
    const out = [], known = new Set();
    mergeRows(out, known, rows().map(read));
    let steps = 0, quietSince = Date.now(), lastHeight = box.scrollHeight, end = false;
    while (steps < o.maxSteps && out.length < o.maxItems && Date.now() - t0 < o.budgetMs) {
      const step = o.stepPx || Math.round(box.clientHeight * 0.7);
      box.scrollTop += o.up ? -step : step;
      box.dispatchEvent(new WheelEvent('wheel', { deltaY: o.up ? -step : step, bubbles: true }));
      steps++;
      await sleep(o.waitMs);
      const got = mergeRows(out, known, rows().map(read));
      const atEnd = o.up ? box.scrollTop <= 1 : box.scrollTop + box.clientHeight >= box.scrollHeight - 2;
      if (got || box.scrollHeight !== lastHeight || !atEnd) quietSince = Date.now();
      lastHeight = box.scrollHeight;
      // At the end, nothing new and the list's height still for the settle time: nothing more is coming.
      if (atEnd && Date.now() - quietSince >= o.settleMs) { end = true; break; }
    }
    return { complete: end, steps, count: out.length, ms: Date.now() - t0, scrollTop: Math.round(box.scrollTop),
      items: out.map(({ id, meta, text: body }) => ({ id, meta, text: body })) };
  }

  function clickElement(el) {
    const r = el.getBoundingClientRect();
    const o = {
      bubbles: true,
      cancelable: true,
      view: window,
      clientX: Math.round(r.left + r.width / 2),
      clientY: Math.round(r.top + r.height / 2),
    };
    for (const t of ['pointerover', 'pointerdown', 'mousedown', 'pointerup', 'mouseup', 'click']) {
      const Ev = t.startsWith('pointer') ? PointerEvent : MouseEvent;
      el.dispatchEvent(new Ev(t, o));
    }
    return r;
  }

  globalThis.__diaDom = { NOSEND, label, isSend, messageBox, keyName, keySends, mergeRows, clickElement, act, scroll, collect };
})();
