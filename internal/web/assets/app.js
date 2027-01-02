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
  colours();
  copyButtons();
  review();
  work();
});

// colours changes them at once, without a new page, which would lose a typed text.
function colours() {
  const form = document.querySelector("[data-look-form]");
  form?.addEventListener("submit", (event) => {
    event.preventDefault();
    const chosen = event.submitter.value;
    document.documentElement.dataset.look = chosen;
    for (const button of form.querySelectorAll("button")) button.setAttribute("aria-pressed", button.value === chosen);
    // If this fails, the choice lasts as long as the page.
    fetch(form.action, {
      method: "POST",
      body: new URLSearchParams({ look: chosen }),
      redirect: "manual",
      keepalive: true,
    }).catch(() => {});
  });
}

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
  counter(text);
  guard(text);
  shortcuts(text);
  reach();
}

// reach scrolls the suggestion to the top when its buttons would be below the screen. Autofocus
// alone does not scroll to a heading that is already in view.
function reach() {
  const actions = document.querySelector(".review .actions");
  if (actions.getBoundingClientRect().bottom > innerHeight) document.querySelector(".review .now").scrollIntoView();
}

function counter(text) {
  const shown = document.querySelector("[data-count]");
  const told = document.querySelector("[data-over]");
  let over = false;
  const count = () => {
    const n = [...text.value].length; // characters, as the server counts them
    const now = n > Number(text.dataset.limit);
    shown.textContent = n + " characters. " + (now ? "Too long. " : "");
    shown.className = now ? "missing" : "";
    if (now !== over) told.textContent = now ? "Too long." : ""; // said once, when crossed
    over = now;
  };
  text.addEventListener("input", count);
  count();
}

// guard asks before a typed text is left behind. Sending the form is not leaving it.
function guard(text) {
  const was = text.form.elements.shown.value.replaceAll("\r\n", "\n");
  const warn = (event) => {
    if (text.value === was) return;
    event.preventDefault();
    event.returnValue = "";
  };
  window.addEventListener("beforeunload", warn);
  text.form.addEventListener("submit", () => window.removeEventListener("beforeunload", warn));
  window.addEventListener("pageshow", (event) => {
    if (event.persisted) window.addEventListener("beforeunload", warn);
  });
}

function shortcuts(text) {
  const option = document.querySelector("[data-shortcuts]");
  const box = option.querySelector("input");
  const hints = () => {
    for (const hint of document.querySelectorAll("kbd")) hint.hidden = !box.checked;
  };
  box.addEventListener("change", () => {
    hints();
    // If this fails, the choice lasts as long as the page.
    fetch(option.dataset.shortcuts, {
      method: "POST",
      body: new URLSearchParams({ on: box.checked ? "1" : "0" }),
      redirect: "manual",
      keepalive: true,
    }).catch(() => {});
  });
  option.hidden = false;
  hints();
  document.addEventListener("keydown", (event) => {
    if (!box.checked || event.ctrlKey || event.altKey || event.metaKey || event.repeat) return;
    if (event.target.closest("input:not([type=checkbox]), textarea, select, [contenteditable]")) return;
    const pressed = event.key.toLowerCase();
    const button = document.querySelector(`[data-key="${CSS.escape(pressed)}"]`);
    if (!button && pressed !== "e") return;
    event.preventDefault();
    if (button) button.click();
    else text.focus();
  });
  text.addEventListener("keydown", (event) => {
    if (event.key === "Escape" && !event.isComposing) document.querySelector(".review h2").focus();
  });
}

// work keeps the strip, and the page of the work, up to date.
function work() {
  const panel = document.querySelector("[data-work]");
  const strip = document.querySelector("[data-strip]");
  const root = panel || strip;
  let id = Number(root?.dataset.id);
  if (!id) return;
  const put = (within, selector, value) => {
    const found = within?.querySelector(selector);
    if (found && found.textContent !== String(value)) found.textContent = value;
  };
  const say = (line) => {
    put(strip, "[data-line]", line);
    put(strip, "[data-left]", "");
    put(panel, "[data-line]", line);
    put(panel, "[data-left]", "");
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

  // The end of the work: said once, on a page that is not reloaded for it.
  const ended = (line) => {
    say(line);
    strip?.querySelector(".busy")?.remove();
    put(document, "[data-ended]", line);
  };

  const poll = async () => {
    let now;
    try {
      const res = await fetch(root.dataset.status, { cache: "no-store" });
      if (!res.ok) throw new Error(String(res.status));
      now = await res.json();
    } catch {
      say("The app does not answer. Is altsheet serve still running? If it was started again, open the new address. Trying again.");
      setTimeout(poll, 5000);
      return;
    }
    if (now.id !== id && now.running && !panel) {
      // Other work has started since. The strip goes on with that, without a reload, which
      // would lose a typed text.
      id = now.id;
      strip.querySelector("a").href = root.dataset.status.replace("/work/status", now.path);
    }
    if (now.id !== id || (panel && !now.running)) {
      if (panel) location.reload(); // the page of the work then shows how it ended
      else ended("That work has ended.");
      return;
    }
    if (!now.running) {
      ended(now.line);
      return;
    }
    put(strip, "[data-line]", now.line);
    put(strip, "[data-left]", now.left);
    if (panel) {
      // The first count replaces the bar that only says "busy".
      const bar = panel.querySelector("progress");
      if (now.total && bar) {
        bar.max = now.total;
        bar.value = now.done;
        bar.setAttribute("aria-label", bar.dataset.label || "Places done");
        panel.querySelector("[data-reading]")?.remove();
      }
      put(panel, "[data-line]", now.line);
      put(panel, "[data-file]", now.file);
      panel.querySelector("[data-now]")?.toggleAttribute("hidden", !now.file);
      put(panel, "[data-left]", now.left);
      put(panel, "[data-added]", now.added);
      put(panel, "[data-failed]", now.failed);
      failures(now);
      announce(now);
    }
    setTimeout(poll, 1500);
  };
  poll();
}
