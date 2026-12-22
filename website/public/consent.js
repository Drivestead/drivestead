// Analytics consent. Nothing third-party is requested unless the visitor
// accepts; declining, ignoring the banner, Global Privacy Control or Do Not
// Track all mean no analytics. The choice stays in this browser only.
(() => {
  "use strict";

  // Public by design: it appears in every page that loads the analytics script.
  const TOKEN = "d83e7b82e8ea459bac4a321879e4dff5";
  const BEACON = "https://static.cloudflareinsights.com/beacon.min.js";
  const KEY = "drivestead-consent";
  const MAX_AGE = 180 * 24 * 60 * 60 * 1000; // about six months

  const signal = navigator.globalPrivacyControl === true || navigator.doNotTrack === "1";
  let loaded = false;
  let banner = null;
  let opener = null;

  // Returns true, false, or null when there is no current choice.
  function stored() {
    try {
      const raw = localStorage.getItem(KEY);
      if (raw === null) return null;
      let value = null;
      try { value = JSON.parse(raw); } catch { /* treated as no choice */ }
      const age = value ? Date.now() - value.at : NaN;
      if (value && value.v === 1 && typeof value.analytics === "boolean" && age >= 0 && age < MAX_AGE) {
        return value.analytics;
      }
      localStorage.removeItem(KEY);
    } catch { /* storage blocked: ask again next time */ }
    return null;
  }

  function save(analytics) {
    try {
      localStorage.setItem(KEY, JSON.stringify({ v: 1, analytics, at: Date.now() }));
    } catch { /* storage blocked: the choice lasts for this page only */ }
  }

  function load() {
    if (loaded || signal) return;
    loaded = true;
    const script = document.createElement("script");
    script.type = "module";
    script.src = BEACON;
    script.setAttribute("data-cf-beacon", JSON.stringify({ token: TOKEN }));
    document.body.appendChild(script);
  }

  function element(tag, props, ...children) {
    const node = Object.assign(document.createElement(tag), props);
    node.append(...children);
    return node;
  }

  function button(label, onClick) {
    const node = element("button", { type: "button", className: "button" }, label);
    node.addEventListener("click", onClick);
    return node;
  }

  function icon() {
    const ns = "http://www.w3.org/2000/svg";
    const svg = document.createElementNS(ns, "svg");
    for (const [name, value] of [["viewBox", "0 0 24 24"], ["class", "consent-icon"], ["aria-hidden", "true"]]) {
      svg.setAttribute(name, value);
    }
    const path = document.createElementNS(ns, "path");
    path.setAttribute("d", "M4 20V11M10 20V4M16 20v-6M22 20H2");
    svg.append(path);
    return svg;
  }

  function reserveSpace() {
    const fixed = banner && getComputedStyle(banner).position === "fixed";
    const height = fixed ? window.innerHeight - banner.getBoundingClientRect().top + "px" : "";
    document.body.style.paddingBottom = height;
    document.documentElement.style.scrollPaddingBottom = height;
  }

  // Read out by screen readers once the banner has gone.
  const status = element("p", { className: "visually-hidden" });
  status.setAttribute("role", "status");
  document.body.append(status);

  function close() {
    if (!banner) return;
    banner.remove();
    banner = null;
    reserveSpace();
    const target = opener || document.querySelector("main");
    opener = null;
    if (target) target.focus({ preventScroll: true });
  }

  function choose(analytics) {
    save(analytics);
    if (analytics) load();
    close();
    status.textContent = analytics ? "Analytics accepted." : "Analytics declined.";
    // A script that is already running can only be stopped by reloading.
    if (!analytics && loaded) location.reload();
  }

  function show() {
    if (banner) banner.remove();
    const title = element("h2", { id: "consent-title", tabIndex: -1 }, "Analytics on this site");
    const more = element("a", { href: "/privacy.html#cookies" }, "Privacy and cookies");
    const text = element("p", {});
    const actions = element("div", { className: "consent-actions" });

    if (signal) {
      text.append("Your browser sends a Global Privacy Control or Do Not Track signal, so analytics stays off. ", more);
      actions.append(button("Close", close));
    } else {
      const current = stored();
      text.append("May we use Cloudflare Web Analytics to count visits and measure page speed? It sets no cookies and runs only if you accept. ", more);
      if (current !== null) text.append(element("strong", {}, current ? " You have accepted." : " You have declined."));
      actions.append(button("Accept", () => choose(true)), button("Decline", () => choose(false)));
    }

    banner = element("section", { className: "consent" }, element("div", { className: "consent-card" }, icon(), element("div", { className: "consent-text" }, title, text), actions));
    banner.setAttribute("aria-labelledby", "consent-title");
    const skip = document.querySelector(".skip");
    if (skip) skip.after(banner);
    else document.body.prepend(banner);
    reserveSpace();
    return title;
  }

  const main = document.querySelector("main");
  if (main) main.tabIndex = -1;

  for (const control of document.querySelectorAll("[data-privacy-choices]")) {
    control.hidden = false;
    control.addEventListener("click", () => {
      opener = control;
      show().focus();
    });
  }

  addEventListener("resize", reserveSpace);

  // Keep other open tabs in step with a change made in one of them.
  addEventListener("storage", (event) => {
    if (event.key !== KEY && event.key !== null) return;
    const current = stored();
    if (loaded && current !== true) location.reload();
    else if (current !== null) close();
  });

  const current = stored();
  if (current === true) load();
  else if (current === null && !signal) show();
})();
