These components adapt [DatastarUI](https://github.com/coreycole/datastarui/tree/feb9af0c58ade31f8fefc1443b7e7e15ad413242/components) (button, card, checkbox, input, label, dialog, select, toast, themetoggle) to this module. `styles/theme.css` adapts its `static/css/theme.css`. See [LICENSE](LICENSE) for the MIT notice.

Changes from the source:

- One package instead of one package per component, and a plain class join (`cn`) instead of tailwind-merge: callers add only classes that do not conflict.
- `ThemeToggle` has three choices (Light, Dark, System) and uses `assets/theme.js`, not Datastar, so it also works on the sign-in page.
- `Toast` starts open, because the server renders it only for a one-time notice.
- `Badge` is not in DatastarUI; it uses the shadcn/ui badge classes with semantic tones.
- `Combobox` takes the trigger, listbox and option markup of the DatastarUI select and adds a filter field. Its options are links inside `<details>`, so it works without JavaScript; `assets/combobox.js` adds filtering and the keyboard model, because the select's inline `style` attribute and expressions are blocked by the CSP.
- `Dialog` makes the rest of the page `inert` while it is open (`assets/dialog.js`).
- `Checkbox` and `Select` are native controls with the DatastarUI classes: the source components need scripts and inline styles that the CSP blocks.
- The border of a field uses `--input` at 3:1 or more against the page and the card. The dark field fill is `bg-input/10` (source: `/30`) and the dark hover of the outline button is `input/20` (source: `/50`), so the fills stay as quiet as before with the stronger token.
