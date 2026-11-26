// Applies the theme before the first paint and drives the theme control.
// The choice is "light", "dark" or "system" (the default); "system" follows
// prefers-color-scheme and reacts when the OS setting changes.
(() => {
  const key = "theme";
  const media = window.matchMedia("(prefers-color-scheme: dark)");
  const choice = () => {
    try {
      const value = localStorage.getItem(key);
      return value === "light" || value === "dark" ? value : "system";
    } catch {
      return "system";
    }
  };
  const apply = () => {
    const current = choice();
    const dark = current === "dark" || (current === "system" && media.matches);
    document.documentElement.classList.toggle("dark", dark);
    document.documentElement.dataset.theme = current;
    for (const button of document.querySelectorAll("[data-theme-choice]")) {
      button.setAttribute("aria-pressed", String(button.dataset.themeChoice === current));
    }
  };
  apply();
  media.addEventListener("change", apply);
  window.addEventListener("storage", (event) => event.key === key && apply());
  document.addEventListener("DOMContentLoaded", apply);
  document.addEventListener("click", (event) => {
    const button = event.target instanceof Element && event.target.closest("[data-theme-choice]");
    if (!button) return;
    try {
      if (button.dataset.themeChoice === "system") localStorage.removeItem(key);
      else localStorage.setItem(key, button.dataset.themeChoice);
    } catch {}
    apply();
    button.closest("details")?.removeAttribute("open");
  });
})();
