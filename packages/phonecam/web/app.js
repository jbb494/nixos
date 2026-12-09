// iPhone Cam: streams this phone's camera to the computer over WebRTC when an app there opens the camera.
'use strict';

const $ = (s) => document.querySelector(s);
const ui = {
  dot: $('#dot'), status: $('#status'), preview: $('#preview'),
  start: $('#start'), stop: $('#stop'), flip: $('#flip'), dark: $('#dark'), test: $('#test'),
  install: $('#install'), notifyCard: $('#notify-card'), notify: $('#notify'), blackout: $('#blackout'),
};

const standalone = navigator.standalone === true || matchMedia('(display-mode: standalone)').matches;
let ws = null, pc = null, stream = null, wakeLock = null;
let server = { wanted: false, streaming: false, push: false };
let connected = false, starting = false, userStopped = false, error = '';
let facing = 'environment';
try { facing = localStorage.getItem('facing') || facing; } catch {}

// --- signalling ---------------------------------------------------------------------------------------

function connect() {
  ws = new WebSocket(`${location.protocol === 'https:' ? 'wss' : 'ws'}://${location.host}/ws`);
  ws.onopen = () => { connected = true; render(); };
  ws.onclose = () => { connected = false; ws = null; render(); setTimeout(connect, 1500); };
  ws.onmessage = (e) => handle(JSON.parse(e.data));
}

function send(msg) { if (ws && ws.readyState === 1) ws.send(JSON.stringify(msg)); }

function handle(msg) {
  switch (msg.type) {
    case 'state':
      server = msg;
      if (server.wanted && !pc && !userStopped) start();
      break;
    case 'start':
      userStopped = false;
      start();
      break;
    case 'stop':
      stop(false);
      break;
    case 'answer':
      if (pc) pc.setRemoteDescription({ type: 'answer', sdp: msg.sdp }).then(raiseBitrate).catch(fail);
      break;
    case 'error':
      fail(new Error(msg.message));
      break;
  }
  render();
}

// --- camera and stream --------------------------------------------------------------------------------

function camera() {
  return navigator.mediaDevices.getUserMedia({
    audio: false,
    video: { facingMode: { ideal: facing }, width: { ideal: 1920 }, height: { ideal: 1080 }, frameRate: { ideal: 30 } },
  });
}

async function start() {
  if (pc || starting) return;
  starting = true; error = ''; render();
  try {
    stream = await camera();
    ui.preview.srcObject = stream;
    pc = new RTCPeerConnection();
    pc.addTransceiver(stream.getVideoTracks()[0], { direction: 'sendonly', streams: [stream] });
    pc.onconnectionstatechange = () => {
      render();
      if (pc && pc.connectionState === 'failed') {
        stop(true);
        if (server.wanted) setTimeout(start, 1000);
      }
    };
    await pc.setLocalDescription(await pc.createOffer());
    await iceGathered(pc, 1500);
    send({ type: 'offer', sdp: pc.localDescription.sdp });
    keepAwake();
  } catch (e) {
    fail(e);
  } finally {
    starting = false;
    render();
  }
}

// The phone answers by itself; the computer learns its address from the connectivity checks. Waiting a
// moment for gathering just gives it a few more candidates to try.
function iceGathered(pc, ms) {
  if (pc.iceGatheringState === 'complete') return Promise.resolve();
  return new Promise((done) => {
    const t = setTimeout(done, ms);
    pc.addEventListener('icegatheringstatechange', () => {
      if (pc.iceGatheringState === 'complete') { clearTimeout(t); done(); }
    });
  });
}

// Let the phone go well above WebRTC's default cap: it's a local (tailnet) link.
async function raiseBitrate() {
  const sender = pc && pc.getSenders()[0];
  if (!sender) return;
  const p = sender.getParameters();
  if (!p.encodings || !p.encodings.length) p.encodings = [{}];
  p.encodings[0].maxBitrate = 8_000_000;
  p.encodings[0].maxFramerate = 30;
  try { await sender.setParameters(p); } catch {}
}

function stop(tellServer) {
  if (tellServer) send({ type: 'stop' });
  if (pc) { pc.onconnectionstatechange = null; pc.close(); pc = null; }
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
    : `Could not start: ${e && e.message ? e.message : e}`;
  stop(true);
}

async function flip() {
  facing = facing === 'user' ? 'environment' : 'user';
  try { localStorage.setItem('facing', facing); } catch {}
  if (!pc) return;
  const next = await camera();
  const sender = pc.getSenders()[0];
  await sender.replaceTrack(next.getVideoTracks()[0]);
  stream.getTracks().forEach((t) => t.stop());
  stream = next;
  ui.preview.srcObject = stream;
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
  if (pc) keepAwake();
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
  const live = pc && pc.connectionState === 'connected';
  ui.dot.className = live ? 'live' : server.wanted ? 'wanted' : '';
  ui.status.textContent =
    !connected ? "Can't reach the computer. Is Tailscale on?"
    : server.device === false ? "The computer's iPhone Cam device isn't ready yet."
    : error ? error
    : starting ? 'Starting the camera…'
    : live ? 'Streaming to the computer. Keep this app open.'
    : pc ? 'Connecting…'
    : server.wanted ? 'An app on the computer wants the camera.'
    : 'Idle. The computer will notify you when an app opens iPhone Cam.';
  ui.start.hidden = !!pc;
  ui.stop.hidden = !pc;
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
