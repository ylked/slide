// Keeps the app itself available offline. Departures always come from the network:
// an old departure time is worse than none.
const CACHE = 'slide-__VERSION__';
const FILES = ['/', '/style.css', '/app.js', '/i18n.js', '/demo.js', '/shared.js', '/map.js', '/manifest.webmanifest', '/icons/icon.svg', '/modes/train.svg', '/modes/tram.svg', '/modes/bus.svg', '/modes/metro.svg', '/modes/boat.svg', '/modes/cable.svg', '/icons/touch.png'];

self.addEventListener('install', e => {
  e.waitUntil(caches.open(CACHE).then(c => c.addAll(FILES.map(f => new Request(f, { cache: 'reload' })))).then(() => self.skipWaiting()));
});
self.addEventListener('activate', e => {
  e.waitUntil(caches.keys().then(ks => Promise.all(ks.filter(k => k !== CACHE).map(k => caches.delete(k)))).then(() => self.clients.claim()));
});
self.addEventListener('fetch', e => {
  const url = new URL(e.request.url);
  if (e.request.method !== 'GET' || url.origin !== location.origin || url.pathname.startsWith('/api/') || url.pathname.startsWith('/auth/')) return;
  e.respondWith(caches.open(CACHE).then(c => c.match(url.pathname)).then(async hit => {
    if (hit) return hit;
    const res = await fetch(e.request);
    // Line logos are kept as they are seen, there are too many to load up front.
    // Maps are drawn by a large library, which only those who open one need.
    if (res.ok && (url.pathname.startsWith('/logos/') || url.pathname.startsWith('/maplibre'))) (await caches.open(CACHE)).put(url.pathname, res.clone());
    return res;
  }));
});

self.addEventListener('push', e => {
  const n = e.data?.json() ?? {};
  e.waitUntil(self.registration.showNotification(n.title ?? 'Slide', { body: n.body, tag: n.tag, icon: '/icons/192.png', data: { url: n.url ?? '/' } }));
});
self.addEventListener('notificationclick', e => {
  e.notification.close();
  const { url } = e.notification.data;
  e.waitUntil(self.clients.matchAll({ type: 'window', includeUncontrolled: true }).then(async list => {
    if (!list.length) return self.clients.openWindow(url);
    const page = await list[0].focus();
    page.postMessage({ go: url });
  }));
});
