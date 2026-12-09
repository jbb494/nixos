// Service worker: shows the computer's camera requests as notifications, and opens (or brings forward) the
// app when one is tapped. iOS requires every push to show a notification.
self.addEventListener('install', () => self.skipWaiting());
self.addEventListener('activate', (e) => e.waitUntil(self.clients.claim()));

self.addEventListener('push', (e) => {
  let d = {};
  try { d = e.data.json(); } catch {}
  e.waitUntil(self.registration.showNotification(d.title || 'Camera needed', {
    body: d.body || 'Tap to use your iPhone as the camera.',
    tag: 'phonecam',
    renotify: true,
    data: { url: d.url || '/?start=1' },
  }));
});

self.addEventListener('notificationclick', (e) => {
  e.notification.close();
  const url = (e.notification.data && e.notification.data.url) || '/?start=1';
  e.waitUntil((async () => {
    const wins = await self.clients.matchAll({ type: 'window', includeUncontrolled: true });
    for (const w of wins) {
      await w.focus();
      w.postMessage({ type: 'start' });
      return;
    }
    await self.clients.openWindow(url);
  })());
});
