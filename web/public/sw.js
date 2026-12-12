// The Console's service worker: shows the Console's notifications and opens their screen. It has no
// fetch handler and caches nothing, so the page is always the Host's own.
self.addEventListener('install', () => self.skipWaiting());
self.addEventListener('activate', (e) => e.waitUntil(self.clients.claim()));

self.addEventListener('push', (e) => {
  let m = {};
  try { m = e.data.json(); } catch { /* still shown: Chrome requires a notification for every push */ }
  e.waitUntil(self.registration.showNotification(m.title || 'Console', {
    body: m.body || '',
    icon: '/icons/icon-any-192.png',
    // A newer notification with the same tag replaces the older one, and sounds again.
    tag: m.tag || undefined,
    renotify: !!m.tag,
    data: { url: m.url || '/' },
  }));
});

self.addEventListener('notificationclick', (e) => {
  e.notification.close();
  const url = e.notification.data?.url || '/';
  e.waitUntil((async () => {
    const [page] = await self.clients.matchAll({ type: 'window', includeUncontrolled: true });
    if (!page) return self.clients.openWindow(url);
    page.postMessage({ open: url });
    return page.focus();
  })());
});
