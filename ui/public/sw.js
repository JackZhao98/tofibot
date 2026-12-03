// Tofi service worker: the Web Push outlet (contracts/notifications-delivery.md section 9).
// The server decides what is shown; a push carries one delivery item. This worker keeps only what the device knows:
// whether a focused tab already shows the conversation, how to word the item, and where a click goes.
/* global self, clients, caches */

const STRINGS_URL = "/__tofi-push-strings";
const MAX_AGE_MS = 10 * 60_000;
const views = new Map(); // client id -> conversation in view

self.addEventListener("install", () => self.skipWaiting());
self.addEventListener("activate", (event) => event.waitUntil(self.clients.claim()));

self.addEventListener("message", (event) => {
  const data = event.data || {};
  if (data.type === "view" && event.source) views.set(event.source.id, data.conversationId || null);
  if (data.type === "strings" && data.strings) {
    event.waitUntil(caches.open("tofi-push").then((cache) => cache.put(STRINGS_URL, new Response(JSON.stringify(data.strings), { headers: { "content-type": "application/json" } }))));
  }
});

async function strings() {
  try {
    const cache = await caches.open("tofi-push");
    const hit = await cache.match(STRINGS_URL);
    if (hit) return await hit.json();
  } catch { /* fall through */ }
  return {};
}

function word(item, s) {
  const title = item.title || "Tofi";
  const say = (key, fallback) => s[key] || fallback;
  if (item.kind === "needs_you") return { title, body: say("needs_you", "Waiting for your answer") };
  if (item.kind === "run_failed") return { title, body: `${say("outcome_failed", "Failed")} · ${say("failed_body", "The task stopped")}` };
  if (item.kind === "spend_alert") return { title, body: item.detail === "spend_cap" ? say("spend_cap", "The monthly limit is reached") : say("spend_warning", "80% of the monthly limit") };
  if (item.kind === "admin_alert") return { title: say("admin_title", "Tofi"), body: say("admin_body", "A server check needs attention") };
  const from = item.bot_name && item.bot_name !== item.title ? `${item.bot_name}: ` : "";
  const text = item.preview || say("new_message", "New message");
  if (item.outcome === "done") return { title, body: `${say("outcome_done", "Done")} · ${from}${text}` };
  if (item.count > 1) return { title, body: `${(s.new_messages || "{n} new messages").replace("{n}", String(item.count))} · ${from}${text}` };
  return { title, body: `${from}${text}` };
}

async function handlePush(item) {
  const age = Date.now() - Date.parse(item.created_at);
  const windows = await self.clients.matchAll({ type: "window", includeUncontrolled: true });
  // Skip only when a focused, visible tab confirms it shows this conversation.
  const watching = item.conversation_id && windows.some((c) => c.focused && c.visibilityState === "visible" && views.get(c.id) === item.conversation_id);
  const fresh = !(Number.isFinite(age) && age > MAX_AGE_MS);
  if (watching || !fresh) {
    // iOS revokes a subscription whose pushes show nothing; a stale item still gets a silent banner there.
    if (!/iPhone|iPad/.test(self.navigator.userAgent || "")) return;
  }
  const { title, body } = word(item, await strings());
  const tag = item.conversation_id ? `tofi-${item.conversation_id}` : `tofi-${item.kind}-${item.detail}`;
  await self.registration.showNotification(title, { body, tag, renotify: !item.quiet, silent: Boolean(item.quiet), icon: "/pwa/icon-192.png", badge: "/pwa/icon-192.png", data: { item } });
}

self.addEventListener("push", (event) => {
  let item;
  try { item = event.data ? event.data.json() : null; } catch { item = null; }
  if (!item || typeof item.kind !== "string") return;
  event.waitUntil(handlePush(item));
});

self.addEventListener("notificationclick", (event) => {
  event.notification.close();
  const item = (event.notification.data && event.notification.data.item) || {};
  event.waitUntil((async () => {
    const windows = await self.clients.matchAll({ type: "window", includeUncontrolled: true });
    const target = windows[0];
    if (target) {
      await target.focus();
      target.postMessage({ type: "tofi-push-open", item });
      return;
    }
    const query = item.conversation_id ? `?notify_conversation=${encodeURIComponent(item.conversation_id)}` : item.kind === "spend_alert" ? "?notify_kind=spend_alert" : "";
    await self.clients.openWindow(`/${query}`);
  })());
});
