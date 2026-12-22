// Mindon's service worker: shows push notifications. It caches nothing.
self.addEventListener("install", () => self.skipWaiting());
self.addEventListener("activate", (e) => e.waitUntil(self.clients.claim()));

self.addEventListener("push", (e) => {
  let m = {};
  try {
    m = e.data ? e.data.json() : {};
  } catch {
    // shown as a plain notification below
  }
  e.waitUntil(
    self.registration.showNotification(m.title || "Mindon", {
      body: m.body || "",
      icon: "/icon-192.png",
      // A later message about the same incident replaces the first.
      ...(m.tag ? { tag: m.tag, renotify: true } : {}),
      data: { url: m.url || "/" },
    }),
  );
});

self.addEventListener("notificationclick", (e) => {
  e.notification.close();
  const url = new URL(e.notification.data?.url || "/", self.location.origin);
  e.waitUntil(
    (async () => {
      if (url.origin === self.location.origin) {
        for (const c of await self.clients.matchAll({ type: "window", includeUncontrolled: true })) {
          try {
            await c.focus();
            await c.navigate(url.href);
            return;
          } catch {
            // that tab can't be steered: open a new one
          }
        }
      }
      await self.clients.openWindow(url.href);
    })(),
  );
});
