// Drivestead service worker: caches the app shell so the PWA opens instantly,
// installs on phones, and can show documents saved for offline use when
// there's no signal. API responses are never cached here (they're private
// and must be fresh); the network is always tried first for navigations.
// Documents saved for offline use live in a separate cache that the app
// itself manages and wipes (see src/lib/offlineDocs.ts).
const CACHE = "vet-shell-v6";
const SHELL = ["./", "manifest.webmanifest", "icons/icon.svg", "icons/favicon.svg", "icons/icon-192.png"];
const KEEP = new Set([CACHE, "vet-docs-v1"]);

// The build's entry script and stylesheet, read from index.html, so the
// shell works offline even before the first full online visit has cached
// them. index.html is the same for every user (no data in it).
async function precache() {
  const c = await caches.open(CACHE);
  await c.addAll(SHELL);
  const res = await c.match("./");
  if (!res) return;
  const html = await res.text();
  const assets = [...html.matchAll(/(?:src|href)="(?:\.\/|\/)?((?:[^"]*\/)?assets\/[^"]+)"/g)].map((m) => m[1]);
  if (assets.length) await c.addAll(assets).catch(() => { /* best effort */ });
  // The stylesheet names the fonts, which the page only asks for once it has text to show.
  for (const css of assets.filter((a) => a.endsWith(".css"))) {
    const sheet = await c.match(css);
    const fonts = sheet ? [...(await sheet.text()).matchAll(/url\(["']?(?:\.\/)?([^"')]+\.woff2)["']?\)/g)].map((m) => m[1]) : [];
    const dir = css.slice(0, css.lastIndexOf("/") + 1);
    await c.addAll(fonts.map((f) => dir + f)).catch(() => { /* best effort */ });
  }
}

self.addEventListener("install", (event) => {
  event.waitUntil(precache().then(() => self.skipWaiting()));
});

self.addEventListener("activate", (event) => {
  event.waitUntil(
    caches.keys()
      .then((keys) => Promise.all(keys.filter((k) => !KEEP.has(k)).map((k) => caches.delete(k))))
      .then(() => self.clients.claim()),
  );
});

self.addEventListener("fetch", (event) => {
  const req = event.request;
  const url = new URL(req.url);
  if (req.method !== "GET" || url.origin !== self.location.origin) return;
  if (url.pathname.includes("/api/")) return; // never cache API data
  // App sign-in answers with redirects and JSON, not the app shell.
  if (url.pathname.includes("/oauth/") || url.pathname.includes("/.well-known/")) return;
  if (req.mode === "navigate") {
    // Network first. Keep the latest shell for offline starts; every route
    // serves the same index.html.
    event.respondWith(
      fetch(req).then((res) => {
        if (res.ok && (res.headers.get("Content-Type") || "").startsWith("text/html")) {
          const copy = res.clone();
          caches.open(CACHE).then((c) => c.put("./", copy));
        }
        return res;
      }).catch(() => caches.match("./")),
    );
    return;
  }
  if (url.pathname.includes("/assets/")) {
    // Hashed, immutable build assets: cache first.
    event.respondWith(
      caches.match(req).then((hit) => hit || fetch(req).then((res) => {
        if (res.ok) {
          const copy = res.clone();
          caches.open(CACHE).then((c) => c.put(req, copy));
        }
        return res;
      })),
    );
  }
});

// Web push: reminders sent by the server. A notification must be shown for
// every push, or browsers revoke the permission.
self.addEventListener("push", (event) => {
  let msg = {};
  try {
    msg = event.data ? event.data.json() : {};
  } catch { /* show the generic text below */ }
  event.waitUntil(self.registration.showNotification(String(msg.title || "Drivestead"), {
    body: String(msg.body || "Open Drivestead to see what needs attention."),
    icon: "icons/icon-192.png",
    tag: msg.tag ? String(msg.tag) : undefined,
    renotify: !!msg.tag,
    data: { path: String(msg.path || "") },
  }));
});

self.addEventListener("notificationclick", (event) => {
  event.notification.close();
  const scope = self.registration.scope;
  let url = new URL((event.notification.data && event.notification.data.path) || "", scope).href;
  if (!url.startsWith(scope)) url = scope; // never leave the app
  event.waitUntil(
    self.clients.matchAll({ type: "window", includeUncontrolled: true }).then(async (all) => {
      const open = all.find((c) => c.url.startsWith(scope));
      if (!open) return self.clients.openWindow(url);
      await open.focus();
      return open.navigate(url).catch(() => null);
    }),
  );
});
