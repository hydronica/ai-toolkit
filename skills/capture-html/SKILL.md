---
name: capture-html
description: >-
  Capture a web page or a single on-page element (card, chart, table) as one PNG
  using the Cursor browser MCP (chrome-devtools). Full-page mode uses
  take_screenshot and scroll-stitch for lazy-loaded dashboards (Grafana). Element
  mode crops to one widget via in-browser html2canvas and saves to ~/Downloads.
  Use for screenshots, Jira/PR verification images, dashboard captures,
  capture_html, or capture-html.
disable-model-invocation: true
---

# Capture HTML

**Load:** Invoke **`@capture-html`**. Capture only. Do not edit the page, change filters, save dashboards, or log in.

Produces one PNG in **`~/Downloads/`**, suitable for attaching to a pull request, Jira ticket, or doc. Optionally **`cp`** the verified file into a repo path (for example `docs/<ticket>-verification/`) after capture; the MCP write path must still be `~/Downloads` first.

## Choose a mode

| Mode | When to use |
|------|-------------|
| **Full page** (default) | Whole dashboard, long report tab, PR preview of entire view |
| **Single element** (optional) | One card, table, or chart by title or CSS selector (ticket verification PNGs) |

If the user names a card title (for example “Month-to-Date Financial KPIs”) or asks for “this chart/table only”, use **single element**. Otherwise use **full page**.

## Policy (must follow)

- Use the **Cursor browser MCP** (`user-chrome-devtools`) only. Do not use Playwright, Puppeteer, or other headless browsers unless the user explicitly asks.
- **Composite in the browser** via `evaluate_script` and Canvas (`stitch_sections.js` or `capture_element.js`). Do not use Python, Pillow, ImageMagick, or other image libraries unless the user explicitly asks.
- Save output only to **`~/Downloads/`** from MCP (`take_screenshot` `filePath` or element download). Repo paths are rejected by MCP; copy locally after verify if needed.
- **Never enter credentials.** If the page shows a login screen, stop and ask the user to sign in in the MCP browser tab.
- Keep the **viewport size constant** for the whole run. Resizing or reloading in a loop resets rendering.
- Full page: do not loop on retries. Try one full-page capture, then switch to section capture.

---

## Shared setup (both modes)

1. **Select the page.** `list_pages`, then `select_page` with `bringToFront: true`. Lazy content does not paint in a background tab. If the tab is on the wrong URL, `navigate_page` with `type: url`.
2. **Set the viewport.** `resize_page` to `1600` x `1000`. Record it; use the same size for every capture in the run. If resize fails (“Restore window to normal state”), record `window.innerWidth` / `innerHeight` and continue without retrying resize in a loop.
3. **Wait for data.** `evaluate_script` waits about 10 seconds, then checks content:
   - **Full page:** count of `$` in `document.body.innerText`, or another signal the user gave.
   - **Element:** wait until the target is present and expected copy appears (for example specific column headers or a row label). Continue only when checks pass.

---

## Full page procedure

4. **Try one full-page capture.** `take_screenshot` with `fullPage: true`, `format: png`, and `filePath` set to an absolute `~/Downloads/<name>.png` path. Then `Read` the file.
   - Every section has content: done. Go to step 8.
   - Panels are blank: go to step 5.
5. **Measure the page.** `evaluate_script` returns:
   ```js
   () => ({
     pageH: Math.max(document.body.scrollHeight, document.documentElement.scrollHeight),
     viewportH: window.innerHeight,
     viewportW: window.innerWidth,
   })
   ```
6. **Capture sections.** Scroll positions are `0, step, 2*step, ...`, with `step = viewportH - 200` and the last position at `pageH - viewportH`. For each position:
   - `evaluate_script`: `window.scrollTo(0, y)`, then wait 3.5 seconds.
   - `take_screenshot` (viewport only, no `fullPage`) to `~/Downloads/<name>-part-<n>.png`.
   - Record `scrollY` with its file path.
   - `Read` the part. If it is blank, wait 6 more seconds and retake that part only.
7. **Stitch (browser Canvas).**
   1. **Encode sections.** For each part PNG, get base64 without line breaks:
      - macOS: `base64 -i "<path>" | tr -d '\n'`
      - Linux: `base64 -w0 "<path>"`
   2. **Register payload.** `evaluate_script` with `format: "script"`, `waitForStableDom: false`, assigning one JSON object to `window.__captureHtmlStitch`:
      ```js
      window.__captureHtmlStitch = {
        pageHeight: <pageH>,
        viewportWidth: 1600,
        viewportHeight: 1000,
        stickyTop: 170,
        sections: [
          { scrollY: 0, base64: "<part-1 base64>" },
          { scrollY: 800, base64: "<part-2 base64>" }
        ]
      };
      ```
      - `stickyTop: 170` skips the fixed header in every section after the first. Use `0` for pages without a fixed header.
      - Sections must be in strictly increasing `scrollY` order; the first must be `0`.
   3. **Composite.** `evaluate_script` with `format: "function"`, `waitForStableDom: false`, and `sourcePath` set to:
      - Installed: `"${HOME}/.cursor/skills/ai-toolkit/capture-html/scripts/stitch_sections.js"`
      - Repo clone: absolute path to `skills/capture-html/scripts/stitch_sections.js`
      Returns `{ width, height, scale, pngBase64 }`. On failure the script throws with `error: …`. Fix the input and rerun.
   4. **Write PNG.** Decode `pngBase64` to the final path (macOS example):
      ```bash
      printf '%s' '<pngBase64>' | base64 -D -o "${HOME}/Downloads/<name>.png"
      ```
      On Linux use `base64 -d` instead of `base64 -D`.

---

## Single element procedure (optional)

Use when the deliverable is **one widget**, not the full scrollable page.

4. **Optional: MCP element screenshot.** If you have a stable `uid` from a page snapshot and `take_screenshot` supports it, try that first with `filePath` under `~/Downloads/`. If the uid is missing or the shot includes the wrong region, continue to step 5.
5. **Register element payload.** `evaluate_script` with `format: "script"`, `waitForStableDom: false`:
   ```js
   window.__captureHtmlElement = {
     filename: "<name>.png",
     download: true,
     scale: 2,
     titleText: "Month-to-Date Financial KPIs",
     titleExact: true,
     preferTableRoot: true
   };
   ```
   - **`selector`**: use instead of `titleText` when the app has a stable `data-testid` or class.
   - **`titleText`**: matches a heading or label; `preferTableRoot: true` expands to the card that contains the table (typical report cards).
   - **`download: true`** (default): triggers a browser download to the MCP profile’s Downloads folder—preferred for large PNGs.
6. **Capture.** `evaluate_script` with `format: "function"`, `waitForStableDom: false`, and `sourcePath`:
   - Installed: `"${HOME}/.cursor/skills/ai-toolkit/capture-html/scripts/capture_element.js"`
   - Repo clone: absolute path to `skills/capture-html/scripts/capture_element.js`
   Returns `{ ok, width, height, method, downloaded, b64Len, pngBase64? }`.
7. **Locate the file.** With `download: true`, confirm on disk (path may be `~/Downloads/<filename>`):
   ```bash
   ls -la "${HOME}/Downloads/<name>.png"
   file "${HOME}/Downloads/<name>.png"
   ```
   Expect PNG magic `89504e470d0a1a0a`. If `pngBase64` was returned and there is no file, decode with `printf` as in full-page step 7.4.
8. **Optional repo copy.** After verify, copy into the project if the user asked:
   ```bash
   cp "${HOME}/Downloads/<name>.png" "/path/to/repo/docs/<ticket>-verification/<name>.png"
   ```

Do **not** stream multi-hundred-kB base64 through repeated `evaluate_script` slices unless download and `cp` both failed.

---

## Verify and report (both modes)

1. **`Read` the final PNG** and confirm content (headers, data, no blank panels).
2. Full page: delete `-part-*.png` part files only after the stitched image looks correct.
3. **Report** output path, pixel size, mode (full page vs element), `scale` if applicable, and any empty panels or missing data.

---

## Failure modes

| Symptom | Fix |
|---------|-----|
| Full-page capture has blank panels | Expected for lazy-loaded dashboards. Use section capture (full page step 5). |
| Sections are still blank after 6 more seconds | Panel may have no data for this filter. Check page text, then report. |
| `take_screenshot` path outside workspace roots | Use `~/Downloads/`. |
| `resize_page` fails | Continue at current viewport; record actual size. |
| Element mode: `no element with title` | Fix tab/filters; try `selector`; check exact vs partial `titleText`. |
| Element mode: zero size | `scrollIntoView` is run in script; wait longer for data, then retry. |
| Element `uid` not found | Use title/selector path (`capture_element.js`). |
| `html2canvas` load failed | Network blocked; try MCP viewport screenshot after scrolling the card into view. |
| Huge base64 / MCP timeout | Use `download: true` on `__captureHtmlElement`; verify file in `~/Downloads`. |
| Stitch throws gap or coverage error | Reduce scroll step or add a section (full page only). |
| Tab shows login | Stop; ask user to sign in in the MCP tab. Never type credentials. |

## Examples

**Full page:** Grafana dashboard, 2092px tall, 1600×1000 viewport, 170px sticky header—three scroll parts stitched to `~/Downloads/` at 2× scale.

**Single element:** Report tab → card titled “Month-to-Date Financial KPIs”, `preferTableRoot: true` → `~/Downloads/sig-9288-mtd-financial-kpis.png` at 3362×1440 (scale 2), then optional `cp` to `docs/sig-9288-verification/`.