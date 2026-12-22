// Push notifications for this browser: subscribing, and telling the hub.
import { api } from "./api";
import type { PushDevice, PushStatus } from "./types";

const key = "mindon.pushDevice";

/** Why this browser can't get push, or "" when it can. */
export function pushProblem(w: Window & typeof globalThis = window): "" | "insecure" | "ios" | "unsupported" {
  if (!w.isSecureContext) return "insecure";
  if ("serviceWorker" in w.navigator && "PushManager" in w && "Notification" in w) return "";
  const ua = w.navigator.userAgent;
  // iPadOS calls itself a Mac, but Macs have no touch screen.
  return /iPhone|iPad|iPod/.test(ua) || (/Macintosh/.test(ua) && w.navigator.maxTouchPoints > 1) ? "ios" : "unsupported";
}

/** "Chrome on Android" */
export function deviceName(ua: string): string {
  const browser = /Edg/.test(ua) ? "Edge" : /OPR\//.test(ua) ? "Opera" : /Firefox|FxiOS/.test(ua) ? "Firefox" : /Chrome|CriOS/.test(ua) ? "Chrome" : /Safari/.test(ua) ? "Safari" : "Browser";
  const os = /iPhone/.test(ua) ? "iPhone" : /iPad/.test(ua) ? "iPad" : /Android/.test(ua) ? "Android" : /Windows/.test(ua) ? "Windows" : /CrOS/.test(ua) ? "ChromeOS" : /Mac OS X/.test(ua) ? "Mac" : /Linux/.test(ua) ? "Linux" : "";
  return os ? `${browser} on ${os}` : browser;
}

/** The hub's id for this browser, if it was turned on here. */
export function thisDevice(): number {
  try {
    return Number(localStorage.getItem(key)) || 0;
  } catch {
    return 0;
  }
}

function remember(id: number) {
  try {
    if (id) localStorage.setItem(key, String(id));
    else localStorage.removeItem(key);
  } catch {
    // private mode: the device still works, it just isn't marked as this one
  }
}

export async function turnOnPush(): Promise<PushDevice> {
  if ((await Notification.requestPermission()) !== "granted") {
    throw new Error("Notifications are blocked for this site. Allow them in the browser's site settings, then try again.");
  }
  await navigator.serviceWorker.register("/sw.js");
  const reg = await navigator.serviceWorker.ready;
  const { publicKey } = await api<PushStatus>("/api/push");
  // One made with older keys would be refused.
  await (await reg.pushManager.getSubscription())?.unsubscribe();
  let sub: PushSubscription;
  try {
    sub = await reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: publicKey });
  } catch (e) {
    throw new Error(`This browser could not reach its push service${e instanceof Error && e.message ? `: ${e.message}` : ""}`);
  }
  try {
    const { endpoint, keys } = sub.toJSON();
    const d = await api<PushDevice>("/api/push/devices", { method: "POST", body: { name: deviceName(navigator.userAgent), endpoint, keys } });
    remember(d.id);
    return d;
  } catch (e) {
    await sub.unsubscribe().catch(() => {});
    throw e;
  }
}

export async function turnOffPush(id: number) {
  await api(`/api/push/devices/${id}`, { method: "DELETE" });
  if (id !== thisDevice()) return;
  remember(0);
  const reg = await navigator.serviceWorker?.getRegistration();
  await (await reg?.pushManager.getSubscription())?.unsubscribe();
}
