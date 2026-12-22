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

test("headers stop a CDN from injecting a script", async () => {
  for (const url of [...PAGES, "/missing"]) {
    const response = await fetch(BASE + url);
    assert.match(response.headers.get("cache-control") ?? "", /no-transform/, url);
  }
});

test("no placeholders are left to fill in", () => {
  const folder = path.join(__dirname, "..", "public");
  for (const name of fs.readdirSync(folder).filter((n) => /\.(html|js)$/.test(n))) {
    assert.deepEqual(fs.readFileSync(path.join(folder, name), "utf8").match(/\[\[[^\]]+\]\]/g), null, name);
  }
});
