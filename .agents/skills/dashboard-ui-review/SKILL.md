---
name: dashboard-ui-review
description: How to verify and review a dashboard UI change (internal/web) before you report done or approve it - run the demo, check the rendered result with measurements, keyboard and themes, and run a blind review when the coordinator asks. Use after dashboard-ui rules are applied.
---

# Dashboard UI review

Unit tests, the gate and bounding-box numbers do not prove that a page looks right. Both implementers and reviewers MUST run the live demo in a real browser, capture screenshots of every changed surface and interactive state, and **visually inspect the PNG files** (read the image files directly with your file-reading/vision tool) before reporting done or approving. Do not rely on code reading or `report.json` alone. Fix every visual defect you see (misplaced popovers, clipping, dead whitespace, awkward wrapping, misalignment, poor hierarchy), then capture and inspect the screenshots again.

## Run the demo

```sh
GATEWAY_DEMO_PORT=8811 scripts/dashboard-demo   # prints URL, test user and password; Ctrl+C stops it and removes its PostgreSQL
```

- It seeds an account in every state. When you add a state or a page, add seed data for it in `tests/dashboarddemo` so that reviewers can reach it.
- Use your own port per agent. Stop the demo and check that no process, port or container of yours is left.
- The database container of a demo is `olist-dashboard-demo-postgres-<port>`. A container with that name belongs to a running demo, maybe the one of the developer: it is not a leftover. Remove only the container of your port. If a start fails because the name is in use, check for a demo on that port first.
- To keep a demo running for the developer after your turn ends, run it as its own user unit; a background process in the agent's shell is killed with the agent session:
  `systemd-run --user --unit=olist-dashboard-demo --working-directory="$PWD" --setenv=GATEWAY_DEMO_PORT=8787 --setenv=PATH="$PATH" --setenv=HOME="$HOME" sh -c 'exec scripts/dashboard-demo > .agents/scratch/<issue>/demo.log 2>&1'`
  Stop it with `systemctl --user stop olist-dashboard-demo`.

## Check

Use headless Chromium (`/usr/bin/chromium`) with Playwright (or an interactive browser session if available). Save screenshots and a `report.json` with the numbers in `.agents/scratch/<issue>/`.

**Mandatory visual inspection:**
- Capture full-page and element/dialog screenshots of every changed surface in both **default** and **interactive** states: open dialogs, open popovers/pickers (at top and after scrolling the container), expanded disclosures/previews, validation error states, and empty/populated states.
- Capture at least phone (`390px`) and desktop (`1280px` or `1440px`) widths in both **light** and **dark** themes.
- **Open and visually inspect every captured PNG file** with your image/file reader. Explicitly check for: misplaced or detached popovers, clipped panels, excessive empty whitespace, misaligned labels/controls, broken wrapping, and cramped or noisy layouts.
- Never approve a UI change or mark an issue done without listing the exact screenshot paths you visually inspected and what you saw in them.

1. **Widths:** 390, 639, 640, 1024, 1440, 1920, 2560 px, on every list, every form page and a dialog. No horizontal scroll, columns readable at each width, the maximum width of each page type. Compare 639 and 640: no element may move or resize across the `sm` breakpoint unless the arrangement is meant to change (rule: sizes are fixed, breakpoints change arrangement).
2. **Themes:** Light, Dark and System (emulate `prefers-color-scheme` both ways and switch it live). Reload: the choice persists. System also works with JavaScript off.
3. **No flash:** in each theme, with the system set both ways, on a first load, a reload and a switch of main tab: (a) block `dashboard.css` and sample the page color, which must already match the theme (this is what the browser can show while it waits); (b) with added network latency, record paint frames (CDP `Page.startScreencast`) and the requests: no frame in the other theme, every asset from the cache, the theme control painted once in its final state; (c) compare header and content positions between tabs, with a short and a long page: no jump. Headless Chromium keeps the old frame during a navigation, so (b) alone does not prove (a).
4. **Edges** (`getBoundingClientRect`): header brand left = card left; last header control right = right edge of a list; stacked action buttons share width and right edge; control heights are 40 px; each radius is the step of its role (compare the computed `border-radius` of surfaces, blocks, controls and small parts); header and card edges are the same on every tab.
5. **States:** every status, empty, error, failed attempt, disabled, long name (40+ characters), duplicate names, signed out, 404 signed in and out.
6. **Flows:** add, edit, rename (unchanged name keeps the button disabled), disable/enable, delete, authorize accept/deny, sign in (wrong, empty), sign out.
7. **Long lists:** scroll the access log and the audit page to the end on a phone and a desktop width: the next rows load without a page load or a repeated row, a filter applies to every loaded row, an appended row opens its dialog.
8. **Row detail:** for every list, open a row by click, Enter and Ctrl+click; the list, its filters and a running live view stay; the address changes and returns on close; a reload of the detail address shows the dialog over the list; Escape, Close and a backdrop click close it. Repeat the load with JavaScript off.
9. **Keyboard only:** Tab order follows the visual order; every tabbable element shows focus; a list filter narrows the rows; each dialog traps focus (Tab never reaches the page behind it), starts on the right element, closes on Escape and returns focus to its trigger.
10. **Contrast:** compute ratios for body text, muted text, badges and borders in both themes (text ≥ 4.5:1, borders ≥ 3:1).
11. **Console:** no errors and no CSP violations, except the expected ones you name.
12. **Text:** read every string on screen. Delete what repeats; replace jargon, slugs and codes.

Minimal measuring snippet:

```js
import { chromium } from 'playwright';
const b = await chromium.launch({ executablePath: '/usr/bin/chromium' });
for (const w of [390, 639, 640, 1024, 1440, 1920, 2560]) {
  const p = await b.newPage({ viewport: { width: w, height: 900 }, colorScheme: 'dark' });
  await p.goto(url);
  console.log(w, await p.evaluate(() => [...document.querySelectorAll('header, main [class*=rounded-xl], button, input')]
    .map(e => { const r = e.getBoundingClientRect(); return [e.tagName, Math.round(r.left), Math.round(r.right), Math.round(r.top), Math.round(r.height)]; })));
  await p.screenshot({ path: `${w}.png`, fullPage: true });
}
await b.close();
```

## Report

What you checked, the numbers that prove the alignment rules, screenshot paths, and every deviation from `dashboard-ui` with its reason. Say what you could not verify.

## Blind review (only when the coordinator asks)

For a new surface or a large redesign the coordinator can ask independent reviewers (different models and harnesses) for a blind score. Give each reviewer only: one sentence about the product, the demo command with its own port, the widths and themes above, a screenshot folder, and the bar from `dashboard-ui`. Never give earlier scores, earlier feedback or who built it. Ask for: score 1–10, APPROVE only at 8+ with nothing blocking real use, ranked issues (screen, problem, concrete fix, max 15), what works, screenshot paths. Every round is new and blind. Points that two or more reviewers report independently go first; the developer's own review always goes first of all. Final approval is the developer's visual inspection on a running demo.
