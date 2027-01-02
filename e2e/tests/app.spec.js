// @ts-check
// File: e2e/tests/app.spec.js
//
// Clicks through the main paths of a brand-new Drivestead with made-up data.
// The tests run in order and share one signed-in browser page.
const { test, expect } = require("@playwright/test");
const crypto = require("node:crypto");

const SETUP_TOKEN = process.env.E2E_SETUP_TOKEN || "";
const phone = process.env.E2E_VIEWPORT === "phone";

// Made up for this run only; the whole instance is thrown away afterwards.
const password = () => "e2e " + crypto.randomBytes(18).toString("base64url");
const admin = { name: "e2e-admin", password: password() };
const bob = { name: "e2e-bob", password: password() };

const SHARED = "2020 Testmake Sharedcar";
const PRIVATE = "2018 Testmake Privatecar";

test.describe.configure({ mode: "serial" });

// Safari's engine. Two limits of the test tool there: it cannot fake a server answer for a
// page with a service worker, and a screenshot of the app trips its CSP.
const webkit = process.env.E2E_BROWSER === "webkit";
/** @type {import("@playwright/test").BrowserContext} */
let context;
/** @type {import("@playwright/test").Page} */
let page;
/** Script errors and CSP violations seen since the last test. @type {string[]} */
let problems = [];
let sharedId = "";

/** @param {import("@playwright/test").Page} p */
function watch(p) {
  p.on("pageerror", (err) => problems.push(`page error: ${err.message}`));
  p.on("console", (msg) => {
    const text = msg.text();
    if (msg.type() === "error" && /Content Security Policy|Uncaught/i.test(text)) problems.push(text);
  });
  p.on("response", (res) => {
    if (res.status() >= 500) problems.push(`HTTP ${res.status()} ${new URL(res.url()).pathname}`);
  });
  // The app asks with window.confirm before destructive or notable actions.
  p.on("dialog", (d) => void d.accept());
}

/**
 * @param {import("@playwright/test").Page} p
 * @param {{ name: string, password: string }} who
 */
async function signIn(p, who) {
  await p.goto("/login");
  await p.getByLabel("Username").fill(who.name);
  await p.getByLabel("Password", { exact: true }).fill(who.password);
  await p.getByRole("button", { name: "Sign in", exact: true }).click();
  await expectSignedIn(p);
  // WebKit can still be on its way home, which would cut off the test's next page.
  if (webkit) await p.waitForURL("/");
}

/** Phones keep "Sign out" and the less used pages in the header's menu. @param {import("@playwright/test").Page} p */
async function openMenu(p) {
  if (phone) await p.locator('summary[aria-label="Menu"]').click();
}

/** @param {import("@playwright/test").Page} p */
async function expectSignedIn(p) {
  await expect(phone ? p.locator('summary[aria-label="Menu"]') : p.getByRole("button", { name: "Sign out", exact: true })).toBeVisible();
}

/** @param {import("@playwright/test").Page} p */
async function signOut(p) {
  await openMenu(p);
  await p.getByRole("button", { name: "Sign out", exact: true }).click();
}

/** The current code for an authenticator-app secret (RFC 6238). @param {string} secret */
function totp(secret) {
  const bits = [...secret].map((c) => "ABCDEFGHIJKLMNOPQRSTUVWXYZ234567".indexOf(c).toString(2).padStart(5, "0")).join("");
  const key = Buffer.from((bits.match(/.{8}/g) ?? []).map((b) => parseInt(b, 2)));
  const step = Buffer.alloc(8);
  step.writeBigUInt64BE(BigInt(Math.floor(Date.now() / 30_000)));
  const mac = crypto.createHmac("sha1", key).update(step).digest();
  return String((mac.readUInt32BE(mac[19] & 15) & 0x7fffffff) % 1_000_000).padStart(6, "0");
}

/**
 * A browser context that starts out online. On a test server without a network
 * the browser always calls itself offline, and never says that changed, so the
 * tests decide. Use this instead of browser.newContext, and offline() to switch.
 * @param {import("@playwright/test").Browser} browser
 * @param {import("@playwright/test").BrowserContextOptions} options
 */
async function newContext(browser, options) {
  const made = await browser.newContext(options);
  await made.addInitScript(() => {
    let online = true;
    Object.defineProperty(Navigator.prototype, "onLine", { configurable: true, get: () => online });
    // Only the tests' own events count.
    for (const type of ["online", "offline"]) {
      window.addEventListener(type, (e) => {
        if (e.isTrusted) e.stopImmediatePropagation();
        else online = type === "online";
      }, true);
    }
  });
  return made;
}

/** Cuts a page's connection, or brings it back. @param {import("@playwright/test").Page} p @param {boolean} off */
async function offline(p, off) {
  await p.context().setOffline(off);
  await p.evaluate((type) => { window.dispatchEvent(new Event(type)); }, off ? "offline" : "online");
}

/** A real image of a sensible size, drawn on a blank page: a screenshot of the app
 * makes WebKit add a style, which the app's CSP refuses. */
async function picture() {
  const p = await context.newPage();
  await p.setContent('<body style="background: linear-gradient(45deg, navy, gold); height: 100vh">');
  const png = await p.screenshot();
  await p.close();
  return png;
}

const dialog = () => page.getByRole("dialog");
// Ignores capitals, so the tests also run against builds from before the Admin
// tab names were capitalized.
const tab = (/** @type {string} */ name) => page.getByRole("tab", { name: new RegExp(`^${name}$`, "i") });

async function openVehicle(/** @type {string} */ tabName) {
  await page.goto(`/vehicles/${sharedId}`);
  await tab(tabName).click();
}

test.beforeAll(async ({ browser }, info) => {
  context = await newContext(browser, info.project.use);
  page = await context.newPage();
  watch(page);
});

test.afterAll(async () => {
  await context?.close();
});

test.afterEach(async ({}, info) => {
  if (info.status !== info.expectedStatus && page) {
    await page.screenshot({ path: info.outputPath("failure.png") }).catch(() => {});
  }
  const seen = problems;
  problems = [];
  expect(seen, "script errors, CSP violations or server errors").toEqual([]);
  if (phone && info.status === "passed") {
    // Not innerWidth: a phone's layout viewport grows with content that is too wide.
    const overflow = await page.evaluate(() => document.documentElement.scrollWidth - window.screen.width);
    expect(overflow, `page scrolls sideways at ${new URL(page.url()).pathname}`).toBeLessThanOrEqual(1);
  }
});

test("first-run setup creates the admin", async () => {
  expect(SETUP_TOKEN, "E2E_SETUP_TOKEN must hold the one-time setup token").not.toBe("");
  await page.goto("/");
  await expect(page.getByText("Create the admin account")).toBeVisible();
  await page.getByLabel("Setup token").fill(SETUP_TOKEN);
  await page.getByLabel("Username").fill(admin.name);
  await page.getByLabel("Password", { exact: true }).fill(admin.password);
  await page.getByLabel("Confirm password").fill(admin.password);
  await page.getByRole("button", { name: "Create admin account" }).click();
  await expectSignedIn(page);
});

test("sign out, wrong password, sign in", async () => {
  await signOut(page);
  await expect(page.getByLabel("Username")).toBeVisible();
  await page.getByLabel("Username").fill(admin.name);
  await page.getByLabel("Password", { exact: true }).fill("definitely not the password");
  await page.getByRole("button", { name: "Sign in", exact: true }).click();
  await expect(page.getByRole("alert")).toBeVisible();
  await signIn(page, admin);
});

test("admin pages open once two-factor is on", async () => {
  await page.goto("/admin");
  await expect(page.getByText("Turn on two-factor sign-in first")).toBeVisible();
  expect((await context.request.get("/api/admin/users")).status()).toBe(403);
  await page.getByRole("link", { name: "Set up two-factor sign-in" }).click();
  await page.getByRole("button", { name: "Set up authenticator app" }).click();
  await dialog().locator("input[type=password]").fill(admin.password);
  await dialog().getByRole("button", { name: "Continue" }).click();
  await dialog().getByText("Can't scan?").click();
  const secret = (await dialog().locator("code").textContent()) ?? "";
  await dialog().getByLabel("Code from the app").fill(totp(secret.trim()));
  await dialog().getByRole("button", { name: "Turn on" }).click();
  await expect(dialog().getByText(/recovery codes/i).first()).toBeVisible();
  await page.goto("/admin");
  await expect(tab("Users")).toBeVisible();
});

test("with no vehicle, the Service page offers nothing to add", async () => {
  await page.goto("/service");
  await expect(page.getByText("Add a vehicle first")).toBeVisible();
  await expect(page.getByRole("button", { name: "Log service" })).toHaveCount(0);
  await expect(page.getByRole("button", { name: "Schedule service" })).toHaveCount(0);
});

test("add two vehicles", async () => {
  for (const [year, model] of [["2020", "Sharedcar"], ["2018", "Privatecar"]]) {
    await page.goto("/vehicles");
    await page.getByRole("button", { name: "Add vehicle" }).first().click();
    await dialog().getByLabel("Year").fill(year);
    await dialog().getByLabel("Make").fill("Testmake");
    await dialog().getByLabel("Model").fill(model);
    await dialog().getByRole("button", { name: "Add vehicle" }).click();
    await expect(dialog()).toBeHidden();
  }
  await page.goto("/vehicles");
  await expect(page.getByText(SHARED).first()).toBeVisible();
  await page.getByText(SHARED).first().click();
  await expect(page).toHaveURL(/\/vehicles\/\d+/);
  sharedId = new URL(page.url()).pathname.split("/").pop() ?? "";
});

test("log two fill-ups and see the economy", async () => {
  for (const [odometer, volume] of [["1000", "10"], ["1300", "10"]]) {
    await page.goto(`/fuel/new?vehicle=${sharedId}`);
    await page.getByLabel(/^Odometer/).fill(odometer);
    await page.getByLabel(/^Gallons/).fill(volume);
    await page.getByLabel(/^Price per/).fill("3.50");
    await page.getByRole("button", { name: /^Save fill-up/ }).click();
    await expect(page).toHaveURL(new RegExp(`/vehicles/${sharedId}`));
  }
  // The newest fill-up can be opened from the log, on either size.
  await openVehicle("Fuel");
  if (phone) {
    // The whole row is one button: its name must hold what the row shows.
    await expect(page.getByRole("button", { name: /^Edit fill-up, .*1,300 mi.*30\.0 MPG.*\$35\.00/ })).toBeVisible();
  }
  await page.getByRole("button", { name: /^Edit fill-up/ }).first().click();
  await expect(dialog().getByLabel(/^Odometer/)).toHaveValue("1300");
  await dialog().getByRole("button", { name: "Close" }).click();
  await openVehicle("Overview");
  // 300 miles on 10 gallons.
  await expect(page.getByText("30.0").first()).toBeVisible();
});

test("log a service", async () => {
  await openVehicle("Service");
  await page.getByRole("button", { name: "Log service" }).click();
  // Until the types arrive, the second option is "New service type".
  await expect(dialog().getByLabel("Service", { exact: true }).locator("option").nth(2)).toBeAttached();
  await dialog().getByLabel("Service", { exact: true }).selectOption({ index: 1 });
  await dialog().getByLabel("Odometer").fill("1350");
  await dialog().getByLabel("Total cost").fill("45.00");
  await dialog().getByRole("button", { name: "Log service" }).click();
  await expect(dialog()).toBeHidden();
  await expect(page.getByText("$45.00").first()).toBeVisible();
});

test("the vehicle header is one line on a phone, except on Overview", async () => {
  await openVehicle("Service");
  const edit = page.getByRole("button", { name: "Edit vehicle" });
  await expect(page.getByRole("heading", { level: 1 })).toBeVisible();
  await expect(edit).toBeVisible({ visible: !phone });
  await expect(page.getByRole("link", { name: "Vehicles", exact: true }).first()).toBeVisible();
  await tab("Overview").click();
  await expect(edit).toBeVisible();
});

test("the menu: light or dark, Escape, and the way to other pages", async () => {
  test.skip(!phone, "phones only");
  await page.goto("/");
  await openMenu(page);
  const theme = page.getByRole("button", { name: /^Light or dark/ });
  await expect(theme).toContainText("Automatic");
  await theme.click();
  await theme.click();
  await expect(theme).toContainText("Dark");
  await expect(page.locator("html")).toHaveClass(/dark/);
  await theme.click();
  await expect(theme).toContainText("Automatic");
  await page.keyboard.press("Escape");
  await expect(theme).toBeHidden();
  await openMenu(page);
  await page.getByRole("link", { name: "Insights", exact: true }).click();
  await expect(page.getByRole("heading", { name: "Insights" })).toBeVisible();
  await expect(theme).toBeHidden();
});

test("home says which address it is connected to", async ({ baseURL }) => {
  const host = new URL(baseURL || "").host;
  await page.goto("/");
  await expect(page.getByText(`Connected to: ${host}`, { exact: true })).toBeVisible();
  await offline(page, true);
  await expect(page.getByText(`Not connected to: ${host}`, { exact: true })).toBeVisible();
  await offline(page, false);
  await expect(page.getByText(`Connected to: ${host}`, { exact: true })).toBeVisible();
});

test("installed app: pulling down refreshes the data, not the page", async () => {
  test.skip(webkit, "sends touches through Chromium's debugging protocol");
  test.skip(!phone, "phones only");
  const p = await context.newPage();
  try {
    watch(p);
    await p.addInitScript(() => {
      const real = window.matchMedia.bind(window);
      window.matchMedia = (q) => (q === "(display-mode: standalone)" ? real("all") : real(q));
    });
    const cdp = await context.newCDPSession(p);
    /** @param {"touchStart" | "touchMove" | "touchEnd"} type @param {number} [y] */
    const touch = (type, y) => cdp.send("Input.dispatchTouchEvent", { type, touchPoints: y === undefined ? [] : [{ x: 200, y }] });
    const pull = async () => {
      await touch("touchStart", 150);
      for (let y = 170; y <= 450; y += 20) await touch("touchMove", y);
    };
    const strip = p.locator(".pull-strip");

    await p.goto("/vehicles");
    await expect(p.getByText(SHARED).first()).toBeVisible();
    await p.evaluate(() => { document.title = "same page"; });
    await pull();
    await expect(strip).toHaveAttribute("data-phase", "ready");
    const refreshed = p.waitForResponse((r) => new URL(r.url()).pathname === "/api/vehicles");
    await touch("touchEnd");
    await refreshed;
    await expect(strip).toHaveAttribute("data-phase", "idle");
    await expect(p).toHaveTitle("same page");

    await p.goto(`/fuel/new?vehicle=${sharedId}`);
    await p.getByLabel(/^Odometer/).fill("900");
    await p.getByLabel(/^Odometer/).blur();
    await pull();
    await expect(strip).toHaveAttribute("data-phase", "idle");
    await touch("touchEnd");
    await expect(p.getByLabel(/^Odometer/)).toHaveValue("900");
  } finally {
    await p.close();
  }
});

test("a fill-up with one amount asks for another, by the names on the fields", async () => {
  await page.goto(`/fuel/new?vehicle=${sharedId}`);
  await page.getByLabel(/^Odometer/).fill("1400");
  await page.getByLabel(/^Gallons/).fill("10");
  await page.getByRole("button", { name: /^Save fill-up/ }).click();
  await expect(page.getByText("Enter at least two of gallons, price per gallon and total")).toBeVisible();
});

test("a save with no connection keeps what was typed", async () => {
  await openVehicle("Service");
  await page.getByRole("button", { name: "Log service" }).click();
  await expect(dialog().getByLabel("Service", { exact: true }).locator("option").nth(2)).toBeAttached();
  await dialog().getByLabel("Service", { exact: true }).selectOption({ index: 1 });
  await dialog().getByLabel("Odometer").fill("1360");
  await dialog().getByLabel("Total cost").fill("12.34");
  await offline(page, true);
  await dialog().getByRole("button", { name: "Log service" }).click();
  await expect(dialog().getByRole("alert").first()).toBeVisible();
  // Long enough for the failed save to have refetched what it could.
  await page.waitForTimeout(3000);
  await expect(dialog().getByLabel("Total cost")).toHaveValue("12.34");
  await offline(page, false);
  await page.keyboard.press("Escape"); // gives it up: the question is accepted
  await expect(dialog()).toBeHidden();
});

test("a fill-up warning keeps the field and both buttons in view", async () => {
  await page.goto(`/fuel/new?vehicle=${sharedId}`);
  await page.getByLabel(/^Odometer/).fill("900"); // below the last reading
  await page.getByLabel(/^Gallons/).fill("10");
  await page.getByLabel(/^Price per/).fill("3.50");
  await page.getByRole("button", { name: /^Save fill-up/ }).click();
  await expect(page.getByRole("button", { name: "Save anyway" })).toBeInViewport({ ratio: 1 });
  if (phone) {
    // The end of the form can still be scrolled clear of the warning.
    const details = page.locator(".fill-up summary");
    const save = page.getByRole("alert").filter({ hasText: "previous fill-up" });
    await page.evaluate(() => window.scrollTo(0, document.body.scrollHeight));
    await expect.poll(async () => {
      const [a, b] = await Promise.all([details.boundingBox(), save.boundingBox()]);
      return a && b ? b.y - (a.y + a.height) : -1;
    }).toBeGreaterThanOrEqual(0);
  }
  await page.getByRole("button", { name: "Fix it" }).click();
  const odometer = page.getByLabel(/^Odometer/);
  await expect(odometer).toBeFocused();
  // In the viewport isn't enough: the header covers the top of it.
  await expect.poll(async () => {
    const [field, header] = await Promise.all([odometer.boundingBox(), page.locator("header").boundingBox()]);
    return field && header ? field.y - (header.y + header.height) : -1;
  }).toBeGreaterThanOrEqual(0);
});

test("changing the vehicle on Home keeps the page in place", async () => {
  await page.goto("/");
  const filter = page.getByRole("combobox", { name: "Vehicle filter" });
  await filter.focus();
  // Slow enough to see what the page does while it waits.
  await page.route("**/api/dashboard?vehicle_id=*", async (route) => {
    await new Promise((done) => setTimeout(done, 700));
    await route.continue();
  });
  const waiting = page.waitForRequest("**/api/dashboard?vehicle_id=*");
  const answered = page.waitForResponse("**/api/dashboard?vehicle_id=*");
  await filter.selectOption({ index: 1 });
  await waiting;
  await expect(page.getByText("Spent in the last 12 months")).toBeVisible({ timeout: 300 });
  await answered;
  await expect(filter).toBeFocused();
  await page.unroute("**/api/dashboard?vehicle_id=*");
  // A failed request leaves the filter in place too, to choose again.
  if (webkit) return; // the failure can't be faked here
  await page.route("**/api/dashboard?vehicle_id=*", (route) => route.fulfill({ status: 404, json: { error: "Not found" } }));
  await filter.selectOption({ index: 2 });
  await expect(page.getByRole("heading", { name: "Spending", exact: true })).toBeVisible();
  await expect(filter).toBeFocused();
  await page.unroute("**/api/dashboard?vehicle_id=*");
});

test("a tab left open during an update loads the new version", async ({ browser }, info) => {
  // A second browser without the service worker, which would answer from its cache.
  const other = await newContext(browser, { ...info.project.use, storageState: await page.context().storageState(), serviceWorkers: "block" });
  const p = await other.newPage();
  await p.goto("/vehicles");
  // The file's name changed with the update, so the first request for it fails.
  let missing = 0;
  await p.route("**/assets/InsightsPage-*.js", (route) => (missing++ ? route.continue() : route.fulfill({ status: 404 })));
  await openMenu(p);
  await p.getByRole("link", { name: "Insights", exact: true }).click();
  await expect(p.getByRole("heading", { name: "Insights" })).toBeVisible();
  expect(missing).toBeGreaterThan(1);
  await other.close();
});

test("upload a vehicle photo", async () => {
  const png = await picture();
  await openVehicle("Photos");
  await page.locator('input[type="file"]:not([capture])').first()
    .setInputFiles({ name: "car.png", mimeType: "image/png", buffer: png });
  const img = page.locator('img[src*="api/attachments/"]').first();
  await expect(img).toBeVisible();
  await expect.poll(() => img.evaluate((el) => /** @type {HTMLImageElement} */ (el).naturalWidth)).toBeGreaterThan(0);
  await expect(page.getByText("Cover photo")).toBeVisible(); // the first photo, without asking
});

test("add a document with a file", async () => {
  const png = await picture();
  await openVehicle("Documents");
  await page.getByRole("button", { name: "Add document" }).first().click();
  await dialog().locator('input[type="file"]:not([capture])')
    .setInputFiles({ name: "insurance.png", mimeType: "image/png", buffer: png });
  await dialog().getByLabel("Number").fill("E2E-0001");
  await dialog().getByRole("button", { name: /^Add document/ }).click();
  await expect(dialog()).toBeHidden();
  await expect(page.getByText("E2E-0001")).toBeVisible();
});

test("share one vehicle with a second user", async () => {
  await page.goto("/admin");
  await page.getByRole("button", { name: "Add user" }).click();
  await dialog().getByLabel("Username").fill(bob.name);
  await dialog().getByLabel("Initial password").fill(bob.password);
  await dialog().getByRole("button", { name: "Create user" }).click();
  await expect(dialog()).toBeHidden();
  // Cards are listed by account; Bob's is the only one that isn't "You".
  await page.getByRole("button", { name: "Vehicle access" }).last().click();
  await dialog().getByRole("radio", { name: /^Specific vehicles/ }).check();
  await dialog().getByLabel(/Access to .*Sharedcar/).selectOption("view");
  await dialog().getByRole("button", { name: "Save access" }).click();
  await expect(dialog()).toBeHidden();
});

test("the second user sees only the shared vehicle and no admin pages", async ({ browser }, info) => {
  const other = await newContext(browser, info.project.use);
  try {
    const p = await other.newPage();
    watch(p);
    await signIn(p, bob);
    await p.goto("/vehicles");
    await expect(p.getByText(SHARED).first()).toBeVisible();
    await expect(p.getByText(PRIVATE)).toHaveCount(0);
    // exact: a shared vehicle's card names its owner, "e2e-admin".
    await openMenu(p);
    await expect(p.getByRole("link", { name: "Reports", exact: true })).toBeVisible();
    await expect(p.getByRole("link", { name: "Admin", exact: true })).toHaveCount(0);

    await p.goto("/admin");
    await expect(p).not.toHaveURL(/\/admin/);
    await expect(p.getByRole("tab", { name: "Users" })).toHaveCount(0);
    for (const path of ["/api/admin/users", "/api/admin/system", "/api/admin/proxy-check", "/api/admin/backups", "/api/admin/audit"]) {
      expect((await other.request.get(path)).status(), path).toBe(403);
    }
    expect((await other.request.post("/api/admin/system/integrity-check", { data: {} })).status()).toBe(403);
  } finally {
    await other.close();
  }
});

test("signed out with something typed: sign in over it, and it is still there", async ({ browser }, info) => {
  const other = await newContext(browser, info.project.use);
  try {
    const p = await other.newPage();
    watch(p);
    await signIn(p, bob); // no second step, so one sign-in box
    await p.goto("/vehicles?new=1");
    const form = p.getByRole("dialog", { name: "Add vehicle" });
    await form.getByLabel("Year").fill("2011");
    await form.getByLabel("Make").fill("E2E");
    await form.getByLabel("Model").fill("Keptwords");
    await other.clearCookies();
    await form.getByRole("button", { name: "Add vehicle" }).click();
    const cover = p.getByRole("dialog", { name: "Sign in again" });
    await expect(cover).toBeVisible();
    await p.keyboard.press("Escape");
    await p.keyboard.press("Escape");
    await expect(cover).toBeVisible(); // Escape never uncovers the page
    await cover.getByLabel("Password", { exact: true }).fill(bob.password);
    await cover.getByRole("button", { name: "Sign in", exact: true }).click();
    await expect(cover).toBeHidden();
    await expect(form.getByLabel("Model")).toHaveValue("Keptwords");

    // Giving it up ends on the sign-in page, without the entries.
    await other.clearCookies();
    await form.getByRole("button", { name: "Add vehicle" }).click();
    await expect(cover).toBeVisible();
    await cover.getByRole("button", { name: "Discard it and sign out" }).click();
    await expect(p.getByLabel("Username")).toBeVisible();
    await expect(p.getByText("Keptwords")).toHaveCount(0);
  } finally {
    await other.close();
  }
});

test("create a report", async () => {
  await page.goto("/reports/new");
  await page.getByLabel("Name").fill("E2E monthly");
  // The preview is laid out like the email. Phones open it in a dialog.
  if (phone) await page.getByRole("button", { name: "Preview" }).click();
  await expect(page.getByText("E2E monthly").last()).toBeVisible();
  await expect(page.getByText("Total spend").filter({ visible: true }).first()).toBeVisible();
  if (phone) await page.keyboard.press("Escape");
  await page.getByRole("button", { name: "Create report" }).click();
  await page.goto("/reports");
  await expect(page.getByText("E2E monthly").first()).toBeVisible();
});

test("back up now", async () => {
  await page.goto("/admin");
  await tab("Backup").click();
  await page.getByRole("button", { name: "Back up now" }).click();
  // Signed in minutes ago with a password, so no step-up prompt is expected.
  await expect(page.getByRole("button", { name: /^Download (drivestead|vet)-/ })).toBeVisible({ timeout: 60_000 });
  // With no storage set up yet the cloud settings start open, and can be hidden.
  await expect(page.getByLabel("Endpoint")).toBeVisible();
  await page.getByRole("button", { name: "Hide settings" }).click();
  await expect(page.getByLabel("Endpoint")).toBeHidden();
});

test("system page totals and integrity check", async () => {
  await page.goto("/admin");
  await tab("System").click();
  const row = (/** @type {string} */ label) => page.locator(`dt:text-is("${label}") + dd`);
  await expect(row("Vehicles")).toHaveText("2");
  await expect(row("Fill-ups")).toHaveText("2");
  await expect(row("Users")).toHaveText("2");
  await expect(row("Saved backups")).toHaveText("1");
  await page.getByRole("button", { name: "Check integrity" }).click();
  await expect(page.getByText("No problems found")).toBeVisible();
});

test("reverse proxy check page", async () => {
  await page.goto("/admin");
  await tab("Reverse Proxy").click();
  await expect(page.getByText("Your IP", { exact: true })).toBeVisible();
});

test("insights: year in review and fuel prices", async () => {
  await page.goto(`/fuel/new?vehicle=${sharedId}`);
  await page.getByLabel(/^Odometer/).fill("1600");
  await page.getByLabel(/^Gallons/).fill("10");
  await page.getByLabel(/^Price per/).fill("3.40");
  await page.getByLabel(/^Station/).fill("E2E Fuel Stop");
  await page.getByRole("button", { name: /^Save fill-up/ }).click();
  await expect(page).toHaveURL(new RegExp(`/vehicles/${sharedId}`));

  await page.goto("/insights");
  await expect(page.getByText("Spending by month")).toBeVisible();
  await expect(page.getByText("Where the money went")).toBeVisible();
  await expect(page.getByText("Biggest service costs")).toBeVisible();
  await tab("Fuel prices").click();
  await page.getByRole("button", { name: /E2E Fuel Stop/ }).click();
  await expect(page.getByText(/^Paid /)).toBeVisible();
});

test("maintenance history PDF", async () => {
  await openVehicle("Service");
  await page.getByRole("button", { name: "History PDF" }).click();
  await dialog().getByLabel("Include costs").check();
  // Phones may use the share sheet, which a headless browser doesn't have.
  const [download] = await Promise.all([
    page.waitForEvent("download"),
    dialog().getByRole("button", { name: "Create PDF" }).click(),
  ]);
  const chunks = [];
  for await (const c of await download.createReadStream()) chunks.push(c);
  expect(Buffer.concat(chunks).subarray(0, 5).toString()).toBe("%PDF-");
  await expect(dialog()).toBeHidden();
});

test("add a warranty to a service record and a whole vehicle", async () => {
  await openVehicle("Service");
  await page.getByRole("button", { name: "Add warranty" }).first().click();
  await dialog().getByLabel("What's covered").fill("E2E filter");
  await dialog().getByLabel("Ends on").fill("2099-01-31");
  await dialog().getByRole("button", { name: "Add warranty" }).click();
  await expect(dialog()).toBeHidden();
  await expect(page.getByText(/E2E filter: under warranty until/)).toBeVisible();

  await openVehicle("Warranties");
  await page.getByRole("button", { name: "Add warranty" }).click();
  await dialog().getByLabel("What's covered").fill("E2E powertrain");
  await dialog().getByLabel(/^Or at odometer/).fill("1650");
  await dialog().getByRole("button", { name: "Add warranty" }).click();
  await expect(dialog()).toBeHidden();
  await expect(page.getByText("Ending soon")).toBeVisible();

  await page.goto("/service?tab=warranties");
  await expect(page.getByText("E2E filter", { exact: true })).toBeVisible();
  await expect(page.getByText("E2E powertrain", { exact: true })).toBeVisible();
});

test("search finds records across vehicles", async () => {
  await page.getByRole("link", { name: "Search", exact: true }).click();
  await page.getByLabel("Search all vehicles").fill("fuel stop");
  await expect(page.getByText("1 match")).toBeVisible();
  await page.getByRole("link", { name: /Fill-up/ }).filter({ hasText: "E2E Fuel Stop" }).click();
  await expect(page).toHaveURL(new RegExp(`/vehicles/${sharedId}\\?tab=fuel`));
  await page.goBack();
  await expect(page.getByLabel("Search all vehicles")).toHaveValue("fuel stop");
});

test("tires: a set on the car, tread, a rotation and undo", async () => {
  await openVehicle("Tires");
  await page.getByRole("button", { name: "Add set" }).first().click();
  await dialog().getByLabel("Brand", { exact: true }).first().fill("Testtread");
  await dialog().getByLabel("Size", { exact: true }).first().fill("205/55R16");
  await dialog().getByLabel(/^Odometer/).fill("1600");
  await dialog().getByRole("button", { name: "Add set" }).click();
  await expect(dialog()).toBeHidden();
  await expect(page.getByRole("heading", { name: "On the car" })).toBeVisible();
  await page.getByRole("button", { name: "Log tread" }).first().click();
  await dialog().getByRole("button", { name: /^Save/ }).click();
  await expect(dialog()).toBeHidden();
  await expect(page.getByText("Tread measured", { exact: true })).toBeVisible();
  await page.getByRole("button", { name: "More" }).click();
  await page.getByRole("button", { name: "Rotate", exact: true }).click();
  await dialog().getByLabel(/^Odometer/).fill("1700");
  await dialog().getByRole("button", { name: "Save rotation" }).click();
  await expect(dialog()).toBeHidden();
  await expect(page.getByText("Rotated", { exact: true })).toBeVisible();
  await page.getByRole("button", { name: "Undo" }).click(); // the confirmation is accepted
  // The service record stays, and its positions can be filled in again.
  await expect(page.getByRole("button", { name: "Fill in positions" })).toBeVisible();
});

test("issues: note one with a photo, and close it with a service", async () => {
  await openVehicle("Issues");
  await page.getByRole("button", { name: "Add issue" }).click();
  // Nothing typed: it stays open and says which field.
  await dialog().getByRole("button", { name: "Add issue" }).click();
  await expect(dialog().getByText("Enter what is wrong")).toBeVisible();
  await dialog().getByLabel("What is wrong").fill("E2E squeak");
  await dialog().getByLabel("Priority").selectOption("high");
  await dialog().getByLabel("Photos").setInputFiles({ name: "squeak.png", mimeType: "image/png", buffer: await picture() });
  await dialog().getByRole("button", { name: "Add issue" }).click();
  await expect(dialog()).toBeHidden();
  await expect(page.getByRole("button", { name: "View photo of E2E squeak" })).toBeVisible();

  await page.goto("/");
  await page.getByRole("link", { name: /E2E squeak/ }).click();
  await expect(tab("Issues")).toHaveAttribute("aria-selected", "true");
  await page.getByRole("button", { name: "Mark fixed: E2E squeak" }).click();
  await dialog().getByRole("button", { name: "Log it now" }).click();
  await expect(dialog().getByLabel("E2E squeak")).toBeChecked();
  await expect(dialog().getByRole("radio", { name: "Repair" })).toBeChecked();
  await expect(dialog().getByLabel("Service", { exact: true }).locator("option").nth(2)).toBeAttached();
  await dialog().getByLabel("Service", { exact: true }).selectOption({ label: "Brake pads" });
  await dialog().getByRole("button", { name: "Log service" }).click();
  await expect(dialog()).toBeHidden();
  await expect(page.getByRole("heading", { name: "Fixed", exact: true })).toBeVisible();
  await expect(page.getByRole("link", { name: "Brake pads" })).toBeVisible();
  await page.goto("/");
  await expect(page.getByRole("link", { name: /E2E squeak/ })).toHaveCount(0);
});

test("repairs: marked in the service history, and filtered", async () => {
  await openVehicle("Service");
  const show = page.getByRole("group", { name: "Show" }), edit = page.getByRole("button", { name: "Edit service" });
  await expect(show).toBeVisible(); // the issue's repair, and the maintenance from before
  const all = await edit.count();
  await show.getByRole("button", { name: "Repairs" }).click();
  await expect(edit).toHaveCount(1);
  await expect(page.getByText("Repair", { exact: true })).toBeVisible();
  await show.getByRole("button", { name: "Maintenance" }).click();
  await expect(edit).toHaveCount(all - 1);
  await expect(page.getByText("Repair", { exact: true })).toHaveCount(0);
  await show.getByRole("button", { name: "All" }).click();

  // New records start as maintenance; an existing one can be changed.
  await page.getByRole("button", { name: "Log service" }).click();
  await expect(dialog().getByRole("radio", { name: "Maintenance" })).toBeChecked();
  await page.keyboard.press("Escape");
  await expect(dialog()).toBeHidden();
  const change = async (from, to) => {
    await show.getByRole("button", { name: from }).click();
    await edit.first().click();
    await dialog().getByText(to, { exact: true }).click();
    await dialog().getByRole("button", { name: "Save service" }).click();
    await expect(dialog()).toBeHidden();
  };
  await change("Maintenance", "Repair");
  await show.getByRole("button", { name: "Repairs" }).click();
  await expect(edit).toHaveCount(2);
  await change("Repairs", "Maintenance");
  await expect(edit).toHaveCount(1);
});

test("the timeline has every kind of record, and can be filtered", async () => {
  // Mileage needs readings on two days to be a line.
  await openVehicle("Service");
  await page.getByRole("button", { name: "Log service" }).click();
  await expect(dialog().getByLabel("Service", { exact: true }).locator("option").nth(2)).toBeAttached();
  await dialog().getByLabel("Service", { exact: true }).selectOption({ index: 1 });
  await dialog().getByLabel(/^Date/).fill(new Date(Date.now() - 30 * 86_400_000).toISOString().slice(0, 10));
  await dialog().getByLabel("Odometer").fill("900");
  await dialog().getByRole("button", { name: "Log service" }).click();
  await expect(dialog()).toBeHidden();

  await page.goto(`/vehicles/${sharedId}`);
  await page.getByRole("link", { name: /^Timeline/ }).click();
  await expect(tab("Timeline")).toHaveAttribute("aria-selected", "true");
  const list = page.locator("main li");
  await expect(list.filter({ hasText: "Fill-up" }).first()).toBeVisible();
  await expect(list.filter({ hasText: "Fixed: E2E squeak" })).toBeVisible();
  await page.getByRole("button", { name: "Issues", exact: true }).click();
  await expect(list.filter({ hasText: "Fill-up" })).toHaveCount(0);
  await expect(list.filter({ hasText: "E2E squeak" })).toHaveCount(2);
  await page.getByRole("button", { name: "All", exact: true }).click();
  await expect(list.filter({ hasText: "Fill-up" }).first()).toBeVisible();

  // A marker on the chart goes to its entry.
  const chart = page.getByRole("group", { name: /^Mileage from/ });
  await page.getByRole("button", { name: "Issues", exact: true }).click();
  await chart.getByRole("button", { name: /E2E squeak/ }).click();
  await expect(page.locator("a[data-entry]").filter({ hasText: "Issue noticed" })).toBeFocused();
  await page.getByRole("button", { name: "Fill-ups", exact: true }).click();
  await page.getByRole("button", { name: "Issues", exact: true }).click(); // fill-ups alone: the line without markers
  await expect(chart).toBeVisible();
  await expect(chart.getByRole("button")).toHaveCount(0);
  await page.getByRole("button", { name: "All", exact: true }).click();

  // With Insights hidden, it is a page of its own.
  const box = page.getByRole("checkbox", { name: "Insights", exact: true });
  await page.goto("/admin?tab=features");
  await box.click();
  await expect(box).not.toBeChecked();
  await page.goto("/");
  await openMenu(page);
  await (phone ? page.locator("details") : page.getByRole("banner")).getByRole("link", { name: "Timeline", exact: true }).click();
  await expect(page).toHaveURL(/\/timeline/);
  await expect(page.getByRole("heading", { name: "Timeline", exact: true })).toBeVisible();
  await page.goto("/admin?tab=features");
  await box.click();
  await expect(box).toBeChecked();
});

test("keyboard: page titles, the skip link and the tabs", async () => {
  await page.goto("/service");
  await expect(page).toHaveTitle(/^Service/);
  await page.goto(`/vehicles/${sharedId}`);
  await expect(page).toHaveTitle(/Sharedcar/);
  await page.keyboard.press("Tab");
  await page.getByRole("link", { name: "Skip to content" }).focus();
  await page.keyboard.press("Enter");
  await expect(page.locator("main")).toBeFocused();
  await tab("Overview").focus();
  await page.keyboard.press("ArrowRight");
  await expect(tab("Fuel")).toBeFocused();
  await page.keyboard.press("Enter");
  await expect(tab("Fuel")).toHaveAttribute("aria-selected", "true");
});

test("an admin hides features and brings them back", async () => {
  const box = (/** @type {string} */ name) => page.getByRole("checkbox", { name, exact: true });
  const nav = (/** @type {string} */ name) => phone
    ? page.locator("details").getByRole("link", { name, exact: true })
    : page.getByRole("banner").getByRole("link", { name, exact: true });
  const names = ["Reports", "Warranties", "Photos"];
  await page.goto("/admin");
  await tab("Features").click();
  await expect(page.getByRole("checkbox", { checked: true })).toHaveCount(10);
  for (const name of names) {
    await box(name).click();
    await expect(box(name)).not.toBeChecked();
  }

  await page.goto(`/vehicles/${sharedId}`);
  if (phone) await openMenu(page);
  await expect(nav("Insights")).toBeVisible();
  await expect(nav("Reports")).toHaveCount(0);
  await expect(tab("Documents")).toBeVisible();
  await expect(tab("Warranties")).toHaveCount(0);
  await expect(tab("Photos")).toHaveCount(0);
  await page.goto("/service");
  await expect(page.getByRole("button", { name: "Schedule service" })).toBeVisible();
  await expect(tab("Warranties")).toHaveCount(0);

  // Old links, such as a notification's, still open the page.
  await page.goto("/service?tab=warranties");
  await expect(page.getByText("Warranties is hidden from the menus")).toBeVisible();
  await expect(tab("Warranties")).toBeVisible();
  await page.goto("/reports");
  await expect(page.getByText("E2E monthly").first()).toBeVisible();
  await page.getByRole("link", { name: "Show it again" }).click();

  for (const name of names) {
    await box(name).click();
    await expect(box(name)).toBeChecked();
  }
  await page.goto("/service");
  await expect(tab("Warranties")).toBeVisible();
  if (phone) await openMenu(page);
  await expect(nav("Reports")).toBeVisible();
});

test("notification settings", async () => {
  // Turning them on needs a real push service, which this run can't reach.
  await page.goto("/settings");
  await tab("Preferences").click();
  // iPhone Safari offers push only to the app added to the Home Screen.
  if (!(webkit && phone)) await expect(page.getByRole("button", { name: "Turn on notifications" })).toBeEnabled();
  // Each tick is saved at once.
  const box = page.getByLabel("Warranty ending by push");
  await expect(box).toBeChecked();
  await box.click();
  await expect(box).not.toBeChecked();
  await page.reload();
  await tab("Preferences").click();
  await expect(page.getByLabel("Warranty ending by push")).not.toBeChecked();
  await expect(page.getByLabel("Warranty ending by email")).toBeChecked();
});

test("add a passkey and sign in with it", async () => {
  test.skip(webkit, "needs Chromium's pretend fingerprint reader");
  // A pretend fingerprint reader built into Chromium.
  const cdp = await context.newCDPSession(page);
  await cdp.send("WebAuthn.enable");
  await cdp.send("WebAuthn.addVirtualAuthenticator", {
    options: {
      protocol: "ctap2", transport: "internal", hasResidentKey: true,
      hasUserVerification: true, isUserVerified: true, automaticPresenceSimulation: true,
    },
  });
  await page.goto("/settings");
  await tab("Security").click();
  await page.getByRole("button", { name: "Add passkey" }).click();
  await dialog().getByLabel("Name (optional)").fill("E2E key");
  await dialog().getByLabel("Current password").fill(admin.password);
  await dialog().getByRole("button", { name: "Add passkey" }).click();
  await expect(dialog()).toBeHidden();
  await expect(page.getByText("Passkey added.")).toBeVisible();
  await expect(page.getByText("E2E key", { exact: true })).toBeVisible();

  await signOut(page);
  await page.getByRole("button", { name: "Sign in with a passkey" }).click();
  await expectSignedIn(page);

  await page.goto("/settings");
  await tab("Security").click();
  // Signing out other devices offers to remove passkeys; unticked, they stay.
  await page.getByRole("button", { name: "Sign out others" }).click();
  await dialog().getByLabel(/Also remove my passkeys \(1\)/).uncheck();
  await dialog().getByLabel("Confirm with your password").fill(admin.password);
  await dialog().getByRole("button", { name: "Sign out other devices" }).click();
  await expect(page.getByText(/Signed out \d+ other session/)).toBeVisible();
  await expect(page.getByRole("button", { name: "Remove E2E key" })).toBeVisible();
  await cdp.detach();
});

test("sign out other devices and remove a passkey, with the password", async ({ browser }, info) => {
  test.skip(webkit, "uses the passkey made above, which needs Chromium");
  const other = await newContext(browser, info.project.use);
  try {
    const p = await other.newPage();
    watch(p);
    await signIn(p, bob);
    await page.goto("/settings?tab=security");
    await page.getByRole("button", { name: "Remove E2E key" }).click();
    await dialog().getByLabel("Confirm with your password").fill("not the right passphrase");
    await dialog().getByRole("button", { name: "Remove passkey" }).click();
    await expect(dialog().getByText("incorrect password")).toBeVisible();
    await dialog().getByLabel("Confirm with your password").fill(admin.password);
    await dialog().getByRole("button", { name: "Remove passkey" }).click();
    await expect(dialog()).toBeHidden();
    await expect(page.getByRole("button", { name: "Remove E2E key" })).toHaveCount(0);

    await page.getByRole("button", { name: "Sign out others" }).click();
    await dialog().getByLabel("Confirm with your password").fill(admin.password);
    await dialog().getByRole("button", { name: "Sign out other devices" }).click();
    await expect(dialog()).toBeHidden();
    await expect(page.getByText(/^Signed out \d+ other session/)).toBeVisible();
    // Only the admin's own sessions end.
    await p.reload();
    await expectSignedIn(p);
  } finally {
    await other.close();
  }
});

test("change a username and password in their own windows", async ({ browser }, info) => {
  const other = await newContext(browser, info.project.use);
  try {
    const p = await other.newPage();
    watch(p);
    await signIn(p, bob);
    await p.goto("/settings");
    const window = p.getByRole("dialog");
    await p.getByRole("button", { name: "Change username" }).click();
    await window.getByLabel("Username").fill("e2e-robert");
    await window.getByLabel("Current password").fill("not the right passphrase");
    await window.getByRole("button", { name: "Save username" }).click();
    await expect(window.getByText("incorrect password")).toBeVisible();
    await window.getByLabel("Current password").fill(bob.password);
    await window.getByRole("button", { name: "Save username" }).click();
    await expect(window).toBeHidden();
    await expect(p.getByText("e2e-robert", { exact: true }).filter({ visible: true }).first()).toBeVisible();

    const next = password();
    await p.getByRole("button", { name: "Change password" }).click();
    await window.getByLabel("Current password").fill(bob.password);
    await window.getByLabel("New password", { exact: true }).fill(next);
    await window.getByLabel("Confirm new password").fill(next);
    await window.getByRole("button", { name: "Update password" }).click();
    await expect(window).toBeHidden();
    Object.assign(bob, { name: "e2e-robert", password: next });
  } finally {
    await other.close();
  }
  const again = await newContext(browser, info.project.use);
  try {
    const p = await again.newPage();
    watch(p);
    await signIn(p, bob);
  } finally {
    await again.close();
  }
});

test("a highlight color is saved with the account", async ({ browser }, info) => {
  const shown = (/** @type {import("@playwright/test").Page} */ p) => p.evaluate(() => document.documentElement.dataset.accent);
  // This test fakes a failed save, see webkit above.
  const other = await newContext(browser, { ...info.project.use, ...(webkit ? { serviceWorkers: /** @type {const} */ ("block") } : {}) });
  try {
    const p = await other.newPage();
    watch(p);
    await signIn(p, bob);
    await p.goto("/settings");
    const settingsTab = (/** @type {string} */ name) => p.getByRole("tab", { name, exact: true });
    const color = (/** @type {string} */ name) => p.getByRole("group", { name: "Highlight color" }).getByText(name, { exact: true });
    const fill = p.getByRole("link", { name: "Add fill-up" });
    const painted = () => fill.evaluate((b) => getComputedStyle(b).backgroundColor);
    const saved = p.getByText("Saved", { exact: true });

    await settingsTab("Preferences").click();
    await expect(p.getByLabel("Ink", { exact: true })).toBeChecked();
    const ink = await painted();
    // Saved as it is picked, and said aloud for a screen reader.
    await color("Teal").click();
    await expect.poll(painted).not.toBe(ink);
    await expect(saved).toBeVisible();
    await expect(p.getByRole("status").filter({ hasText: "Highlight color saved." })).toBeAttached();
    // One that can't be saved goes back, and says so.
    await p.route("**/api/account/preferences", (route) => route.abort());
    await color("Blue").click();
    await expect(p.getByRole("alert").filter({ hasText: "Highlight color was not saved." })).toBeVisible();
    await expect(p.getByLabel("Teal", { exact: true })).toBeChecked();
    await expect.poll(() => shown(p)).toBe("teal");
    await p.unroute("**/api/account/preferences");
    // A typed choice is saved on Enter, and a wrong one is marked.
    await p.getByLabel("Currency").fill("zz");
    await p.getByLabel("Currency").press("Enter");
    await expect(p.getByRole("alert").filter({ hasText: "Currency was not saved." })).toBeVisible();
    await p.getByLabel("Currency").fill("usd");
    await p.getByLabel("Currency").press("Enter");
    await expect(p.getByRole("alert")).toHaveCount(0);
    await color("Purple").click();
    await expect(p.getByRole("status").filter({ hasText: "Highlight color saved." })).toBeAttached();
    await expect(saved).toBeVisible();
    await p.reload();
    await expectSignedIn(p);
    expect(await shown(p)).toBe("purple");

    // It goes when you sign out, and comes back with the account.
    await signOut(p);
    await expect.poll(() => shown(p)).toBe("ink");
    await signIn(p, bob);
    await expect.poll(() => shown(p)).toBe("purple");
  } finally {
    await other.close();
  }
  // Nobody else's changes.
  await page.goto("/settings");
  await expectSignedIn(page);
  expect(await shown(page)).toBe("ink");
});

test("past imports are closed until opened, and can be undone", async () => {
  await page.goto("/settings");
  await tab("Data").click();
  await page.locator("#imp-source").selectOption("lubelogger");
  await page.locator("#imp-file").setInputFiles({ name: "e2e-fuel.csv", mimeType: "text/csv", buffer: Buffer.from(
    "Date,Odometer,FuelConsumed,Cost,FuelEconomy,IsFillToFull,MissedFuelUp,Notes,Tags,ExtraFields\n1/5/2024,310,8.2,28.70,0,True,False,,,\n") });
  await page.getByRole("button", { name: "Preview" }).click();
  await page.getByRole("button", { name: "Import 1 record" }).click();
  await expect(page.getByText(/^Imported 1 fill-up\./)).toBeVisible();
  const undo = page.getByRole("button", { name: "Undo", exact: true });
  await expect(page.getByText("Past imports (1)")).toBeVisible();
  await expect(undo).toBeHidden();
  await page.getByText("Past imports (1)").click();
  await expect(page.getByText("e2e-fuel.csv")).toBeVisible();
  await undo.click();
  // Still open, so the result is in view.
  await expect(page.getByText(/undone/)).toBeVisible();
});

test("the Service page has a box for each vehicle, which folds", async () => {
  for (const [model, title, days] of [["Sharedcar", "E2E late service", -400], ["Privatecar", "E2E later service", 400]]) {
    await page.goto("/service");
    await page.getByRole("button", { name: "Schedule service" }).click();
    const vehicle = await dialog().getByLabel("Vehicle").locator("option", { hasText: String(model) }).getAttribute("value");
    await dialog().getByLabel("Vehicle").selectOption(vehicle);
    await dialog().getByLabel("Title").fill(String(title));
    await dialog().getByLabel("Due", { exact: true }).selectOption("date");
    await dialog().getByLabel("Due date").fill(new Date(Date.now() + Number(days) * 864e5).toISOString().slice(0, 10));
    await dialog().getByRole("button", { name: "Add scheduled service" }).click();
    await expect(dialog()).toBeHidden();
  }
  const box = page.locator("details", { has: page.getByRole("heading", { name: /Sharedcar/ }) });
  await expect(box.getByText("E2E late service")).toBeVisible();
  await expect(box.getByText("E2E later service")).toHaveCount(0);
  await box.locator("summary").click();
  await expect(box.getByText("E2E late service")).toBeHidden();
  await expect(box.locator("summary").getByText("Past due")).toBeVisible();
  await expect(page.getByText("E2E later service")).toBeVisible();
});

test("a vehicle's schedule as a list, with the same buttons", async () => {
  await page.goto("/vehicles");
  await page.getByRole("link", { name: /Sharedcar/ }).first().click();
  await tab("Schedule").click();
  await page.getByRole("button", { name: "List view" }).click();
  const row = page.getByRole("listitem").filter({ hasText: "E2E late service" });
  await expect(row.getByText("Past due")).toBeVisible();
  await expect(row.getByText("One time")).toBeVisible();
  await expect(row.getByRole("button", { name: "Mark done" })).toBeVisible();
  await expect(row.getByRole("button", { name: "Delete E2E late service" })).toBeVisible();
  await row.getByRole("button", { name: "Edit E2E late service" }).click();
  await expect(dialog().getByLabel("Title")).toHaveValue("E2E late service");
  await page.keyboard.press("Escape");
  await page.reload();
  await expect(row).toBeVisible(); // the choice stays
  // Mark done opens the service form; the date alone can still be moved.
  await row.getByRole("button", { name: "Mark done" }).click();
  await expect(dialog().getByRole("heading", { name: "Log service" })).toBeVisible();
  await dialog().getByRole("button", { name: "Just mark it done, without a record" }).click();
  await dialog().getByRole("button", { name: "Mark done" }).click();
  await expect(dialog()).toBeHidden();
  await expect(row.getByRole("button", { name: "Mark done" })).toHaveCount(0);
  await page.getByRole("button", { name: "Grid view" }).click();
  await expect(row).toHaveCount(0);
});

test("Mark done logs the service it was for", async () => {
  await page.goto("/service");
  // The Service page logs one too, once the vehicle is chosen.
  await page.getByRole("button", { name: "Log service" }).click();
  await expect(dialog().getByLabel("Service", { exact: true })).toHaveCount(0);
  await dialog().getByLabel("Vehicle").selectOption({ label: PRIVATE });
  await expect(dialog().getByLabel("Service", { exact: true })).toBeVisible();
  await page.keyboard.press("Escape");
  await expect(dialog()).toBeHidden();

  const due = page.getByText("E2E later service");
  await expect(due).toBeVisible();
  // Not due yet, so it is one line until opened.
  await due.click();
  await page.locator("details", { has: page.getByRole("heading", { name: /Privatecar/ }) }).getByRole("button", { name: "Mark done" }).click();
  await expect(dialog().getByText(/Saving this marks E2E later service on/)).toBeVisible();
  await expect(dialog().getByLabel("Service", { exact: true }).locator("option").nth(2)).toBeAttached();
  await dialog().getByLabel("Service", { exact: true }).selectOption({ label: "Battery" });
  await dialog().getByLabel("Total cost").fill("120.00");
  // Save is in view without scrolling.
  await expect(dialog().getByRole("button", { name: "Log service" })).toBeInViewport({ ratio: 1 });
  await dialog().getByRole("button", { name: "Log service" }).click();
  await expect(dialog()).toBeHidden();
  await expect(due).toHaveCount(0);
  await page.goto("/vehicles");
  await page.getByRole("link", { name: /Privatecar/ }).first().click();
  await tab("Service").click();
  await expect(page.getByText("$120.00").first()).toBeVisible();
});

test("a preference hides archived vehicles", async () => {
  const name = "2015 E2E Oldtimer";
  await page.goto("/vehicles?new=1");
  await dialog().getByLabel("Year").fill("2015");
  await dialog().getByLabel("Make").fill("E2E");
  await dialog().getByLabel("Model").fill("Oldtimer");
  await dialog().getByRole("button", { name: "Add vehicle" }).click();
  await expect(page.getByRole("heading", { name: "E2E Oldtimer" })).toBeVisible();
  await page.getByRole("button", { name: "Edit vehicle" }).click();
  await dialog().getByLabel(/^Archived/).check();
  await dialog().getByRole("button", { name: "Save vehicle" }).click();
  await expect(dialog()).toBeHidden();

  const option = page.getByLabel("Vehicle filter").locator("option", { hasText: name });
  await page.goto("/");
  await expect(option).toHaveCount(1);
  await page.goto("/settings");
  await tab("Preferences").click();
  await page.getByLabel("Hide archived vehicles").check();
  await expect(page.getByText("Saved", { exact: true })).toBeVisible();
  await page.goto("/");
  await expect(page.getByLabel("Vehicle filter")).toBeVisible();
  await expect(option).toHaveCount(0);
  await page.goto("/vehicles");
  const old = page.getByRole("link", { name: new RegExp(name) });
  await expect(page.getByRole("link", { name: /Sharedcar/ })).toBeVisible();
  await expect(old).toBeHidden();
  await page.getByText("Archived (1)").click();
  await old.click();
  await expect(page.getByRole("heading", { name: "E2E Oldtimer" })).toBeVisible();
});

test("each user picks how the vehicles on Home look", async () => {
  const pick = async (style) => {
    await page.goto("/settings");
    await tab("Preferences").click();
    await page.getByLabel("Style", { exact: true }).selectOption(style);
    await expect(page.getByText("Saved", { exact: true })).toBeVisible();
    await page.goto("/");
    await expect(page.getByRole("heading", { name: "Spent in the last 12 months" })).toBeVisible();
  };
  const road = page.locator(".service-road").first();
  const table = page.getByRole("table").filter({ has: page.getByRole("columnheader", { name: "Vehicle" }) });
  await page.goto("/");
  await expect(road).toBeVisible();
  await pick("Table");
  await expect(table).toBeVisible();
  await expect(road).toHaveCount(0);
  await pick("Fuel economy bars");
  await expect(table).toHaveCount(0);
  await expect(page.getByRole("link", { name: /Last fill-up:/ }).first()).toBeVisible();
  await pick("Photos");
  await expect(page.getByRole("link", { name: /Last fill-up:/ }).locator("img, svg").first()).toBeVisible();
  await pick("Road");
  await expect(road).toBeVisible();
});

test("the main pages load", async () => {
  for (const path of ["/", "/vehicles", "/service", "/service?tab=warranties", "/search", "/reports", "/insights", "/insights?tab=timeline", "/settings"]) {
    await page.goto(path);
    await expect(page.getByRole("heading").first()).toBeVisible();
    if (phone) {
      const overflow = await page.evaluate(() => document.documentElement.scrollWidth - window.screen.width);
      expect(overflow, `page scrolls sideways at ${path}`).toBeLessThanOrEqual(1);
    }
  }
});
