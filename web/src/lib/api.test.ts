import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

// api.ts reads document.baseURI and dispatches on window; give the node
// test environment the minimum of both.
const events: string[] = [];
beforeEach(() => {
  vi.resetModules();
  events.length = 0;
  vi.stubGlobal("document", { baseURI: "https://vet.test/" });
  const target = new EventTarget();
  target.addEventListener("vet:unauthorized", () => events.push("unauthorized"));
  vi.stubGlobal("window", target);
});
afterEach(() => vi.unstubAllGlobals());

function json(status: number, body: unknown) {
  return new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
}

describe("whether the server can be reached", () => {
  it("follows the last answer, or the lack of one", async () => {
    const { get } = await import("./api");
    const { reachable } = await import("./connection");
    const ask = async (answer: () => Response) => {
      vi.stubGlobal("fetch", vi.fn(async () => answer()));
      await get("api/vehicles").catch(() => {});
      return reachable();
    };
    expect(await ask(() => { throw new TypeError("Failed to fetch"); })).toBe(false);
    expect(await ask(() => json(200, []))).toBe(true);
    expect(await ask(() => new Response("Bad gateway", { status: 502 }))).toBe(false);
    expect(await ask(() => json(404, { error: "not found" }))).toBe(true);
    expect(await ask(() => { throw new DOMException("left the page", "AbortError"); })).toBe(true);
    expect(await ask(() => { throw new DOMException("no answer", "TimeoutError"); })).toBe(false);
    expect(await ask(() => new Response(null, { status: 204 }))).toBe(true);
  });
});

describe("silent resume on a remembered device", () => {
  it("resumes once for parallel 401s, then retries with the new CSRF token", async () => {
    let signedIn = false;
    const calls: string[] = [];
    const fetchMock = vi.fn(async (url: string, init?: RequestInit) => {
      const path = new URL(url).pathname;
      calls.push(`${init?.method ?? "GET"} ${path}`);
      if (path === "/api/auth/device/resume") {
        signedIn = true;
        return json(200, { user: {}, csrf_token: "new-token" });
      }
      if (!signedIn) return json(401, { error: "not signed in" });
      const csrf = (init?.headers as Record<string, string>)["X-CSRF-Token"];
      return json(200, { ok: true, csrf: csrf ?? null });
    });
    vi.stubGlobal("fetch", fetchMock);
    const { get, post } = await import("./api");

    const [a, b, c] = await Promise.all([
      get<{ ok: boolean }>("api/vehicles"),
      get<{ ok: boolean }>("api/dashboard"),
      post<{ csrf: string }>("api/vehicles", { make: "Ford" }),
    ]);
    expect(a.ok && b.ok).toBe(true);
    expect(c.csrf).toBe("new-token");
    expect(calls.filter((x) => x === "POST /api/auth/device/resume")).toHaveLength(1);
    expect(events).toEqual([]);
  });

  it("falls back to the sign-in page and stops asking after a failed resume", async () => {
    const calls: string[] = [];
    vi.stubGlobal("fetch", vi.fn(async (url: string) => {
      calls.push(new URL(url).pathname);
      return json(401, { error: "not signed in" });
    }));
    const { get, resetResume } = await import("./api");

    await expect(get("api/vehicles")).rejects.toMatchObject({ status: 401 });
    await expect(get("api/vehicles")).rejects.toMatchObject({ status: 401 });
    expect(calls.filter((p) => p === "/api/auth/device/resume")).toHaveLength(1);
    expect(events).toEqual(["unauthorized", "unauthorized"]);

    resetResume(); // after the next sign-in, a later lapse may resume again
    await expect(get("api/vehicles")).rejects.toMatchObject({ status: 401 });
    expect(calls.filter((p) => p === "/api/auth/device/resume")).toHaveLength(2);
  });

  it("never tries to resume for auth endpoints", async () => {
    const calls: string[] = [];
    vi.stubGlobal("fetch", vi.fn(async (url: string) => {
      calls.push(new URL(url).pathname);
      return json(401, { error: "incorrect username or password" });
    }));
    const { post } = await import("./api");
    await expect(post("api/auth/login", {})).rejects.toMatchObject({ status: 401 });
    expect(calls).toEqual(["/api/auth/login"]);
    expect(events).toEqual([]);
  });

  it("does not count an unanswered resume as a sign-out", async () => {
    for (const failure of [() => json(503, {}), () => { throw new TypeError("offline"); }]) {
      vi.resetModules();
      events.length = 0;
      let resumes = 0;
      vi.stubGlobal("fetch", vi.fn(async (url: string) => {
        if (new URL(url).pathname !== "/api/auth/device/resume") return json(401, { error: "not signed in" });
        resumes++;
        return failure();
      }));
      const { get } = await import("./api");
      await expect(get("api/vehicles")).rejects.toBeDefined();
      await expect(get("api/vehicles")).rejects.toBeDefined();
      expect(events).toEqual([]); // offline documents stay
      expect(resumes).toBe(2); // and it keeps trying
    }
  });

  it("resumes first so that signing out reaches the server", async () => {
    let signedIn = false;
    const calls: string[] = [];
    vi.stubGlobal("fetch", vi.fn(async (url: string) => {
      const path = new URL(url).pathname;
      calls.push(path);
      if (path === "/api/auth/device/resume") {
        signedIn = true;
        return json(200, { csrf_token: "t" });
      }
      return signedIn ? new Response(null, { status: 204 }) : json(401, { error: "not signed in" });
    }));
    const { post } = await import("./api");
    await post("api/auth/logout");
    expect(calls).toEqual(["/api/auth/logout", "/api/auth/device/resume", "/api/auth/logout"]);
  });

  it("resumes for file downloads too", async () => {
    let signedIn = false;
    vi.stubGlobal("fetch", vi.fn(async (url: string) => {
      if (new URL(url).pathname === "/api/auth/device/resume") {
        signedIn = true;
        return json(200, { csrf_token: "t" });
      }
      return signedIn ? new Response("bytes") : json(401, { error: "not signed in" });
    }));
    const { fetchFile } = await import("./api");
    expect((await fetchFile("api/document-files/1/file")).status).toBe(200);
    expect(events).toEqual([]);
  });
});

describe("a save with no reply", () => {
  const drop = () => { throw new TypeError("Failed to fetch"); };

  it("warns that it may have saved and asks the app to reload", async () => {
    let reloads = 0;
    window.addEventListener("vet:maybe-saved", () => reloads++);
    vi.stubGlobal("fetch", vi.fn(async () => drop()));
    const { post, del } = await import("./api");
    await expect(post("api/vehicles/1/expenses", {})).rejects.toMatchObject({ code: "maybe_saved" });
    await expect(del("api/expenses/1")).rejects.toMatchObject({ code: "maybe_saved" });
    expect(reloads).toBe(2);
  });

  it("still sends when the browser says it is offline", async () => {
    vi.stubGlobal("navigator", { onLine: false });
    vi.stubGlobal("fetch", vi.fn(async () => json(201, { id: 7 })));
    const { post } = await import("./api");
    await expect(post("api/vehicles", {})).resolves.toEqual({ id: 7 });
  });

  it("treats a gateway timeout the same way", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => new Response("<html>", { status: 504, headers: { "Content-Type": "text/html" } })));
    const { post } = await import("./api");
    await expect(post("api/vehicles", {})).rejects.toMatchObject({ code: "maybe_saved", status: 504 });
  });

  it("leaves reads, sign-in and dry runs alone", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => drop()));
    const { get, post } = await import("./api");
    await expect(get("api/vehicles")).rejects.toBeInstanceOf(TypeError);
    await expect(post("api/auth/login", {})).rejects.toBeInstanceOf(TypeError);
    await expect(post("api/reports/preview", {})).rejects.toBeInstanceOf(TypeError);
  });
});
