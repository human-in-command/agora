// Registration of the Agora service worker. A separate script because the page's CSP allows
// no inline script (script-src 'self'). Silent on failure: the SW is a convenience
// (installation, offline), not a feature, and the interface works without it.
// The SW is at /sw.js, scope /. The old one, registered on /v2/ui/, is unregistered here
// (and removes itself at its next update: /v2/ui/sw.js now serves its removal).
if ('serviceWorker' in navigator) {
  addEventListener('load', () => {
    navigator.serviceWorker.getRegistrations().then((regs) => {
      for (const r of regs) if (new URL(r.scope).pathname !== '/') r.unregister();
    }).catch(() => {});
    navigator.serviceWorker.register('/sw.js', { scope: '/' }).catch(() => {});
  });
}
