// A [data-copy] button copies the text of the element that the attribute
// names. The line named by data-copy-status says what happened. Without the
// clipboard (a plain HTTP address that is not loopback) it selects the text,
// so that the operator can copy it.
(() => {
  document.addEventListener("click", async (event) => {
    const button = event.target instanceof Element && event.target.closest("[data-copy]");
    if (!button) return;
    const source = document.getElementById(button.dataset.copy);
    const status = document.getElementById(button.dataset.copyStatus);
    if (!source) return;
    try {
      await navigator.clipboard.writeText(source.textContent.trim());
      if (status) status.textContent = "Copied.";
    } catch {
      window.getSelection().selectAllChildren(source);
      if (status) status.textContent = "Press Ctrl+C or ⌘C to copy the selected token.";
    }
  });
})();
