/**
 * Web Push on this device (contracts/notifications-delivery.md section 9): the service worker in public/sw.js shows
 * what the server pushes, so notifications arrive with every tab closed. The poll outlet (attentionNotifier.ts) stays
 * for devices without push; while this device holds a subscription it shows nothing, so an item is never shown twice.
 * Outlet order: the Mac app bridge, else push on this device, else the poll outlet.
 */
import { useSyncExternalStore } from "react";
import { request } from "./api";
import { setPushActive } from "./pushState";

export type PushState =
  | "checking"
  | "on"
  | "off"
  | "unsupported"        // no service worker or PushManager (an iPhone outside the home screen, an old browser)
  | "insecure"           // the page is not a secure context, or the certificate is not trusted (self-signed)
  | "denied"             // the person blocked notifications for this site
  | "desktop";           // the Mac app notifies from its main process

export type PushDevice = { id: string; label: string; content: boolean; created_at: string; last_ok_at?: string };

let state: PushState = "checking";
let endpoint = "";
const listeners = new Set<() => void>();
function set(next: PushState) { setPushActive(next === "on"); if (state !== next) { state = next; listeners.forEach(listener => listener()); } }

export function usePushState(): PushState {
  return useSyncExternalStore(listener => { listeners.add(listener); return () => { listeners.delete(listener); }; }, () => state, () => "checking");
}

export function pushEndpoint(): string { return endpoint; }

function base64ToBytes(value: string): Uint8Array<ArrayBuffer> {
  const padded = (value + "=".repeat((4 - value.length % 4) % 4)).replace(/-/g, "+").replace(/_/g, "/");
  const raw = atob(padded);
  const out = new Uint8Array(new ArrayBuffer(raw.length));
  for (let i = 0; i < raw.length; i++) out[i] = raw.charCodeAt(i);
  return out;
}

function supported(): boolean {
  return typeof window !== "undefined" && "serviceWorker" in navigator && "PushManager" in window && "Notification" in window;
}

async function registration(): Promise<ServiceWorkerRegistration> {
  return navigator.serviceWorker.register("/sw.js", { scope: "/" });
}

function deviceLabel(): string {
  const ua = navigator.userAgent;
  const os = /iPhone/.test(ua) ? "iPhone" : /iPad/.test(ua) ? "iPad" : /Android/.test(ua) ? "Android" : /Mac OS X/.test(ua) ? "Mac" : /Windows/.test(ua) ? "Windows" : /Linux/.test(ua) ? "Linux" : "";
  const browser = /Edg\//.test(ua) ? "Edge" : /Firefox\//.test(ua) ? "Firefox" : /Chrome\//.test(ua) ? "Chrome" : /Safari\//.test(ua) ? "Safari" : "";
  return [browser, os].filter(Boolean).join(" · ");
}

/** Read this device's state without asking for anything. */
export async function checkPush(): Promise<void> {
  if (window.tofiDesktop?.notifications) { set("desktop"); return; }
  // An http page has no PushManager at all: name the certificate, not the browser.
  if (!window.isSecureContext) { set("insecure"); return; }
  if (!supported()) { set("unsupported"); return; }
  if (Notification.permission === "denied") { set("denied"); return; }
  try {
    const reg = await navigator.serviceWorker.getRegistration("/");
    const sub = reg ? await reg.pushManager.getSubscription() : null;
    endpoint = sub?.endpoint ?? "";
    set(sub && Notification.permission === "granted" ? "on" : "off");
  } catch {
    set("off");
  }
}

/** Turn push on for this device. Must run from a tap (iOS asks only then). */
export async function enablePush(): Promise<PushState> {
  if (!window.isSecureContext) { set("insecure"); return state; }
  if (!supported()) { set("unsupported"); return state; }
  const permission = Notification.permission === "default" ? await Notification.requestPermission() : Notification.permission;
  if (permission !== "granted") { set(permission === "denied" ? "denied" : "off"); return state; }
  let reg: ServiceWorkerRegistration;
  try {
    reg = await registration();
  } catch {
    // Chrome refuses a worker from a certificate it does not trust, even after the person clicked through the warning.
    set("insecure");
    return state;
  }
  await navigator.serviceWorker.ready;
  const { public_key } = await request<{ public_key: string }>("/api/push/key");
  const old = await reg.pushManager.getSubscription();
  const sub = old ?? await reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: base64ToBytes(public_key) });
  const json = sub.toJSON();
  await request("/api/push/subscriptions", { method: "POST", body: JSON.stringify({ endpoint: json.endpoint, keys: json.keys, label: deviceLabel(), content: true }) });
  endpoint = sub.endpoint;
  set("on");
  return state;
}

/** Turn push off for this device; also called before sign-out so the next person on this browser gets nothing. */
export async function disablePush(): Promise<void> {
  if (!supported()) return;
  try {
    const reg = await navigator.serviceWorker.getRegistration("/");
    const sub = reg ? await reg.pushManager.getSubscription() : null;
    if (sub) {
      await request(`/api/push/subscriptions?endpoint=${encodeURIComponent(sub.endpoint)}`, { method: "DELETE" }).catch(() => undefined);
      await sub.unsubscribe();
    }
  } finally {
    endpoint = "";
    if (state === "on") set("off");
  }
}

export async function listPushDevices(): Promise<PushDevice[]> {
  return (await request<{ subscriptions: PushDevice[] }>("/api/push/subscriptions")).subscriptions;
}

export async function removePushDevice(id: string): Promise<void> {
  await request(`/api/push/subscriptions/${encodeURIComponent(id)}`, { method: "DELETE" });
}

export async function setPushDeviceContent(id: string, content: boolean): Promise<void> {
  await request(`/api/push/subscriptions/${encodeURIComponent(id)}`, { method: "PATCH", body: JSON.stringify({ content }) });
}

/** Tell the worker which conversation this tab shows and hand it the fixed sentences in the account language. */
export function reportPushView(conversationId: string | null): void {
  if (!supported()) return;
  navigator.serviceWorker.controller?.postMessage({ type: "view", conversationId });
}

export function sendPushStrings(strings: Record<string, string>): void {
  if (!supported()) return;
  void navigator.serviceWorker.getRegistration("/").then(reg => reg?.active?.postMessage({ type: "strings", strings })).catch(() => undefined);
}

/** A click on a pushed notification while a tab is open arrives here. */
export function onPushOpen(handler: (item: { kind: string; conversation_id?: string }) => void): () => void {
  if (!supported()) return () => {};
  const listener = (event: MessageEvent) => { if (event.data?.type === "tofi-push-open") handler(event.data.item ?? {}); };
  navigator.serviceWorker.addEventListener("message", listener);
  return () => navigator.serviceWorker.removeEventListener("message", listener);
}
