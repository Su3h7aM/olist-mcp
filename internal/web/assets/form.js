// Form behavior that the CSP keeps out of inline scripts.
//
// form[data-validate]: before the form is sent (and before Datastar sees the
// submit), each field with required or pattern is checked. A failing field
// gets aria-invalid and its note line shows data-missing or data-mismatch in
// the problem style; focus goes to the first failing field. Typing in a field
// gives its hint back. The server checks the same rules with the same texts.
//
// form[data-warn-unsaved]: after an edit, leaving the page asks first, until
// the form is sent. data-dirty marks a form that the server sent back with
// values that are not saved. A dialog that holds such a form asks too, before
// it closes (Escape, its backdrop) or follows a data-leaves control.
(() => {
  const note = (field) => document.getElementById(`${field.id}-note`);

  const show = (field, message) => {
    const line = note(field);
    if (!line) return;
    if (!("hint" in line.dataset)) line.dataset.hint = line.textContent;
    line.textContent = message || line.dataset.hint;
    line.className = message ? line.dataset.problemClass : line.dataset.hintClass;
    line.hidden = line.textContent === "";
    if (line.hidden) field.removeAttribute("aria-describedby");
    else field.setAttribute("aria-describedby", line.id);
    if (message) field.setAttribute("aria-invalid", "true");
    else field.removeAttribute("aria-invalid");
  };

  const problem = (field) => {
    if (field.validity.valueMissing || (field.required && field.value.trim() === "")) return field.dataset.missing;
    if (field.validity.patternMismatch) return field.dataset.mismatch;
    return "";
  };

  const dirty = new WeakSet();

  document.addEventListener(
    "submit",
    (event) => {
      const form = event.target;
      if (form.matches("[data-validate]")) {
        let first = null;
        for (const field of form.querySelectorAll("input[required], input[pattern]")) {
          const message = problem(field);
          show(field, message);
          if (message && !first) first = field;
        }
        if (first) {
          event.preventDefault();
          event.stopImmediatePropagation();
          first.focus();
          return;
        }
      }
      dirty.delete(form);
      form.removeAttribute("data-dirty");
    },
    true,
  );

  document.addEventListener("input", (event) => {
    const field = event.target;
    const form = field.form;
    if (!form) return;
    if (form.matches("[data-warn-unsaved]")) dirty.add(form);
    if (form.matches("[data-validate]") && field.getAttribute("aria-invalid") === "true" && !problem(field)) show(field, "");
  });

  const unsaved = (root) =>
    [...root.querySelectorAll("form[data-warn-unsaved]")].some((form) => dirty.has(form) || form.hasAttribute("data-dirty"));

  const stay = (dialog) => unsaved(dialog) && !window.confirm("Leave without saving the changes?");

  // Capture runs before the handlers that close the dialog or replace its form.
  document.addEventListener(
    "click",
    (event) => {
      const target = event.target;
      const dialog = target.closest?.("dialog");
      if (!dialog || (target !== dialog && !target.closest("[data-leaves]"))) return;
      if (stay(dialog)) {
        event.preventDefault();
        event.stopImmediatePropagation();
      }
    },
    true,
  );

  document.addEventListener(
    "cancel",
    (event) => {
      if (stay(event.target)) event.preventDefault();
    },
    true,
  );

  window.addEventListener("beforeunload", (event) => {
    if (unsaved(document)) event.preventDefault();
  });
})();
