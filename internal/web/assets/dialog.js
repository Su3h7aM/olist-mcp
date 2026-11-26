// Makes every [data-dialog] behave as a modal. When its backdrop shows, the
// rest of the page becomes inert (no focus, no clicks, hidden from assistive
// technology), the page stops scrolling, focus moves to the [data-autofocus]
// control or else the first field, and Tab cycles inside the dialog. When it
// hides, the page comes back and focus returns to the control that opened it.
// Datastar opens and closes the dialog by toggling the "hidden" class on the
// backdrop.
(() => {
  const focusable =
    'a[href], button:not([disabled]), input:not([disabled]):not([type="hidden"]), select:not([disabled]), textarea:not([disabled]), [tabindex]:not([tabindex="-1"])';
  const opener = new WeakMap();
  const inerted = new WeakMap();
  let lastFocus = null;
  document.addEventListener("focusin", (event) => {
    if (!event.target.closest?.("[data-dialog]")) lastFocus = event.target;
  });

  const lock = (on) => {
    const root = document.documentElement;
    // The scrollbar disappears with overflow hidden; padding keeps the page
    // from shifting. CSSOM changes are allowed by the CSP, style attributes
    // are not.
    document.body.style.paddingRight = on ? `${window.innerWidth - root.clientWidth}px` : "";
    root.style.overflow = on ? "hidden" : "";
  };

  // Every sibling of the backdrop and of each of its ancestors, up to body,
  // becomes inert. Elements that were inert before stay so on close.
  const isolate = (backdrop) => {
    const changed = [];
    for (let node = backdrop; node && node !== document.body; node = node.parentElement) {
      for (const sibling of node.parentElement?.children ?? []) {
        if (sibling === node || sibling.inert || sibling.tagName === "SCRIPT") continue;
        sibling.inert = true;
        changed.push(sibling);
      }
    }
    inerted.set(backdrop, changed);
  };
  const release = (backdrop) => {
    for (const el of inerted.get(backdrop) ?? []) el.inert = false;
    inerted.delete(backdrop);
  };

  const items = (dialog) => [...dialog.querySelectorAll(focusable)].filter((el) => el.offsetParent !== null);

  const opened = (dialog) => {
    opener.set(dialog, lastFocus);
    isolate(dialog.parentElement);
    lock(true);
    const field = dialog.querySelector('[aria-invalid="true"]') || dialog.querySelector("[data-autofocus]") || dialog.querySelector("input:not([type=hidden]):not([disabled])");
    (field || items(dialog)[0] || dialog).focus();
  };

  const closed = (dialog) => {
    release(dialog.parentElement);
    if (!document.querySelector("[data-dialog]:not(.hidden *)")) lock(false);
    const back = opener.get(dialog);
    if (back?.isConnected) back.focus();
  };

  const watch = (dialog) => {
    const backdrop = dialog.parentElement;
    let open = !backdrop.classList.contains("hidden");
    if (open) opened(dialog);
    new MutationObserver(() => {
      const now = !backdrop.classList.contains("hidden");
      if (now === open) return;
      open = now;
      (now ? opened : closed)(dialog);
    }).observe(backdrop, { attributes: true, attributeFilter: ["class"] });
  };

  document.addEventListener("keydown", (event) => {
    if (event.key !== "Tab") return;
    const dialog = document.querySelector("[data-dialog]:not(.hidden *)");
    if (!dialog) return;
    const list = items(dialog);
    if (list.length === 0) {
      event.preventDefault();
      return;
    }
    const first = list[0];
    const last = list[list.length - 1];
    if (!dialog.contains(document.activeElement)) {
      event.preventDefault();
      first.focus();
    } else if (event.shiftKey && document.activeElement === first) {
      event.preventDefault();
      last.focus();
    } else if (!event.shiftKey && document.activeElement === last) {
      event.preventDefault();
      first.focus();
    }
  });

  const start = () => document.querySelectorAll("[data-dialog]").forEach(watch);
  if (document.readyState === "loading") document.addEventListener("DOMContentLoaded", start);
  else start();
})();
