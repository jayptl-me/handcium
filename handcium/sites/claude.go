package sites

import "strings"

const claudeComposer = "(([...document.querySelectorAll(\"div.ProseMirror[contenteditable='true']\")]" +
	".find(e => e.getBoundingClientRect().width > 0))" +
	" || document.querySelector(\"[contenteditable='true']\"))"

const claudeSampleRaw = `(() => {
  if (!window.__diaBeat) {
    window.__diaBeat = { at: Date.now() };
    new MutationObserver(() => { window.__diaBeat.at = Date.now(); })
      .observe(document.body, {subtree: true, childList: true, characterData: true, attributes: true});
  }
  const c = __COMPOSER__;
  const asst = [...document.querySelectorAll(
    '[data-testid="assistant-message"], .font-claude-response')];
  const before = __BEFORE__;
  const mine = asst.length > before ? asst.slice(before) : asst.slice(-1);
  return JSON.stringify({
    url: location.href,
    title: (document.title || '').replace(/\s*[-–]\s*Claude\s*$/, '').trim(),
    composer: !!c,
    draft: c ? (c.innerText || '') : '',
    stop: __STOP__,
    send: __SEND__,
    streaming: !!document.querySelector('[data-is-streaming="true"]'),
    assistants: asst.length,
    fresh: asst.length > before,
    still: Math.round((Date.now() - window.__diaBeat.at) / 1000),
    text: mine.map(e => {
      const m = e.querySelector('.standard-markdown, .progressive-markdown');
      return ((m || e).innerText || '');
    }).join('\n\n')
  });
})()`

var ClaudeSample = strings.Replace(
	strings.Replace(claudeSampleRaw, "__STOP__", anyLabel("stop response", "stop"), 1),
	"__SEND__", anyLabel("send message", "send"), 1)

const claudeType = `(() => {
  const c = __COMPOSER__;
  if (!c) return JSON.stringify({ok: false, why: 'no composer'});
  c.focus(); c.click();
  document.execCommand('selectAll');
  document.execCommand('delete');
  document.execCommand('insertText', false, __TEXT__);
  return JSON.stringify({ok: true, draft: (c.innerText || '')});
})()`

const claudeSend = `(async () => {
  const vis = (b) => b.getBoundingClientRect().width > 0;
  const c = __COMPOSER__;
  const form = c ? c.closest('form') : null;
  const send = [...(form || document).querySelectorAll(
      'button[data-testid="chat-input-send"], button[type="submit"]')]
    .filter(b => vis(b) && !b.disabled).pop();
  if (!send) return JSON.stringify({ok: false, why: 'no enabled send button yet'});
  const before = (c.innerText || '').length;
  send.click();
  await new Promise(r => setTimeout(r, 350));
  const cleared = (c.innerText || '').length < before;
  const moved = location.pathname !== '/new' && /^\/chat\//.test(location.pathname);
  const stopping = [...document.querySelectorAll('button')].some(
    b => vis(b) && (b.getAttribute('aria-label') || '').toLowerCase().startsWith('stop'));
  if (moved || stopping || cleared) return JSON.stringify({ok: true});
  return JSON.stringify({ok: false, why: 'the click did not take yet'});
})()`

const claudeStop = `(() => {
  const stop = [...document.querySelectorAll('button')]
    .filter(b => b.getBoundingClientRect().width > 0)
    .find(b => ['stop response', 'stop'].includes(
      (b.getAttribute('aria-label') || '').toLowerCase()));
  if (!stop) return JSON.stringify({ok: false, why: 'no stop control'});
  stop.click();
  return JSON.stringify({ok: true});
})()`

const claudeClear = `(() => {
  const c = __COMPOSER__;
  if (!c) return 'no composer';
  c.focus(); c.click();
  document.execCommand('selectAll');
  document.execCommand('delete');
  return (c.innerText || '').trim();
})()`

const claudeRecord = `(async () => {
  const path = location.pathname || '';
  const m = path.match(/\/chat\/([0-9a-f-]{8,})/);
  if (!m) return JSON.stringify({ok: false, why: 'no conversation yet'});
  const conv = m[1];
  const ck = (n) => {
    const hit = (document.cookie || '').split(';').map(s => s.trim())
      .find(s => s.startsWith(n + '='));
    return hit ? decodeURIComponent(hit.slice(n.length + 1)) : '';
  };
  let org = ck('lastActiveOrg');
  if (!org) {
    const r0 = await fetch('/api/organizations', {credentials: 'include',
                                                 headers: {accept: 'application/json'}});
    if (!r0.ok) return JSON.stringify({ok: false, why: 'organizations ' + r0.status});
    const orgs = await r0.json();
    org = (orgs && orgs[0] && (orgs[0].uuid || orgs[0].id)) || '';
  }
  if (!org) return JSON.stringify({ok: false, why: 'no organization'});
  const url = '/api/organizations/' + org + '/chat_conversations/' + conv +
              '?tree=true&rendering_mode=messages&render_all_tools=true';
  const r = await fetch(url, {credentials: 'include', headers: {accept: 'application/json'}});
  if (!r.ok) return JSON.stringify({ok: false, why: 'record ' + r.status});
  const j = await r.json();
  const all = Array.isArray(j.chat_messages) ? j.chat_messages : [];
  const byId = new Map(all.map(x => [x.uuid, x]));
  let chain = [];
  let cur = j.current_leaf_message_uuid ? byId.get(j.current_leaf_message_uuid) : null;
  for (let g = 0; cur && g < 500; g++) {
    chain.push(cur);
    cur = cur.parent_message_uuid ? byId.get(cur.parent_message_uuid) : null;
  }
  chain.reverse();
  const ordered = chain.length ? chain
    : all.slice().sort((a, b) => (a.index || 0) - (b.index || 0));
  let best = null;
  for (let i = ordered.length - 1; i >= 0; i--) {
    const msg = ordered[i];
    if (!msg || msg.sender !== 'assistant') continue;
    const blocks = Array.isArray(msg.content) ? msg.content : [];
    const text = blocks.filter(b => b && b.type === 'text' && typeof b.text === 'string')
                      .map(b => b.text).join('\n\n');
    const body = text || (typeof msg.text === 'string' ? msg.text : '');
    if (!body.trim()) continue;
    best = {id: msg.uuid, text: body,
            status: msg.stop_reason === undefined ? null : msg.stop_reason,
            truncated: msg.truncated === true};
    break;
  }
  if (!best) return JSON.stringify({ok: false, why: 'no assistant text yet',
                                   conversationId: conv});
  return JSON.stringify({
    ok: true,
    conversationId: conv,
    messageId: best.id,
    text: best.text,
    status: best.status,
    truncated: best.truncated,
    streaming: !!document.querySelector('[data-is-streaming="true"]'),
    messages: ordered.length,
    assistants: ordered.filter(x => x && x.sender === 'assistant').length
  });
})()`

func claudeDone(record map[string]any) bool {
	if record["status"] != "end_turn" {
		return false
	}
	if truncated, _ := record["truncated"].(bool); truncated {
		return false
	}
	if streaming, _ := record["streaming"].(bool); streaming {
		return false
	}
	text, _ := record["text"].(string)
	return strings.TrimSpace(text) != ""
}

// Claude is measured on a real tab (composer, send, stop, record above).
var Claude = &Site{
	ID:                "claude",
	Home:              "https://claude.ai/new",
	ConvPattern:       `/chat/([0-9a-f-]{8,})`,
	TitleStripPattern: `\s*[-–]\s*Claude\s*$`,
	LimitPatterns: []string{
		`you(?:'ve| have) reached .{0,40}limit`,
		`message limit`,
		`usage limit`,
		`try again (in|at) `,
		`limit (will )?reset`,
	},
	Composer:         claudeComposer,
	Sample:           ClaudeSample,
	Type:             claudeType,
	Send:             claudeSend,
	Stop:             claudeStop,
	Clear:            claudeClear,
	Record:           claudeRecord,
	RecordKind:       "rest",
	StatesCompletion: true,
	DoneFunc:         claudeDone,
}
