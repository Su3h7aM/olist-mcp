// Drives every [data-combobox] (components/combobox.templ). Opening the list
// shows the filter field and focuses it. Typing filters the options; the
// arrow keys, Home and End move the highlight without leaving the page;
// Enter or a click opens the highlighted link; Escape, Tab out or a click
// outside closes the list. After an option opens a page, focus starts on its
// [data-focus-heading].
(() => {
  const focusKey = "combobox-focus";

  const setUp = (root) => {
    const details = root.querySelector("[data-combobox-details]");
    const summary = details.querySelector("summary");
    const filter = details.querySelector("[data-combobox-filter]");
    const empty = details.querySelector("[data-combobox-empty]");
    const options = [...details.querySelectorAll('[role="option"]')];
    filter.hidden = false;
    for (const option of options) option.querySelector("a").tabIndex = -1;

    const visible = () => options.filter((option) => !option.hidden);
    let active = null;
    const highlight = (option) => {
      active?.querySelector("a").removeAttribute("data-active");
      active = option;
      if (option) {
        option.querySelector("a").setAttribute("data-active", "");
        filter.setAttribute("aria-activedescendant", option.id);
        option.scrollIntoView({ block: "nearest" });
      } else {
        filter.removeAttribute("aria-activedescendant");
      }
    };
    const apply = () => {
      const query = filter.value.trim().toLowerCase();
      for (const option of options) option.hidden = query !== "" && !option.dataset.filter.includes(query);
      const shown = visible();
      empty.hidden = shown.length > 0;
      if (!shown.includes(active)) highlight(shown[0] ?? null);
    };
    const close = (focusTrigger) => {
      details.open = false;
      if (focusTrigger) summary.focus();
    };
    const go = (option) => {
      try {
        sessionStorage.setItem(focusKey, "1");
      } catch {}
      window.location.assign(option.querySelector("a").href);
    };

    // The toggle event comes a task after details opens, so a key typed at
    // once would be lost; a keyboard open prepares the list right away.
    let prepared = false;
    const prepare = () => {
      if (prepared) return;
      prepared = true;
      filter.value = "";
      apply();
      highlight(options.find((option) => option.getAttribute("aria-selected") === "true") ?? options[0] ?? null);
      filter.focus();
    };
    details.addEventListener("toggle", () => {
      if (details.open) prepare();
      else prepared = false;
    });
    summary.addEventListener("keydown", (event) => {
      const opens = event.key === "ArrowDown" || event.key === "ArrowUp" || (!details.open && (event.key === "Enter" || event.key === " "));
      if (!opens) return;
      event.preventDefault();
      details.open = true;
      prepare();
    });
    filter.addEventListener("input", apply);
    filter.addEventListener("keydown", (event) => {
      const shown = visible();
      const at = shown.indexOf(active);
      const move = { ArrowDown: at + 1, ArrowUp: at - 1, Home: 0, End: shown.length - 1 }[event.key];
      if (move !== undefined) {
        event.preventDefault();
        if (shown.length > 0) highlight(shown[Math.min(Math.max(move, 0), shown.length - 1)]);
      } else if (event.key === "Enter") {
        event.preventDefault();
        if (active) go(active);
      } else if (event.key === "Escape") {
        event.preventDefault();
        event.stopPropagation();
        close(true);
      }
    });
    for (const option of options) {
      option.addEventListener("pointermove", () => highlight(option));
      option.querySelector("a").addEventListener("click", (event) => {
        if (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
        event.preventDefault();
        go(option);
      });
    }
    root.addEventListener("focusout", (event) => {
      if (details.open && !root.contains(event.relatedTarget)) close(false);
    });
    document.addEventListener("pointerdown", (event) => {
      if (details.open && !root.contains(event.target)) close(false);
    });
  };

  const start = () => {
    document.querySelectorAll("[data-combobox]").forEach(setUp);
    let focus = false;
    try {
      focus = sessionStorage.getItem(focusKey) === "1";
      sessionStorage.removeItem(focusKey);
    } catch {}
    if (focus) document.querySelector("[data-focus-heading]")?.focus();
  };
  if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", start);
  else start();
})();
