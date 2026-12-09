package sites

import "strings"

const mistralComposer = "(([...document.querySelectorAll(\"div.ProseMirror[contenteditable='true']\")]" +
	".find(e => e.getBoundingClientRect().width > 0))" +
	" || document.querySelector(\"[contenteditable='true']\"))"

const mistralSampleRaw = `(() => {
  if (!window.__diaBeat) {
    window.__diaBeat = { at: Date.now() };
    new MutationObserver(() => { window.__diaBeat.at = Date.now(); })
      .observe(document.body, {subtree: true, childList: true, characterData: true, attributes: true});
  }
  const c = __COMPOSER__;
  const asst = [...document.querySelectorAll('[data-message-author-role="assistant"]')];
  const before = __BEFORE__;
  const mine = asst.length > before ? asst.slice(before) : asst.slice(-1);
  const clean = (t) => (t || '').split('\n')
    .filter(line => !/^\s*\d{1,2}:\d{2}\s*(am|pm)?\s*$/i.test(line)).join('\n').trim();
  return JSON.stringify({
    url: location.href,
    title: (document.title || '').replace(/\s*[-–|]\s*Vibe\s*$/, '').trim(),
    composer: !!c,
    draft: c ? (c.innerText || '') : '',
    stop: __STOP__,
    send: __SEND__,
    assistants: asst.length,
    fresh: asst.length > before,
    still: Math.round((Date.now() - window.__diaBeat.at) / 1000),
    text: mine.map(e => clean(e.innerText)).join('\n\n')
  });
})()`

var MistralSample = strings.Replace(
	strings.Replace(mistralSampleRaw, "__STOP__",
		anyLabel("stop generation", "stop", "cancel", "arrêter", "annuler"), 1),
	"__SEND__", submitReady(), 1)

const mistralSend = `(async () => {
  const c = __COMPOSER__;
  if (!c) return JSON.stringify({ok: false, why: 'no composer'});
  const form = c.closest('form');
  const send = [...(form || document).querySelectorAll('button[type="submit"]')]
    .filter(b => !b.disabled && b.getBoundingClientRect().width > 0).pop();
  if (!send) return JSON.stringify({ok: false, why: 'no enabled submit button yet'});
  const before = (c.innerText || '').length;
  send.click();
  await new Promise(r => setTimeout(r, 350));
  const cleared = (c.innerText || '').length < before;
  const moved = /^\/work\/[0-9a-f-]{8,}/.test(location.pathname);
  const stopping = [...document.querySelectorAll('button')].some(
    b => b.getBoundingClientRect().width > 0 &&
         (b.getAttribute('aria-label') || '').toLowerCase().startsWith('stop'));
  if (moved || stopping || cleared) return JSON.stringify({ok: true});
  return JSON.stringify({ok: false, why: 'the click did not take yet'});
})()`

const mistralStop = `(() => {
  const stop = [...document.querySelectorAll('button')]
    .filter(b => b.getBoundingClientRect().width > 0)
    .find(b => ['stop generation', 'stop', 'cancel', 'arrêter', 'annuler']
      .includes((b.getAttribute('aria-label') || '').toLowerCase()));
  if (!stop) return JSON.stringify({ok: false, why: 'no stop control'});
  stop.click();
  return JSON.stringify({ok: true});
})()`

const mistralRecord = `(async () => {
  const m = (location.pathname || '').match(/\/work\/([0-9a-f-]{8,})/);
  if (!m) return JSON.stringify({ok: false, why: 'no conversation yet'});
  const chatId = m[1];
  const input = encodeURIComponent(JSON.stringify({
    0: {json: {id: chatId}},
    1: {json: {chatId: chatId}}
  }));
  const r = await fetch('/api/trpc/chat.byId,message.all?batch=1&input=' + input,
                        {credentials: 'include', headers: {accept: 'application/json'}});
  if (!r.ok) return JSON.stringify({ok: false, why: 'record ' + r.status});
  const raw = await r.text();
  let batch;
  try { batch = JSON.parse(raw); }
  catch (e) {
    batch = raw.trim().split('\n').filter(Boolean)
      .map(l => { try { return JSON.parse(l); } catch (_) { return null; } })
      .filter(Boolean);
  }
  const pick = (i) => (batch && batch[i] && batch[i].result && batch[i].result.data &&
                       batch[i].result.data.json) || null;
  const chat = pick(0) || {};
  const items = (pick(1) || {}).items || [];
  const msgs = items.slice().sort((a, b) =>
    Date.parse((a && a.createdAt) || 0) - Date.parse((b && b.createdAt) || 0));
  let best = null;
  for (let i = msgs.length - 1; i >= 0; i--) {
    const x = msgs[i];
    if (!x || String(x.role || '').toLowerCase() !== 'assistant') continue;
    const body = typeof x.content === 'string' ? x.content
                 : (x.content && typeof x.content.text === 'string' ? x.content.text : '');
    if (!body || !body.trim()) continue;
    best = x;
    break;
  }
  if (!best) return JSON.stringify({ok: false, why: 'no assistant text yet',
                                   conversationId: chatId});
  const flagKey = ['status', 'generationStatus', 'state', 'finishReason', 'isGenerating',
                   'streaming', 'pending'].filter(k => k in best)[0] || null;
  const stop = [...document.querySelectorAll('button')].some(
    b => b.getBoundingClientRect().width > 0 &&
         (b.getAttribute('aria-label') || '').toLowerCase().startsWith('stop'));
  return JSON.stringify({
    ok: true,
    conversationId: chatId,
    messageId: best.id || best.uuid || null,
    text: typeof best.content === 'string' ? best.content
          : (best.content && best.content.text) || '',
    flag: flagKey ? {key: flagKey, value: best[flagKey]} : null,
    stop: stop,
    chatUpdatedAt: chat.updatedAt || null,
    messages: msgs.length,
    assistants: msgs.filter(x => x && String(x.role || '').toLowerCase() === 'assistant').length
  });
})()`

func mistralDone(record map[string]any) bool {
	if flag, present := record["flag"]; present && flag != nil {
		if b, isBool := flag.(bool); !isBool || b {
			return false
		}
	}
	if stop, _ := record["stop"].(bool); stop {
		return false
	}
	text, _ := record["text"].(string)
	return strings.TrimSpace(text) != ""
}

// Mistral (Vibe) has no completion field any source has found, so its record
// is reported unstated and the stop control is the finish witness.
var Mistral = &Site{
	ID:                "mistral",
	Home:              "https://chat.mistral.ai/work",
	ConvPattern:       `/work/([0-9a-f-]{8,})`,
	TitleStripPattern: `\s*[-–|]\s*Vibe\s*$`,
	LimitPatterns: []string{
		`out of (?:messages|credits)`,
		`limit (?:reached|will reset)`,
		`try again (?:in|at|tomorrow)`,
		`upgrade to (?:pro|continue)`,
	},
	Composer:         mistralComposer,
	Sample:           MistralSample,
	Type:             claudeType,
	Send:             mistralSend,
	Stop:             mistralStop,
	Clear:            claudeClear,
	Record:           mistralRecord,
	RecordKind:       "rest",
	StatesCompletion: false,
	DoneFunc:         mistralDone,
}
