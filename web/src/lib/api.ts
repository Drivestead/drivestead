// Typed fetch wrapper. Requests are same-origin and resolved against the
// <base href> the server injects, so the app works under a sub-path.
// The CSRF token comes from /api/auth/me and is sent on every unsafe request.

import { setReachable } from "./connection";
import { sentence } from "./messages";

let csrfToken = "";

export function setCsrfToken(t: string) {
  csrfToken = t;
}

export class ApiError extends Error {
  status: number;
  fields: Record<string, string>;
  code: string;
  /** The whole JSON error body, for endpoints that add details (e.g. retry_after_seconds). */
  data: Record<string, unknown>;
  constructor(status: number, message: string, fields: Record<string, string> = {}, code = "", data: Record<string, unknown> = {}) {
    super(message);
    this.status = status;
    this.fields = fields;
    this.code = code;
    this.data = data;
  }
}

// Step-up: some admin actions need the password re-entered within the last
// few minutes. The server answers 403 with code "step_up_required"; a
// registered handler (the admin page's password dialog) resolves true once
// the step-up succeeded, and the request is retried once.
type StepUpHandler = () => Promise<boolean>;
let stepUpHandler: StepUpHandler | null = null;

export function setStepUpHandler(h: StepUpHandler | null) {
  stepUpHandler = h;
}

/** Ask for the password now if the step-up window is closed. Resolves false if the user cancels. */
export async function ensureStepUp(): Promise<boolean> {
  const st = await api<{ active: boolean }>("api/admin/step-up");
  if (st.active) return true;
  return stepUpHandler ? stepUpHandler() : false;
}

export function apiUrl(path: string): string {
  return new URL(path.replace(/^\//, ""), document.baseURI).toString();
}

type Opts = { method?: string; body?: unknown; raw?: BodyInit; contentType?: string; signal?: AbortSignal };

// Remembered devices: when the session has lapsed, a trusted device can
// start a new one. The device token is an HttpOnly cookie scoped to the
// resume endpoint, so JavaScript never sees it; we just ask. Parallel 401s
// share one attempt, and after a refusal we stop asking until the next
// sign-in.
let resuming: Promise<boolean> | null = null;
let resumeRefused = false;

/** Called after a successful sign-in so a later lapse may try resuming again. */
export function resetResume() {
  resumeRefused = false;
}

/**
 * Try to start a new session from this device's remembered token. Resolves
 * true when signed in again and false when the server refuses (the user is
 * signed out). Rejects when there's no answer either way (offline, server
 * error, rate limit), so callers don't treat that as a sign-out: signing out
 * wipes the documents saved for offline use.
 */
export function resumeSession(): Promise<boolean> {
  if (resumeRefused) return Promise.resolve(false);
  resuming ??= (async () => {
    try {
      const res = await fetch(apiUrl("api/auth/device/resume"), {
        method: "POST",
        headers: { Accept: "application/json" },
        credentials: "same-origin",
      });
      if (res.status === 401 || res.status === 403) {
        resumeRefused = true;
        return false;
      }
      if (!res.ok) throw new ApiError(res.status, `Couldn't sign back in (${res.status}). Try again shortly.`);
      const data = (await res.json()) as { csrf_token?: string };
      if (data.csrf_token) setCsrfToken(data.csrf_token);
      return true;
    } finally {
      resuming = null;
    }
  })();
  return resuming;
}

/** Tell the app the session is gone (it returns to the sign-in page). */
function signedOut() {
  window.dispatchEvent(new CustomEvent("vet:unauthorized"));
}

// Signing out must reach the server even after the session has lapsed,
// otherwise the device stays remembered and signs straight back in.
function resumable(path: string) {
  return !path.startsWith("api/auth") || path === "api/auth/logout";
}

export async function api<T>(path: string, opts: Opts = {}): Promise<T> {
  try {
    return await request<T>(path, opts);
  } catch (e) {
    if (e instanceof ApiError && e.code === "step_up_required" && stepUpHandler && (await stepUpHandler())) {
      return request<T>(path, opts);
    }
    if (!(e instanceof ApiError && e.status === 401 && resumable(path))) throw e;
    if (!(await resumeSession())) {
      signedOut();
      throw e;
    }
    try {
      return await request<T>(path, opts);
    } catch (again) {
      if (again instanceof ApiError && again.status === 401) signedOut();
      throw again;
    }
  }
}

/**
 * fetch for a protected file, resuming a lapsed session once. Use it where
 * the JSON wrapper doesn't fit (binary downloads).
 */
export async function fetchFile(path: string): Promise<Response> {
  const go = () => fetch(apiUrl(path), { credentials: "same-origin" });
  let res = await go();
  if (res.status !== 401) return res;
  if (await resumeSession()) res = await go();
  if (res.status === 401) signedOut();
  return res;
}

// Sign-in calls and dry runs store nothing a user could duplicate.
function savesData(path: string) {
  return !path.startsWith("api/auth/") && !/\/(preview|test|verify|step-up)$/.test(path);
}

/** The app listens for this event to reload its lists (see main.tsx). */
function maybeSaved(status: number) {
  window.dispatchEvent(new CustomEvent("vet:maybe-saved"));
  return new ApiError(status, "The connection dropped, so this may or may not have saved. Check the list before trying again.", {}, "maybe_saved");
}

async function request<T>(path: string, opts: Opts): Promise<T> {
  const method = opts.method ?? (opts.body !== undefined || opts.raw !== undefined ? "POST" : "GET");
  const headers: Record<string, string> = { Accept: "application/json" };
  let body: BodyInit | undefined;
  if (opts.raw !== undefined) {
    body = opts.raw;
    if (opts.contentType) headers["Content-Type"] = opts.contentType;
  } else if (opts.body !== undefined) {
    headers["Content-Type"] = "application/json";
    body = JSON.stringify(opts.body);
  }
  if (method !== "GET" && method !== "HEAD" && csrfToken) headers["X-CSRF-Token"] = csrfToken;
  // A change whose reply never arrives may still have been saved. Say so,
  // because sending it again could create a second copy.
  const changes = method !== "GET" && method !== "HEAD" && savesData(path);
  // Always send it: a server on the local network can be reachable while the
  // browser reports itself offline.
  let res: Response;
  let data;
  try {
    res = await fetch(apiUrl(path), { method, headers, body, credentials: "same-origin", signal: opts.signal });
    const ct = res.headers.get("Content-Type") ?? "";
    data = ct.includes("application/json") ? await res.json() : null;
    // From 502 up without our JSON, it's a proxy saying the server didn't answer.
    setReachable(res.status < 502 || data !== null);
    if (res.status === 204) return undefined as T;
  } catch (e) {
    if (!(e instanceof Error && e.name === "AbortError")) setReachable(false);
    if (changes && !opts.signal?.aborted) throw maybeSaved(0);
    throw e;
  }
  // A proxy that gives up (502, 504) answers without our JSON body.
  if (changes && data === null && (res.status === 502 || res.status === 504)) throw maybeSaved(res.status);
  if (!res.ok) {
    const msg = data?.error ?? `Request failed (${res.status})`;
    const fields = Object.fromEntries(Object.entries((data?.fields ?? {}) as Record<string, string>).map(([k, v]) => [k, sentence(v)]));
    throw new ApiError(res.status, sentence(msg), fields, data?.code ?? "", data ?? {});
  }
  return data as T;
}

export const get = <T,>(p: string) => api<T>(p);
export const post = <T,>(p: string, body?: unknown) => api<T>(p, { method: "POST", body: body ?? {} });
export const put = <T,>(p: string, body: unknown) => api<T>(p, { method: "PUT", body });
export const patch = <T,>(p: string, body: unknown) => api<T>(p, { method: "PATCH", body });
export const del = <T,>(p: string, body?: unknown) => api<T>(p, { method: "DELETE", body });

export async function upload<T>(path: string, form: FormData): Promise<T> {
  return api<T>(path, { method: "POST", raw: form });
}

/** Map server field errors onto react-hook-form. */
export function applyFieldErrors(
  err: unknown,
  setError: (name: never, e: { message: string }) => void,
): string | null {
  if (err instanceof ApiError) {
    for (const [k, v] of Object.entries(err.fields)) setError(k as never, { message: v });
    return Object.keys(err.fields).length ? null : err.message;
  }
  return err instanceof Error ? err.message : "Something went wrong";
}
