// iPhone Cam: streams this phone's camera to the computer when an app there opens the camera.
//
// The camera is encoded to H.264 in hardware (WebCodecs) and sent on this page's WebSocket, the same HTTPS
// connection the page came from: through Tailscale, which WebRTC's media wouldn't use on iOS.
'use strict';

const $ = (s) => document.querySelector(s);
const ui = {
  dot: $('#dot'), status: $('#status'), preview: $('#preview'),
  start: $('#start'), stop: $('#stop'), flip: $('#flip'), dark: $('#dark'), test: $('#test'),
  install: $('#install'), notifyCard: $('#notify-card'), notify: $('#notify'), blackout: $('#blackout'),
};

const standalone = navigator.standalone === true || matchMedia('(display-mode: standalone)').matches;
let ws = null, stream = null, wakeLock = null;
let server = { wanted: false, streaming: false, push: false };
let connected = false, starting = false, streaming = false, userStopped = false, error = '';
let facing = 'environment';
try { facing = localStorage.getItem('facing') || facing; } catch {}

// --- connection to the computer -----------------------------------------------------------------------

function connect() {
  ws = new WebSocket(`${location.protocol === 'https:' ? 'wss' : 'ws'}://${location.host}/ws`);
  ws.binaryType = 'arraybuffer';
  ws.onopen = () => {
    connected = true;
    if (streaming) announce(); // the computer ends a stream with its socket: start it again
    render();
  };
  ws.onclose = () => { connected = false; ws = null; render(); setTimeout(connect, 1500); };
  ws.onmessage = (e) => handle(JSON.parse(e.data));
}

function send(msg) { if (ws && ws.readyState === 1) ws.send(JSON.stringify(msg)); }

function handle(msg) {
  switch (msg.type) {
    case 'state':
      server = msg;
      if (server.wanted && !streaming && !userStopped) start();
      break;
    case 'start':
      userStopped = false;
      start();
      break;
    case 'stop':
      stop(false);
      break;
    case 'keyframe':
      forceKey = true;
      break;
    case 'error':
      fail(new Error(msg.message));
      break;
  }
  render();
}

// --- camera -------------------------------------------------------------------------------------------

function camera() {
  return navigator.mediaDevices.getUserMedia({
    audio: false,
    video: { facingMode: { ideal: facing }, width: { ideal: 1920 }, height: { ideal: 1080 }, frameRate: { ideal: 30 } },
  });
}

// --- encoder ------------------------------------------------------------------------------------------

const BITRATE = 6_000_000; // plenty for 1080p30 on a local link
const KEY_EVERY_MS = 2000; // a keyframe this often lets the computer recover from anything within 2 s
let codec = null, enc = null, encW = 0, encH = 0, forceKey = true, lastKeyAt = 0;
let paramSets = null, lenSize = 4, canvas = null, ctx = null;
let sentBytes = 0, rate = 0;

async function pickCodec() {
  // High, Main, then Baseline profile, all at level 4.0 (1080p30).
  for (const c of ['avc1.640028', 'avc1.4d0028', 'avc1.42e028']) {
    try {
      const r = await VideoEncoder.isConfigSupported({ codec: c, width: 1920, height: 1080, bitrate: BITRATE, framerate: 30 });
      if (r.supported) return c;
    } catch {}
  }
  throw new Error('this iPhone has no H.264 encoder for the web');
}

function configure(w, h) {
  if (enc) { try { enc.close(); } catch {} }
  encW = w; encH = h; paramSets = null; forceKey = true;
  enc = new VideoEncoder({ output: onChunk, error: (e) => fail(e) });
  enc.configure({ codec, width: w, height: h, bitrate: BITRATE, framerate: 30, latencyMode: 'realtime', avc: { format: 'avc' } });
}

// Each new camera frame: draw it (the canvas applies the camera's rotation), encode it. Frames are dropped
// rather than queued when the encoder or the network falls behind, so the delay stays low.
function pump() {
  if (!streaming) return;
  ui.preview.requestVideoFrameCallback(() => { try { encodeFrame(); } catch (e) { fail(e); return; } pump(); });
}

function encodeFrame() {
  const v = ui.preview;
  const w = v.videoWidth & ~1, h = v.videoHeight & ~1;
  if (!w || !h || !ws || ws.readyState !== 1) return;
  if (!enc || w !== encW || h !== encH) configure(w, h);
  if (enc.encodeQueueSize > 2) return;
  if (ws.bufferedAmount > 1_000_000) { forceKey = true; return; } // resume with a keyframe once it drains
  if (canvas.width !== w || canvas.height !== h) { canvas.width = w; canvas.height = h; }
  ctx.drawImage(v, 0, 0, w, h);
  const frame = new VideoFrame(canvas, { timestamp: Math.round(performance.now() * 1000) });
  const key = forceKey || performance.now() - lastKeyAt > KEY_EVERY_MS;
  if (key) { forceKey = false; lastKeyAt = performance.now(); }
  enc.encode(frame, { keyFrame: key });
  frame.close();
}

// The encoder gives length-prefixed NAL units plus the SPS/PPS in an avcC record; the computer's decoder
// reads a plain Annex B stream, with the SPS/PPS before each keyframe.
function onChunk(chunk, meta) {
  if (meta && meta.decoderConfig && meta.decoderConfig.description) parseAvcC(meta.decoderConfig.description);
  const data = new Uint8Array(chunk.byteLength);
  chunk.copyTo(data);
  const out = toAnnexB(data, chunk.type === 'key' ? paramSets : null);
  if (ws && ws.readyState === 1) { ws.send(out); sentBytes += out.byteLength; }
}

function parseAvcC(desc) {
  const b = desc instanceof ArrayBuffer ? new Uint8Array(desc) : new Uint8Array(desc.buffer, desc.byteOffset, desc.byteLength);
  lenSize = (b[4] & 3) + 1;
  const sets = [];
  let p = 5;
  for (let group = 0; group < 2; group++) { // SPS, then PPS
    let n = b[p++];
    if (group === 0) n &= 0x1f;
    for (let i = 0; i < n; i++) {
      const l = (b[p] << 8) | b[p + 1];
      p += 2;
      sets.push(b.slice(p, p + l));
      p += l;
    }
  }
  paramSets = sets;
}

const START = new Uint8Array([0, 0, 0, 1]);
function toAnnexB(data, prefix) {
  if (data[0] === 0 && data[1] === 0 && (data[2] === 1 || (data[2] === 0 && data[3] === 1))) return data; // already Annex B
  const parts = [];
  if (prefix) for (const nal of prefix) parts.push(START, nal);
  let p = 0;
  while (p + lenSize <= data.length) {
    let l = 0;
    for (let i = 0; i < lenSize; i++) l = l * 256 + data[p + i];
    p += lenSize;
    parts.push(START, data.subarray(p, p + l));
    p += l;
  }
  const out = new Uint8Array(parts.reduce((n, x) => n + x.length, 0));
  let o = 0;
  for (const x of parts) { out.set(x, o); o += x.length; }
  return out;
}

setInterval(() => { rate = sentBytes * 8; sentBytes = 0; if (streaming) render(); }, 1000);

// --- start / stop -------------------------------------------------------------------------------------

function announce() {
  forceKey = true;
  send({ type: 'stream', codec, width: ui.preview.videoWidth, height: ui.preview.videoHeight });
}

async function start() {
  if (streaming || starting) return;
  if (!('VideoEncoder' in window) || !('requestVideoFrameCallback' in HTMLVideoElement.prototype)) {
    error = 'This needs iOS 16.4 or newer.';
    render();
    return;
  }
  starting = true; error = ''; render();
  try {
    codec = codec || await pickCodec();
    stream = await camera();
    ui.preview.srcObject = stream;
    await ui.preview.play().catch(() => {});
    canvas = document.createElement('canvas');
    ctx = canvas.getContext('2d', { alpha: false });
    streaming = true;
    announce();
    pump();
    keepAwake();
  } catch (e) {
    fail(e);
  } finally {
    starting = false;
    render();
  }
}

function stop(tellServer) {
  if (tellServer) send({ type: 'stop' });
  streaming = false;
  if (enc) { try { enc.close(); } catch {} enc = null; }
  encW = encH = 0;
  if (stream) { stream.getTracks().forEach((t) => t.stop()); stream = null; }
  ui.preview.srcObject = null;
  ui.blackout.classList.remove('on');
  if (wakeLock) { wakeLock.release().catch(() => {}); wakeLock = null; }
  render();
}

function fail(e) {
  console.error(e);
  error = e && e.name === 'NotAllowedError'
    ? 'Camera access was blocked. Tap Start camera (and allow the camera).'
    : `Stopped: ${e && e.message ? e.message : e}`;
  stop(true);
}

async function flip() {
  facing = facing === 'user' ? 'environment' : 'user';
  try { localStorage.setItem('facing', facing); } catch {}
  if (!streaming) return;
  const next = await camera();
  const old = stream;
  stream = next;
  ui.preview.srcObject = stream;
  await ui.preview.play().catch(() => {});
  old.getTracks().forEach((t) => t.stop());
  forceKey = true;
}

async function keepAwake() {
  if (!('wakeLock' in navigator) || wakeLock || document.visibilityState !== 'visible') return;
  try {
    wakeLock = await navigator.wakeLock.request('screen');
    wakeLock.addEventListener('release', () => { wakeLock = null; });
  } catch {}
}

// iOS stops the camera when the app goes to the background; coming back, pick up where we were.
document.addEventListener('visibilitychange', () => {
  if (document.visibilityState !== 'visible') return;
  if (!ws) connect();
  const dead = stream && stream.getVideoTracks().every((t) => t.readyState === 'ended');
  if (dead) { stop(true); if (server.wanted && !userStopped) start(); }
  if (streaming) { keepAwake(); ui.preview.play().catch(() => {}); }
});

// --- notifications ------------------------------------------------------------------------------------

async function setupPush(ask) {
  if (!('serviceWorker' in navigator)) return;
  const reg = await navigator.serviceWorker.register('/sw.js');
  if (!standalone || !('PushManager' in window)) return;
  if (Notification.permission !== 'granted') {
    if (!ask) return;
    if (await Notification.requestPermission() !== 'granted') return;
  }
  await navigator.serviceWorker.ready;
  let sub = await reg.pushManager.getSubscription();
  if (!sub) {
    const { vapidPublicKey } = await (await fetch('/api/config')).json();
    sub = await reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: b64url(vapidPublicKey) });
  }
  await fetch('/api/subscribe', { method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(sub) });
}

function b64url(s) {
  const b = atob((s + '='.repeat((4 - (s.length % 4)) % 4)).replace(/-/g, '+').replace(/_/g, '/'));
  return Uint8Array.from(b, (c) => c.charCodeAt(0));
}

navigator.serviceWorker && navigator.serviceWorker.addEventListener('message', (e) => {
  if (e.data && e.data.type === 'start') { userStopped = false; if (server.wanted) start(); }
});

// --- UI -----------------------------------------------------------------------------------------------

function render() {
  const live = streaming && connected;
  ui.dot.className = live ? 'live' : server.wanted ? 'wanted' : '';
  ui.status.textContent =
    !connected ? "Can't reach the computer. Is Tailscale on?"
    : error ? error
    : server.device === false ? "The computer's iPhone Cam device isn't ready yet."
    : starting ? 'Starting the camera…'
    : live ? `Streaming ${encW}×${encH} · ${(rate / 1e6).toFixed(1)} Mbps. Keep this app open.`
    : server.wanted ? 'An app on the computer wants the camera.'
    : 'Idle. The computer will notify you when an app opens iPhone Cam.';
  ui.start.hidden = streaming;
  ui.stop.hidden = !streaming;
  ui.dark.hidden = !live;
  ui.install.hidden = standalone;
  const canPush = standalone && 'PushManager' in window;
  ui.notifyCard.hidden = !canPush || (server.push && Notification.permission === 'granted');
  ui.test.hidden = !server.push;
}

ui.start.onclick = () => { userStopped = false; error = ''; start(); };
ui.stop.onclick = () => { userStopped = true; stop(true); };
ui.flip.onclick = () => flip().catch(fail);
ui.dark.onclick = () => ui.blackout.classList.add('on');
ui.blackout.onclick = () => ui.blackout.classList.remove('on');
ui.notify.onclick = () => setupPush(true).then(render).catch((e) => { error = `Notifications: ${e.message}`; render(); });
ui.test.onclick = () => fetch('/api/test-push', { method: 'POST' });

connect();
setupPush(false).catch(() => {});
render();
