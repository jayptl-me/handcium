package sites

import "strings"

const geminiComposer = "((document.querySelector('[aria-label=\"Enter a prompt for Gemini\"]'))" +
	" || ([...document.querySelectorAll('[contenteditable=\"true\"]')]" +
	".find(e => e.getBoundingClientRect().width > 0)))"

const geminiSampleRaw = `(() => {
  if (!window.__diaBeat) {
    window.__diaBeat = { at: Date.now() };
    new MutationObserver(() => { window.__diaBeat.at = Date.now(); })
      .observe(document.body, {subtree: true, childList: true, characterData: true, attributes: true});
  }
  const c = __COMPOSER__;
  const asst = [...document.querySelectorAll('.response-container-content')];
  const before = __BEFORE__;
  const mine = asst.length > before ? asst.slice(before) : asst.slice(-1);
  return JSON.stringify({
    url: location.href,
    title: (document.title || '').replace(/\s*-\s*Google Gemini\s*$/, '').trim(),
    composer: !!c,
    draft: c ? (c.innerText || '') : '',
    stop: __STOP__,
    send: __SEND__,
    assistants: asst.length,
    fresh: asst.length > before,
    still: Math.round((Date.now() - window.__diaBeat.at) / 1000),
    text: mine.map(e => (e.innerText || '')).join('\n\n')
  });
})()`

var GeminiSample = strings.Replace(
	strings.Replace(geminiSampleRaw, "__STOP__", anyLabel("stop response", "stop"), 1),
	"__SEND__", anyLabel("send message", "send"), 1)

const geminiSend = `(async () => {
  const vis = (b) => b.getBoundingClientRect().width > 0;
  const c = __COMPOSER__;
  if (!c) return JSON.stringify({ok: false, why: 'no composer'});
  let box = c;
  for (let i = 0; i < 6 && box.parentElement; i++) box = box.parentElement;
  const send = [...(box || document).querySelectorAll('button')]
    .filter(b => vis(b) && !b.disabled &&
      /send/i.test(b.getAttribute('aria-label') || '')).pop();
  if (!send) return JSON.stringify({ok: false, why: 'no enabled send button yet'});
  const before = (c.innerText || '').length;
  send.click();
  await new Promise(r => setTimeout(r, 350));
  const cleared = (c.innerText || '').length < before;
  const moved = /^\/app\/[0-9a-f-]{8,}/.test(location.pathname);
  const stopping = [...document.querySelectorAll('button')].some(
    b => vis(b) && (b.getAttribute('aria-label') || '').toLowerCase().startsWith('stop'));
  if (moved || stopping || cleared) return JSON.stringify({ok: true});
  return JSON.stringify({ok: false, why: 'the click did not take yet'});
})()`

// Gemini's stop script answers ok whether or not a stop control was found,
// exactly as measured in Python; preserved verbatim.
const geminiStop = `(() => {
  const stop = [...document.querySelectorAll('button')]
    .filter(b => b.getBoundingClientRect().width > 0)
    .find(b => ['stop response', 'stop'].includes(
      (b.getAttribute('aria-label') || '').toLowerCase()));
  if (!stop) return JSON.stringify({ok: true});
  stop.click();
  return JSON.stringify({ok: true});
})()`

// Gemini has no record script: none was measured, so this site takes the
// no-record path (page text after the hard settle, completion unstated).
var Gemini = &Site{
	ID:                "gemini",
	Home:              "https://gemini.google.com/app",
	ConvPattern:       `/app/([0-9a-f-]{8,})`,
	TitleStripPattern: `\s*-\s*Google Gemini\s*$`,
	LimitPatterns: []string{
		`you(?:'ve| have) reached .{0,40}limit`,
		`usage limit`,
		`rate limit`,
		`too many requests`,
		`try again (in|at) `,
		`limit (will )?reset`,
	},
	Composer:         geminiComposer,
	Sample:           GeminiSample,
	Type:             claudeType,
	Send:             geminiSend,
	Stop:             geminiStop,
	Clear:            claudeClear,
	Record:           "",
	RecordKind:       "",
	StatesCompletion: false,
}
