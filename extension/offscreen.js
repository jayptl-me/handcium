// Video muxer. The worker forwards screencast frames here; each one is painted
// onto the canvas as it arrives, and MediaRecorder records the canvas live. So
// the video keeps the real wall-clock timing of the walk — an idle second is a
// still second, a fast click is a fast click — with no ffmpeg anywhere.
let canvas = null;
let ctx = null;
let rec = null;
let chunks = [];
let stream = null;
let startedAt = 0;
let drawn = 0;

function setup() {
  if (canvas) return;
  canvas = document.getElementById('c');
  ctx = canvas.getContext('2d', { alpha: false });
  ctx.fillStyle = '#ffffff';
  ctx.fillRect(0, 0, canvas.width, canvas.height);
}

function pickMime() {
  const candidates = [
    'video/webm;codecs=vp9',
    'video/webm;codecs=vp8',
    'video/webm',
  ];
  for (const m of candidates) {
    if (typeof MediaRecorder !== 'undefined' && MediaRecorder.isTypeSupported(m)) return m;
  }
  return '';
}

async function draw(dataUrl, w, h) {
  setup();
  const img = new Image();
  await new Promise((resolve, reject) => {
    img.onload = resolve;
    img.onerror = reject;
    img.src = dataUrl.startsWith('data:') ? dataUrl : 'data:image/jpeg;base64,' + dataUrl;
  });
  // Letterbox rather than stretch: a changed viewport mid-walk should not
  // distort everything recorded after it.
  const scale = Math.min(canvas.width / img.width, canvas.height / img.height);
  const dw = Math.round(img.width * scale);
  const dh = Math.round(img.height * scale);
  const dx = Math.round((canvas.width - dw) / 2);
  const dy = Math.round((canvas.height - dh) / 2);
  ctx.fillStyle = '#000000';
  ctx.fillRect(0, 0, canvas.width, canvas.height);
  ctx.drawImage(img, dx, dy, dw, dh);
  drawn += 1;
}

function start(msg) {
  setup();
  if (msg.width && msg.height) {
    canvas.width = Math.round(msg.width);
    canvas.height = Math.round(msg.height);
    ctx.fillStyle = '#ffffff';
    ctx.fillRect(0, 0, canvas.width, canvas.height);
  }
  stream = canvas.captureStream(Number(msg.fps || 12));
  const mime = pickMime();
  chunks = [];
  drawn = 0;
  rec = new MediaRecorder(stream, { ...(mime ? { mimeType: mime } : {}), videoBitsPerSecond: Number(msg.bitrate || 2500000) });
  rec.ondataavailable = (e) => { if (e.data && e.data.size) chunks.push(e.data); };
  rec.start(250);
  startedAt = Date.now();
  return { started: true, mime: mime || 'video/webm', width: canvas.width, height: canvas.height };
}

function blobToBase64(blob) {
  return new Promise((resolve, reject) => {
    const fr = new FileReader();
    fr.onload = () => resolve(String(fr.result).split(',')[1] || '');
    fr.onerror = () => reject(new Error('could not read the recorded blob'));
    fr.readAsDataURL(blob);
  });
}

function stop() {
  return new Promise((resolve) => {
    if (!rec) return resolve({ base64: '', bytes: 0, frames: drawn, durationMs: 0 });
    const finish = async () => {
      const blob = new Blob(chunks, { type: rec.mimeType || 'video/webm' });
      const base64 = await blobToBase64(blob).catch(() => '');
      const out = { base64, bytes: blob.size, mime: rec.mimeType || 'video/webm', frames: drawn, durationMs: Date.now() - startedAt };
      try { stream.getTracks().forEach((t) => t.stop()); } catch (e) {}
      rec = null; stream = null; chunks = [];
      resolve(out);
    };
    rec.onstop = finish;
    try { rec.stop(); } catch (e) { finish(); }
  });
}

chrome.runtime.onMessage.addListener((msg, _sender, reply) => {
  if (!msg || msg.target !== 'offscreen') return false;
  if (msg.type === 'frame') {
    draw(msg.data, msg.width, msg.height).then(() => reply({ ok: true, drawn })).catch((e) => reply({ ok: false, error: String(e) }));
    return true;
  }
  if (msg.type === 'start') { reply(start(msg)); return true; }
  if (msg.type === 'stop') { stop().then(reply); return true; }
  if (msg.type === 'status') { reply({ recording: !!rec, frames: drawn, durationMs: startedAt ? Date.now() - startedAt : 0 }); return true; }
  return false;
});
