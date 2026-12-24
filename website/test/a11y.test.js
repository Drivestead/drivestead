// Keyboard, screen reader, zoom and contrast-mode behaviour. Run against the
// running website container, like consent.test.js.
"use strict";
const test = require("node:test");
const assert = require("node:assert/strict");
const { chromium } = require("playwright");

const BASE = process.env.WEBSITE_URL || "http://127.0.0.1:8081";
const PAGES = ["/", "/privacy.html", "/no-such-page"];

let browser;
test.before(async () => { browser = await chromium.launch(); });
test.after(async () => { await browser.close(); });

async function open(t, url, options = {}) {
  const context = await browser.newContext({ reducedMotion: "reduce", ...options });
  t.after(() => context.close());
  await context.route((u) => u.origin !== new URL(BASE).origin, (route) => route.fulfill({ status: 204, body: "" }));
  const page = await context.newPage();
  await page.goto(BASE + url, { waitUntil: "networkidle" });
  return page;
}

const banner = (page) => page.getByRole("region", { name: "Analytics on this site" });
const dismiss = async (page) => {
  if (await banner(page).count()) await banner(page).getByRole("button", { name: "Decline" }).click();
};
const focused = (page) => page.evaluate(() => {
  const e = document.activeElement;
  return { text: e.textContent.trim(), tag: e.tagName, outline: getComputedStyle(e).outlineStyle };
});

test("every page has a language, one h1, landmarks, described images and a skip link first", async (t) => {
  for (const url of PAGES) {
    const page = await open(t, url);
    await dismiss(page);
    await page.reload();
    assert.equal(await page.locator("html").getAttribute("lang"), "en", url);
    assert.equal(await page.locator("h1").count(), 1, url);
    for (const role of ["banner", "main", "contentinfo"]) assert.equal(await page.getByRole(role).count(), 1, `${url} ${role}`);
    assert.equal(await page.locator("img:not([alt])").count(), 0, url);
    await page.keyboard.press("Tab");
    assert.equal((await focused(page)).text, "Skip to content", url);
    await page.keyboard.press("Enter");
    assert.match(page.url(), /#main$/, url);
  }
});

test("every keyboard stop has a visible focus outline", async (t) => {
  for (const colorScheme of ["light", "dark"]) {
    for (const url of PAGES) {
      const page = await open(t, url, { colorScheme });
      await dismiss(page);
      const stops = await page.locator("a[href]:visible, button:visible, summary:visible, [tabindex='0']:visible").count();
      for (let i = 0; i < stops; i++) {
        await page.keyboard.press("Tab");
        const now = await focused(page);
        if (now.tag !== "BODY") assert.notEqual(now.outline, "none", `${url} ${now.text}`);
      }
    }
  }
});

test("the consent choice is announced and focus is not lost", async (t) => {
  for (const [name, said] of [["Accept", "Analytics accepted."], ["Decline", "Analytics declined."]]) {
    const page = await open(t, "/privacy.html");
    await banner(page).getByRole("button", { name }).press("Enter");
    await page.getByRole("status").filter({ hasText: said }).waitFor({ state: "attached" });
    assert.equal((await focused(page)).tag, "MAIN");
    const reopen = page.getByRole("button", { name: "Privacy choices" });
    await reopen.press("Enter");
    assert.equal((await focused(page)).text, "Analytics on this site");
    if (name === "Decline") {
      await banner(page).getByRole("button", { name }).press("Enter");
      assert.equal((await focused(page)).text, "Privacy choices");
    }
  }
});

test("the pop-up keeps the keyboard inside and gives focus back", async (t) => {
  const page = await open(t, "/");
  await dismiss(page);
  const opener = page.locator(".hero [data-quickstart]");
  await opener.press("Enter");
  assert.equal((await focused(page)).text, "Close");
  for (let i = 0; i < 8; i++) {
    await page.keyboard.press("Tab");
    // the browser's own toolbar may take a turn, the page behind never does
    assert.equal(await page.evaluate(() => document.activeElement === document.body || !!document.activeElement.closest("dialog")), true);
  }
  await page.keyboard.press("Escape");
  assert.equal(await opener.evaluate((e) => e === document.activeElement), true);
});

test("pages reflow at 320 pixels, also with wider text spacing", async (t) => {
  for (const url of PAGES) {
    const page = await open(t, url, { viewport: { width: 320, height: 640 }, bypassCSP: true });
    const overflow = () => page.evaluate(() => document.documentElement.scrollWidth - innerWidth);
    assert.equal(await overflow(), 0, url);
    await page.addStyleTag({ content: "*{line-height:1.5!important;letter-spacing:.12em!important;word-spacing:.16em!important}p{margin-bottom:2em!important}" });
    assert.equal(await overflow(), 0, `${url} spaced`);
  }
});

test("at 400% zoom the banner scrolls with the page instead of covering it", async (t) => {
  const page = await open(t, "/", { viewport: { width: 320, height: 256 } });
  assert.equal(await banner(page).evaluate((e) => getComputedStyle(e).position), "static");
  assert.equal(await page.evaluate(() => document.body.style.paddingBottom), "");
});

test("the logo stays visible in forced colors", async (t) => {
  for (const colorScheme of ["light", "dark"]) {
    const page = await open(t, "/", { forcedColors: "active", colorScheme });
    for (const logo of [page.locator(".brand img"), page.locator(".footer-logo")]) {
      assert.equal(await logo.evaluate((e) => getComputedStyle(e).backgroundColor), "rgb(16, 20, 27)");
    }
  }
});

const sceneState = (page) => page.evaluate(() => ({
  car: getComputedStyle(document.querySelector(".car")).display,
  moving: document.getAnimations().length,
  faded: [...document.querySelectorAll(".screen")].filter((e) => getComputedStyle(e).opacity !== "1").length,
}));

test("with reduced motion the home page is still and nothing is faded", async (t) => {
  const page = await open(t, "/");
  assert.deepEqual(await sceneState(page), { car: "none", moving: 0, faded: 0 });
});

test("screenshots are fully visible once scrolled into view", async (t) => {
  const page = await open(t, "/", { reducedMotion: "no-preference", bypassCSP: true });
  await dismiss(page);
  await page.addStyleTag({ content: "html { scroll-behavior: auto !important }" });
  assert.equal((await sceneState(page)).car, "block");
  for (const screen of await page.locator(".screen").all()) {
    await screen.evaluate((e) => e.scrollIntoView({ block: "center" }));
    await page.waitForFunction((e) => getComputedStyle(e).opacity === "1", await screen.elementHandle());
  }
});
