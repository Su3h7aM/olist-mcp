These components adapt [DatastarUI](https://github.com/coreycole/datastarui/tree/feb9af0c58ade31f8fefc1443b7e7e15ad413242/components) (button, calendar, card, checkbox, dateinput, datepicker, dialog, input, label, select, themetoggle, toast) to this module. `styles/theme.css` adapts its `static/css/theme.css`. See [LICENSE](LICENSE) for the MIT notice.

Changes from the source:

- One package instead of one package per component, and a plain class join (`cn`) instead of tailwind-merge: callers add only classes that do not conflict.
- `ThemeToggle` has three choices (Light, Dark, System). Signed-in pages use a Datastar click action. Sign-in and signed-out 404 pages use a native POST form.
- `Toast` starts open, because the server renders it only for a one-time notice.
- `Badge` is not in DatastarUI; it uses the shadcn/ui badge classes with semantic tones.
- `Dialog` and `Modal` use the native `<dialog>` element instead of the library's overlay: `showModal` makes the page inert, traps focus, closes on Escape and returns focus, so no script file is needed. A dialog that the server sends open stays in the page when scripts or `showModal` are not available.
- `Progress` is the native `<progress>` element: the library bar needs an inline style, which the CSP blocks.
- `Notice` is not in DatastarUI: the one style of a warning, an icon and text.
- The dashboard uses [Solar Linear](solar/README.md) for its icons.
- `CheckMark` is not in DatastarUI: it draws a checked, mixed or empty box inside a button that stands for several checkboxes.
- `Radio` is not in DatastarUI: a native radio button in the style of `Checkbox`.
- `Checkbox` and `Select` are native controls with the DatastarUI classes: the source components need scripts and inline styles that the CSP blocks.
- `Input` can put a Solar icon or a field control inside its border. It reserves space for each one. The input keeps its ID, name and label.
- `DateTimeInput` adapts the DatastarUI single-month grid, picker and typed input. One text field holds the date and UTC time. A native popover opens from its calendar button and CSS places it. Datastar updates the UTC grid, lets the operator move with the arrow keys and copies the selection into the field on Done. The field works without JavaScript. Go validates the submitted value.
- `Time` is the one timestamp element. It carries RFC 3339 UTC metadata and a labeled UTC fallback. Datastar formats absolute values with the viewer's locale and time zone on a 24-hour clock. Relative text stays unchanged.
- The border of a field uses `--input` at 3:1 or more against the page and the card. The dark field fill is `bg-input/10` (source: `/30`) and the dark hover of the outline button is `input/20` (source: `/50`), so the fills stay as quiet as before with the stronger token.
