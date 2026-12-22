// Web push for this browser. The subscription lives in the browser; the
// server keeps a copy so it can send reminders to it.
import { post } from "@/lib/api";
import { fromBase64url } from "@/lib/base64url";

export function pushSupported(): boolean {
  return "serviceWorker" in navigator && "PushManager" in window && "Notification" in window;
}

/** iPhone and iPad only offer push to apps added to the Home Screen. */
export function needsHomeScreen(): boolean {
  const ios = /iPhone|iPad|iPod/.test(navigator.userAgent) || (navigator.platform === "MacIntel" && navigator.maxTouchPoints > 1);
  return ios && !window.matchMedia("(display-mode: standalone)").matches;
}

export async function browserSubscription(): Promise<PushSubscription | null> {
  if (!pushSupported()) return null;
  const reg = await navigator.serviceWorker.getRegistration();
  return (await reg?.pushManager.getSubscription()) ?? null;
}

/** Ask permission, subscribe this browser and register it with the server. Call from a click. */
export async function enablePush(publicKey: string): Promise<void> {
  if ((await Notification.requestPermission()) !== "granted") {
    throw new Error("Notifications are blocked for this app. Allow them in your browser or phone settings, then try again.");
  }
  const reg = await navigator.serviceWorker.getRegistration();
  if (!reg) throw new Error("The app isn't ready for notifications yet. Reload the page and try again.");
  await navigator.serviceWorker.ready;
  const options = { userVisibleOnly: true, applicationServerKey: fromBase64url(publicKey) };
  let sub: PushSubscription;
  try {
    sub = await reg.pushManager.subscribe(options);
  } catch {
    // A subscription made with an older server key (after a restore) must go first.
    await (await reg.pushManager.getSubscription())?.unsubscribe();
    sub = await reg.pushManager.subscribe(options);
  }
  await post("api/account/push/subscriptions", sub.toJSON());
}

/** Tie this browser's subscription to the current session. Never turns notifications on. */
export async function confirmPush(): Promise<boolean> {
  const sub = await browserSubscription();
  if (!sub) return false;
  const r = await post<{ registered: boolean }>("api/account/push/confirm", { endpoint: sub.endpoint });
  return r.registered;
}
