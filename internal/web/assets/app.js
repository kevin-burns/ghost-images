// Everything works without this script. It adds the copy button, the fallback for a picture, the
// count and the keys of the review, and live progress.
"use strict";

// Set up before the pictures are read, so that no failure is missed. The small copy gives way to
// the full file, and a picture that cannot be loaded to its name.
document.addEventListener("error", (event) => {
  const img = event.target;
  if (!(img instanceof HTMLImageElement)) return;
  if (img.dataset.full) {
    img.src = img.dataset.full;
    delete img.dataset.full;
    return;
  }
  const name = document.createElement("span");
  name.className = "noimg";
  name.textContent = img.dataset.name;
  img.replaceWith(name);
}, true);

document.addEventListener("DOMContentLoaded", () => {
  copyButtons();
  review();
  work();
});

function copyButtons() {
  for (const button of document.querySelectorAll("[data-copy-from]")) {
    if (!navigator.clipboard) continue;
    button.hidden = false;
    button.addEventListener("click", async () => {
      const told = document.querySelector("[data-copied]");
      try {
        await navigator.clipboard.writeText(document.getElementById(button.dataset.copyFrom).textContent);
        told.textContent = "Copied.";
      } catch {
        told.textContent = "Could not copy.";
      }
    });
  }
}

function review() {
  const text = document.querySelector("textarea[data-limit]");
  if (!text) return;
  const shown = document.querySelector("[data-count]");
  const count = () => {
    const n = [...text.value].length; // characters, as the server counts them
    shown.textContent = n + " characters. ";
    shown.className = n > Number(text.dataset.limit) ? "missing" : "";
  };
  text.addEventListener("input", count);
  count();
  document.addEventListener("keydown", (event) => {
    if (event.ctrlKey || event.altKey || event.metaKey || event.repeat) return;
    if (event.target.closest("input, textarea, select, [contenteditable]")) return;
    const button = document.querySelector(`[data-key="${CSS.escape(event.key.toLowerCase())}"]`);
    if (!button) return;
    event.preventDefault();
    button.click();
  });
}

// work keeps the strip, and the page of the work, up to date.
function work() {
  const panel = document.querySelector("[data-work]");
  const strip = document.querySelector("[data-strip]");
  const id = Number((panel || strip)?.dataset.id);
  if (!id) return;
  const put = (root, selector, value) => {
    const found = root?.querySelector(selector);
    if (found && found.textContent !== String(value)) found.textContent = value;
  };
  let quarter = -1;
  let failed = -1;

  // A screen reader hears the start, each quarter and the end, not every item.
  const announce = (now) => {
    const at = now.total ? Math.floor((4 * now.done) / now.total) : 0;
    if (at !== quarter) {
      quarter = at;
      put(panel, "[data-announce]", now.line);
    }
  };

  const failures = (now) => {
    if (now.failed === failed) return;
    failed = now.failed;
    const list = panel.parentElement.querySelector("[data-failures]");
    if (!list) return;
    list.replaceChildren(...(now.failures || []).map((f) => {
      const item = document.createElement("li");
      const file = document.createElement("span");
      file.className = "address";
      file.textContent = f.file;
      item.append(file, ": " + f.reason);
      return item;
    }));
    panel.parentElement.querySelector("[data-failures-title]").hidden = !failed;
  };

  const poll = async () => {
    let now;
    try {
      const res = await fetch("/work/status", { cache: "no-store" });
      if (!res.ok) return;
      now = await res.json();
    } catch {
      put(strip, "[data-line]", "The app does not answer. Is ghost-images serve still running?");
      put(panel, "[data-line]", "The app does not answer. Is ghost-images serve still running?");
      return;
    }
    if (now.id !== id) return;
    put(strip, "[data-line]", now.line);
    if (panel) {
      if (!now.running) {
        location.reload(); // the page of the work now shows how it ended
        return;
      }
      // The first count replaces the bar that only says "busy".
      const bar = panel.querySelector("progress");
      if (now.total && bar) {
        bar.max = now.total;
        bar.value = now.done;
        bar.setAttribute("aria-label", "Places done");
        panel.querySelector("[data-reading]")?.remove();
      }
      put(panel, "[data-line]", now.line);
      put(panel, "[data-file]", now.file);
      put(panel, "[data-left]", now.left);
      put(panel, "[data-added]", now.added);
      put(panel, "[data-failed]", now.failed);
      failures(now);
      announce(now);
    } else if (!now.running) {
      strip.querySelector(".busy")?.remove();
      return;
    }
    setTimeout(poll, 1500);
  };
  poll();
}
