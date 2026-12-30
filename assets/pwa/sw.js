/* anneal PWA service worker: cache-first for the app shell only.
 * The WebSocket and everything on the wire never passes through here.
 * Bump VERSION on every deploy so clients pick up new shells.
 */
"use strict";

const VERSION = "anneal-pwa-v1";

/* Files cached on install, relative to the service worker's own location
 * (the PWA is served under /app/). */
const SHELL = [
  "./",
  "index.html",
  "app.js",
  "style.css",
  "manifest.webmanifest",
  "icon.svg",
];

/* The same set as plain paths relative to the /app/ base, used by the
 * fetch filter below. "" is the directory index. */
const SHELL_REL = new Set(SHELL.map((s) => s.replace(/^\.\//, "")));

self.addEventListener("install", (ev) => {
  ev.waitUntil(
    caches.open(VERSION).then((c) => c.addAll(SHELL)).then(() => self.skipWaiting())
  );
});

self.addEventListener("activate", (ev) => {
  ev.waitUntil(
    caches.keys()
      .then((keys) => Promise.all(keys.filter((k) => k !== VERSION).map((k) => caches.delete(k))))
      .then(() => self.clients.claim())
  );
});

self.addEventListener("fetch", (ev) => {
  const req = ev.request;
  if (req.method !== "GET") return;
  const url = new URL(req.url);
  if (url.origin !== location.origin) return;
  // Only the app shell under this worker's base path is cached; the
  // protocol endpoints (/ws, /healthz) and anything else go to the network.
  const base = new URL("./", location).pathname;      // ".../app/"
  if (!url.pathname.startsWith(base)) return;
  const rel = url.pathname.slice(base.length);        // "", "app.js", ...
  if (!SHELL_REL.has(rel)) return;
  ev.respondWith(
    caches.match(req, { ignoreSearch: true }).then(
      (hit) =>
        hit ||
        fetch(req).then((res) => {
          const copy = res.clone();
          caches.open(VERSION).then((c) => c.put(req, copy));
          return res;
        })
    )
  );
});