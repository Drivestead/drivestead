// Adds a Copy button to terminal blocks. It stores nothing and sends nothing;
// without JavaScript the commands are still there to select.
(() => {
  "use strict";

  for (const block of document.querySelectorAll(".terminal")) {
    const code = block.querySelector("code");
    const button = Object.assign(document.createElement("button"), { type: "button", className: "copy", textContent: "Copy" });
    const status = Object.assign(document.createElement("span"), { className: "visually-hidden" });
    status.setAttribute("role", "status");
    let timer;

    button.addEventListener("click", async () => {
      let message;
      try {
        await navigator.clipboard.writeText(code.textContent + "\n");
        message = "Copied";
      } catch {
        // No clipboard access: select the text so it can be copied by hand.
        getSelection().selectAllChildren(code);
        message = "Selected";
      }
      button.textContent = message;
      status.textContent = message;
      clearTimeout(timer);
      timer = setTimeout(() => {
        button.textContent = "Copy";
        status.textContent = "";
      }, 2000);
    });

    block.querySelector(".terminal-bar").append(button, status);
  }
})();
