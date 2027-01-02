// Proves that nothing third-party is requested without consent. Run against the
// running website container; outside requests are intercepted, never sent.
"use strict";
const test = require("node:test");
const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { chromium } = require("playwright");

const BASE = process.env.WEBSITE_URL || "http://127.0.0.1:8081";
const BEACON = "https://static.cloudflareinsights.com/beacon.min.js";
const REPORT = "https://cloudflareinsights.com/cdn-cgi/rum";
const KEY = "drivestead-consent";
const PAGES = ["/", "/privacy.html"];

let browser;
test.before(async () => { browser = await chromium.launch(); });
test.after(async () => { await browser.close(); });

async function open(t, { init, ...options } = {}) {
  const context = await browser.newContext(options);
  t.after(() => context.close());
  const outside = [];
  const problems = [];
  await context.route((url) => url.origin !== new URL(BASE).origin, (route) => {
    const url = route.request().url();
    outside.push(url);
    if (url === BEACON) {
      return route.fulfill({ contentType: "text/javascript", headers: { "access-control-allow-origin": "*" }, body: `fetch("${REPORT}", { method: "POST", body: "x", mode: "no-cors" });` });
    }
    return route.fulfill({ status: 204, body: "" });
  });
  if (init) await context.addInitScript(init);
  const page = await context.newPage();
  page.on("pageerror", (error) => problems.push(error.message));
  page.on("console", (message) => { if (message.type() === "error") problems.push(message.text()); });
  return { page, outside, problems };
}

async function visit(page, url) {
  await page.goto(BASE + url, { waitUntil: "networkidle" });
  await page.waitForTimeout(250);
}

const banner = (page) => page.getByRole("region", { name: "Analytics on this site" });
const choose = (page, name) => banner(page).getByRole("button", { name, exact: true }).click();
const accepted = (at) => `localStorage.setItem("${KEY}", JSON.stringify({ v: 1, analytics: true, at: ${at} }))`;

test("no third-party requests before a choice", async (t) => {
  const { page, outside, problems } = await open(t);
  for (const url of PAGES) {
    await visit(page, url);
    await assert.doesNotReject(banner(page).waitFor());
  }
  assert.deepEqual(outside, []);
  assert.deepEqual(problems, []);
  assert.equal(await page.evaluate((key) => localStorage.getItem(key), KEY), null);
  assert.deepEqual(await page.context().cookies(), []);
});

test("no third-party requests after declining", async (t) => {
  const { page, outside, problems } = await open(t);
  await visit(page, "/");
  await choose(page, "Decline");
  for (const url of PAGES) {
    await visit(page, url);
    assert.equal(await banner(page).count(), 0);
  }
  assert.deepEqual(outside, []);
  assert.deepEqual(problems, []);
});

for (const [name, init] of [
  ["Global Privacy Control", "Object.defineProperty(Navigator.prototype, 'globalPrivacyControl', { get: () => true })"],
  ["Do Not Track", "Object.defineProperty(Navigator.prototype, 'doNotTrack', { get: () => '1' })"],
]) {
  test(`no third-party requests with ${name}, even after an earlier yes`, async (t) => {
    const { page, outside, problems } = await open(t, { init });
    for (const url of PAGES) await visit(page, url);
    assert.equal(await banner(page).count(), 0);
    await page.evaluate(accepted("Date.now()"));
    for (const url of PAGES) await visit(page, url);
    await page.getByRole("button", { name: "Privacy choices" }).click();
    assert.equal(await banner(page).getByRole("button", { name: "Accept" }).count(), 0);
    assert.deepEqual(outside, []);
    assert.deepEqual(problems, []);
  });
}

test("accepting loads analytics, and withdrawing stops it", async (t) => {
  const { page, outside, problems } = await open(t);
  await visit(page, "/");
  await choose(page, "Accept");
  await page.waitForTimeout(500);
  assert.deepEqual(outside, [BEACON, REPORT]);
  outside.length = 0;
  await visit(page, "/privacy.html");
  assert.deepEqual(outside, [BEACON, REPORT]);
  assert.deepEqual(problems, []);

  await page.getByRole("button", { name: "Privacy choices" }).click();
  await Promise.all([page.waitForEvent("load"), choose(page, "Decline")]);
  outside.length = 0;
  await visit(page, "/");
  assert.deepEqual(outside, []);
});

test("an old choice expires and is asked again", async (t) => {
  const { page, outside } = await open(t);
  await visit(page, "/");
  await page.evaluate(accepted("Date.now() - 181 * 24 * 60 * 60 * 1000"));
  await visit(page, "/");
  await banner(page).waitFor();
  assert.deepEqual(outside, []);
});

test("without JavaScript there is no banner and no analytics", async (t) => {
  const { page, outside } = await open(t, { javaScriptEnabled: false });
  for (const url of PAGES) await visit(page, url);
  assert.equal(await banner(page).count(), 0);
  assert.equal(await page.getByRole("button", { name: "Privacy choices" }).count(), 0);
  assert.deepEqual(outside, []);
});

test("the copy button copies the README's quick start and stores nothing", async (t) => {
  const { page, outside, problems } = await open(t, { permissions: ["clipboard-read", "clipboard-write"] });
  await visit(page, "/");
  await choose(page, "Decline");
  const before = await page.evaluate(() => JSON.stringify(localStorage));
  await page.getByRole("button", { name: "Copy" }).click();
  const readme = fs.readFileSync(path.join(__dirname, "..", "..", "README.md"), "utf8");
  const commands = readme.match(/## Quick start\n\n```sh\n([\s\S]*?)```/)[1];
  assert.equal(await page.evaluate(() => navigator.clipboard.readText()), commands);
  assert.equal(await page.evaluate(() => JSON.stringify(localStorage)), before);
  assert.deepEqual(outside, []);
  assert.deepEqual(problems, []);
});

test("the quick start pop-up shows the README's commands and closes three ways", async (t) => {
  const { page, outside, problems } = await open(t, { permissions: ["clipboard-read", "clipboard-write"], viewport: { width: 390, height: 664 } });
  await visit(page, "/");
  const opener = page.getByRole("link", { name: "Quick start" }).last();
  const popup = page.getByRole("dialog", { name: "Quick start" });
  const readme = fs.readFileSync(path.join(__dirname, "..", "..", "README.md"), "utf8");
  const commands = readme.match(/## Quick start\n\n```sh\n([\s\S]*?)```/)[1];
  const hero = page.locator("[data-quickstart]");
  const openPopup = async () => { await hero.click(); await popup.waitFor(); };
  const closed = async () => {
    await popup.waitFor({ state: "hidden" });
    assert.ok(await hero.evaluate((node) => node === document.activeElement), "focus did not return");
  };

  // Opens above the consent banner, before any choice has been made.
  await openPopup();
  await popup.getByRole("button", { name: "Copy" }).click();
  assert.equal(await page.evaluate(() => navigator.clipboard.readText()), commands);
  await page.keyboard.press("Escape");
  await closed();
  await openPopup();
  await popup.getByRole("button", { name: "Close" }).click();
  await closed();
  await openPopup();
  await page.mouse.click(3, 3);
  await closed();
  await banner(page).getByRole("button", { name: "Decline" }).click();
  assert.ok(await opener.count());
  assert.deepEqual(outside, []);
  assert.deepEqual(problems, []);
});

test("without JavaScript the Quick start button jumps to the section", async (t) => {
  const { page } = await open(t, { javaScriptEnabled: false });
  await visit(page, "/");
  await page.locator("[data-quickstart]").click();
  assert.equal(new URL(page.url()).hash, "#quick-start");
});

test("headers stop a CDN from injecting a script", async () => {
  for (const url of [...PAGES, "/missing"]) {
    const response = await fetch(BASE + url);
    // Cloudflare Pages drops no-transform from a missing page, which then forbids scripts itself.
    if (response.status === 404 && /content="script-src 'none'"/.test(await response.text())) continue;
    assert.match(response.headers.get("cache-control") ?? "", /no-transform/, url);
  }
});

test("every asset address carries the hash of what it serves", async () => {
  const { createHash } = require("node:crypto");
  for (const url of [...PAGES, "/missing"]) {
    const page = await fetch(BASE + url);
    if (url !== "/missing") assert.match(page.headers.get("cache-control"), /no-cache/, url);
    const html = await page.text();
    const refs = [...html.matchAll(/(?:src|href|srcset|content)="(?:https:\/\/drivestead\.app)?([^"#:]+\.(?:css|js|svg|png|webp)[^"]*)"/g)];
    assert.ok(refs.length > 0, url);
    for (const [, ref] of refs) {
      const [file, query] = ref.split("?v=");
      assert.ok(query, `${url}: ${ref} has no version`);
      const asset = await fetch(new URL(ref, BASE + "/"));
      assert.equal(asset.status, 200, ref);
      // Caddy keeps versioned files for a year; Cloudflare Pages has them checked again.
      assert.match(asset.headers.get("cache-control"), /immutable|no-cache/, file);
      const hash = createHash("sha256").update(Buffer.from(await asset.arrayBuffer())).digest("hex");
      assert.ok(hash.startsWith(query), `${ref} does not match its content`);
    }
  }
});

test("no placeholders are left to fill in", () => {
  const folder = path.join(__dirname, "..", "public");
  for (const name of fs.readdirSync(folder).filter((n) => /\.(html|js)$/.test(n))) {
    assert.deepEqual(fs.readFileSync(path.join(folder, name), "utf8").match(/\[\[[^\]]+\]\]/g), null, name);
  }
});
