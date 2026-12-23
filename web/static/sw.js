'use strict';

function field(alert, name, fallback) {
  const value = alert && alert[name];
  return typeof value === 'string' && value ? value : fallback;
}

// iOS counts a push without a shown notification as silent and revokes the subscription after a few.
self.addEventListener('push', (event) => {
  let alert = null;
  try {
    alert = event.data.json();
  } catch {}
  event.waitUntil(self.registration.showNotification(field(alert, 'title', 'Ask board'), {
    body: field(alert, 'body', ''),
    data: { url: field(alert, 'url', '/') },
  }));
});

// Without claim, the page that turned alerts on is not controlled, and navigate() on it rejects.
self.addEventListener('activate', (event) => event.waitUntil(self.clients.claim()));

self.addEventListener('notificationclick', (event) => {
  event.waitUntil((async () => {
    event.notification.close();
    const url = new URL(field(event.notification.data, 'url', '/'), self.location.origin).href;
    const [client] = await self.clients.matchAll({ type: 'window', includeUncontrolled: true });
    if (client) {
      await client.focus();
      await client.navigate(url);
    } else {
      await self.clients.openWindow(url);
    }
  })());
});
