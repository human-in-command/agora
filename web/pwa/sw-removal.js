// Removal of the old Agora service worker. The SW used to live at /v2/ui/sw.js (scope
// /v2/ui/); the interface is now at the root, with its SW at /sw.js (scope /). The browser
// re-reads the script of the old one to update it: it receives this one, which empties the
// old cache (agora-shell-*) and unregisters itself. The new SW stores its shell under
// another prefix (agora-racine-*): nothing here touches it.
self.addEventListener('install', () => self.skipWaiting());

self.addEventListener('activate', (event) => {
  event.waitUntil((async () => {
    for (const key of await caches.keys())
      if (key.startsWith('agora-shell')) await caches.delete(key);
    await self.registration.unregister();
  })());
});
