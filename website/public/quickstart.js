// Opens the quick start in a pop-up. Its content is copied from the section on
// the page, so the commands are written once. Without JavaScript (or without
// <dialog>) the button is an ordinary link to that section.
(() => {
  "use strict";

  const section = document.getElementById("quick-start");
  const openers = document.querySelectorAll("[data-quickstart]");
  if (!section || !openers.length || !window.HTMLDialogElement) return;

  const element = (tag, props) => Object.assign(document.createElement(tag), props);
  const dialog = element("dialog", { className: "popup" });
  dialog.setAttribute("aria-labelledby", "popup-title");
  const body = element("div", { className: "popup-body" });
  const head = element("div", { className: "popup-head" });
  const close = element("button", { type: "button", className: "button", textContent: "Close" });
  close.addEventListener("click", () => dialog.close());
  head.append(element("h2", { id: "popup-title", textContent: "Quick start" }), close);
  body.append(head);
  for (const child of section.children) {
    if (child.tagName !== "H2" && !child.classList.contains("label")) body.append(child.cloneNode(true));
  }
  dialog.append(body);
  document.body.append(dialog);

  // A tap outside closes it. The press has to start outside too, so that
  // dragging a text selection past the edge doesn't.
  let pressedOutside = false;
  dialog.addEventListener("pointerdown", (event) => { pressedOutside = event.target === dialog; });
  dialog.addEventListener("click", (event) => {
    if (pressedOutside && event.target === dialog) dialog.close();
  });

  let opener = null;
  dialog.addEventListener("close", () => opener?.focus({ preventScroll: true }));
  for (const link of openers) {
    link.setAttribute("aria-haspopup", "dialog");
    link.addEventListener("click", (event) => {
      if (event.ctrlKey || event.metaKey || event.shiftKey) return;
      event.preventDefault();
      opener = link;
      dialog.showModal();
    });
  }
})();
