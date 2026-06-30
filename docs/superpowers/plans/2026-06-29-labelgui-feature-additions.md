# labelgui Feature Additions Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add five features to the `labelgui` WYSIWYG label designer — text placeholder (one label per row), copies, text styling (bold/italic/underline), auto-scale image to label bounds, and a tasteful UI refresh.

**Architecture:** Browser-only changes inside `wp9523a/internal/server/static/`. The browser already composites the document → dithers → rotates 90° → packs 1-bpp → POSTs one bitmap per label to the existing `POST /api/print`. Batch printing (placeholder rows, copies) is a **client-side loop of sequential `await`ed POSTs** over that unchanged endpoint — each POST runs the proven full `01→04→02→rows` sequence and blocks until the label finishes. No Go server, protocol, transport, or raster changes.

**Tech Stack:** Vanilla JS ES modules + HTML Canvas, no build step, no external/CDN assets, embedded via the existing `go:embed`. In-browser assertion harnesses (`raster.test.html`, `state.test.html`) verified headlessly, exactly as in Phase 6.

## Global Constraints

- **No Go server changes.** Only files under `wp9523a/internal/server/static/` are created or modified. `internal/server/*.go`, `internal/{protocol,transport,raster}`, and `cmd/labelgui` are untouched.
- **No new dependencies; no build step; no external/CDN assets.** Vanilla JS ES modules only; the app must work fully offline.
- **Preserve the preview==print invariant:** `drawElement` in `raster.js` is the single shared draw path for both the on-screen canvas and the offscreen rasterizer. Any styling change goes there so preview and print stay identical.
- **Placeholder run rule:** if any placeholder element has a non-empty `values` list, the run prints one label per row with `run = min(values.length)` across all non-empty placeholder lists (zip by row index). Copies is ignored during a placeholder run.
- **Copies rule:** the `copies` count applies **only** when no placeholder is present.
- **List parsing:** a placeholder value list splits on **newlines or commas**, trims each entry, and drops empties.
- **1-bpp raster format is unchanged:** 96 dots wide, MSB-first, bit 1 = burn.
- Tests run with the server up: `cd wp9523a && go run ./cmd/labelgui --no-open`, then load the `*.test.html` page and confirm `ALL PASS`. Build/embed sanity: `cd wp9523a && go build ./... && go vet ./...`.

---

### Task 1: Text styling (bold / italic / underline)

Add style fields to text elements and honor them in the shared draw path. Underline is drawn manually (canvas has no underline) as a filled rectangle under each line.

**Files:**
- Modify: `wp9523a/internal/server/static/state.js` (`addText`)
- Modify: `wp9523a/internal/server/static/raster.js` (`drawElement` text branch)
- Test: `wp9523a/internal/server/static/state.test.html`, `wp9523a/internal/server/static/raster.test.html`

**Interfaces:**
- Consumes: nothing new.
- Produces: text elements now carry `bold:boolean`, `italic:boolean`, `underline:boolean` (default `false`). `drawElement(ctx, e)` renders these. Later tasks (placeholder, props panel) rely on these fields existing on text and placeholder elements.

- [ ] **Step 1: Add failing assertions to `state.test.html`**

In `wp9523a/internal/server/static/state.test.html`, after the existing `addText` checks (after the `find returns element` line), add:

```js
const styled = addText(doc, 'styled');
check('text style defaults', styled.bold === false && styled.italic === false && styled.underline === false);
```

- [ ] **Step 2: Add failing assertions to `raster.test.html`**

In `wp9523a/internal/server/static/raster.test.html`, add a bit-counting helper just after the `check` function definition:

```js
function burnCount(b64) {
  return atob(b64).split('').reduce((n, c) => {
    let v = c.charCodeAt(0), k = 0;
    while (v) { k += v & 1; v >>= 1; }
    return n + k;
  }, 0);
}
```

Then, before the final `out.textContent += ...` summary line, add:

```js
const tBase = { widthDots: 96, lengthDots: 120,
  elements: [{ type: 'text', x: 4, y: 30, w: 112, h: 40, rot: 0, text: 'Hi', fontPx: 32, align: 'left', bold: false, italic: false, underline: false }] };
const plainBits = burnCount(rasterize(tBase).pixelsBase64);
const ulDoc = { ...tBase, elements: [{ ...tBase.elements[0], underline: true }] };
check('underline adds burn pixels', burnCount(rasterize(ulDoc).pixelsBase64) > plainBits);
const boldDoc = { ...tBase, elements: [{ ...tBase.elements[0], bold: true }] };
check('bold rasterizes 96 wide', rasterize(boldDoc).width === 96);
check('bold preserves height', rasterize(boldDoc).height === 120);
```

- [ ] **Step 3: Run both harnesses to verify the new checks fail**

Run: `cd wp9523a && go run ./cmd/labelgui --no-open` (in one shell), then load `http://localhost:8080/state.test.html` and `http://localhost:8080/raster.test.html`.
Expected: `state.test.html` shows `FAIL text style defaults`; `raster.test.html` shows `FAIL underline adds burn pixels` (underline not yet drawn).

- [ ] **Step 4: Add style fields to `addText` in `state.js`**

In `wp9523a/internal/server/static/state.js`, replace the `addText` body's element literal:

```js
export function addText(doc, text = 'Text') {
  const e = { id: ++doc.seq, type: 'text', x: 8, y: 8, w: 140, h: 40, rot: 0, text, fontPx: 28, align: 'left', bold: false, italic: false, underline: false };
  doc.elements.push(e);
  return e;
}
```

- [ ] **Step 5: Honor styles in `drawElement` in `raster.js`**

In `wp9523a/internal/server/static/raster.js`, replace the entire `if (e.type === 'text') { ... }` block with:

```js
  if (e.type === 'text') {
    ctx.fillStyle = '#000';
    ctx.textBaseline = 'top';
    const style = `${e.italic ? 'italic ' : ''}${e.bold ? 'bold ' : ''}`;
    ctx.font = `${style}${e.fontPx}px sans-serif`;
    const lineH = e.fontPx * 1.2;
    const ulH = Math.max(1, Math.round(e.fontPx / 12));
    e.text.split('\n').forEach((line, i) => {
      const wln = ctx.measureText(line).width;
      let x = 0;
      if (e.align === 'center') x = (e.w - wln) / 2;
      else if (e.align === 'right') x = e.w - wln;
      const y = i * lineH;
      ctx.fillText(line, x, y);
      if (e.underline && line.length) ctx.fillRect(x, y + e.fontPx, wln, ulH);
    });
  } else if (e.type === 'image' && e._img) {
```

(The trailing `} else if (e.type === 'image' && e._img) {` line is the existing next branch — keep the rest of the function unchanged.)

- [ ] **Step 6: Reload both harnesses and verify ALL PASS**

Reload `http://localhost:8080/state.test.html` and `http://localhost:8080/raster.test.html`.
Expected: both show `ALL PASS`.

- [ ] **Step 7: Commit**

```bash
cd wp9523a && git add internal/server/static/state.js internal/server/static/raster.js internal/server/static/state.test.html internal/server/static/raster.test.html && \
git commit -m "feat(labelgui): bold/italic/underline text styling"
```

---

### Task 2: Placeholder element + run model

Add the placeholder element type, list parsing, document resolution, and the batch-run planner. All pure logic in `state.js`.

**Files:**
- Modify: `wp9523a/internal/server/static/state.js`
- Test: `wp9523a/internal/server/static/state.test.html`

**Interfaces:**
- Consumes: text style fields from Task 1.
- Produces:
  - `parseList(str) -> string[]` — split on newlines/commas, trim, drop empties.
  - `addPlaceholder(doc, values=['One','Two','Three']) -> element` of `type:'placeholder'` with the same geometry/text props as text plus `values:string[]`.
  - `resolveDoc(doc, row=0) -> doc` — shallow clone where each placeholder becomes a `type:'text'` element with `text = values[row] ?? ''`, same `id`/geometry/styles.
  - `planLabels(doc, copies=1) -> doc[]` — the ordered print run (see Global Constraints).

- [ ] **Step 1: Add failing assertions to `state.test.html`**

In `wp9523a/internal/server/static/state.test.html`, extend the import line to include the new functions:

```js
import { newDoc, addText, addBox, removeElement, bringForward, setLengthMM, find, parseList, addPlaceholder, resolveDoc, planLabels } from './state.js';
```

Then, before the final summary line, add:

```js
check('parseList commas', JSON.stringify(parseList('a, b ,c')) === JSON.stringify(['a', 'b', 'c']));
check('parseList newlines+empties', JSON.stringify(parseList('a\n\n b \nc,')) === JSON.stringify(['a', 'b', 'c']));

const pdoc = newDoc();
const ph = addPlaceholder(pdoc, ['Alice', 'Bob']);
check('placeholder type', ph.type === 'placeholder');
check('placeholder values', ph.values.length === 2);
check('placeholder style defaults', ph.bold === false && ph.italic === false && ph.underline === false);

const res0 = resolveDoc(pdoc, 0);
check('resolve row0 -> text', res0.elements[0].type === 'text' && res0.elements[0].text === 'Alice');
check('resolve keeps id', res0.elements[0].id === ph.id);
check('resolve does not mutate original', pdoc.elements[0].type === 'placeholder');
check('resolve row1', resolveDoc(pdoc, 1).elements[0].text === 'Bob');

check('planLabels zip ignores copies', planLabels(pdoc, 5).length === 2);
const ragged = newDoc(); addPlaceholder(ragged, ['a', 'b']); addPlaceholder(ragged, ['1', '2', '3']);
check('planLabels ragged uses min', planLabels(ragged, 1).length === 2);
const plain = newDoc(); addText(plain, 'x');
check('planLabels copies when no placeholder', planLabels(plain, 3).length === 3);
check('planLabels copies floors at 1', planLabels(plain, 0).length === 1);
const labels = planLabels(pdoc, 1);
check('planLabels rows distinct', labels[0].elements[0].text === 'Alice' && labels[1].elements[0].text === 'Bob');
```

- [ ] **Step 2: Run harness to verify it fails**

Run server (`cd wp9523a && go run ./cmd/labelgui --no-open`), load `http://localhost:8080/state.test.html`.
Expected: FAIL — the harness errors on the missing imports (`parseList is not a function`) / new checks fail.

- [ ] **Step 3: Implement the new functions in `state.js`**

In `wp9523a/internal/server/static/state.js`, append:

```js
export function parseList(str) {
  return String(str).split(/[\n,]/).map((s) => s.trim()).filter((s) => s.length > 0);
}

export function addPlaceholder(doc, values = ['One', 'Two', 'Three']) {
  const e = { id: ++doc.seq, type: 'placeholder', x: 8, y: 8, w: 140, h: 40, rot: 0, fontPx: 28, align: 'left', bold: false, italic: false, underline: false, values: values.slice() };
  doc.elements.push(e);
  return e;
}

// resolveDoc returns a shallow clone of doc in which each placeholder element is
// replaced by a plain text element showing values[row]. ids and geometry are
// preserved so selection, layers, and hit-testing still map by id.
export function resolveDoc(doc, row = 0) {
  return {
    ...doc,
    elements: doc.elements.map((e) =>
      e.type === 'placeholder' ? { ...e, type: 'text', text: e.values[row] ?? '' } : e),
  };
}

// planLabels returns the ordered list of documents to print. With any non-empty
// placeholder, it prints one resolved doc per row (zip by index, shortest list
// wins) and ignores copies; otherwise it returns `copies` repeats of the doc.
export function planLabels(doc, copies = 1) {
  const phs = doc.elements.filter((e) => e.type === 'placeholder' && e.values.length > 0);
  if (phs.length) {
    const run = Math.min(...phs.map((p) => p.values.length));
    return Array.from({ length: run }, (_, i) => resolveDoc(doc, i));
  }
  const n = Math.max(1, Math.round(copies) || 1);
  return Array.from({ length: n }, () => doc);
}
```

- [ ] **Step 4: Reload harness and verify ALL PASS**

Reload `http://localhost:8080/state.test.html`.
Expected: `ALL PASS`.

- [ ] **Step 5: Commit**

```bash
cd wp9523a && git add internal/server/static/state.js internal/server/static/state.test.html && \
git commit -m "feat(labelgui): placeholder element, resolveDoc, planLabels"
```

---

### Task 3: Auto-scale image to label bounds

Add `fitImage` and make `addImage` auto-fit on add.

**Files:**
- Modify: `wp9523a/internal/server/static/state.js`
- Test: `wp9523a/internal/server/static/state.test.html`

**Interfaces:**
- Consumes: nothing new.
- Produces: `fitImage(doc, e)` mutates `e.w/e.h/e.x/e.y` to fit both label dims preserving aspect, centered. `addImage(doc, src, img)` calls `fitImage` when `img` is present. The properties panel (Task 5) calls `fitImage`.

- [ ] **Step 1: Add failing assertions to `state.test.html`**

Extend the import line to also include `fitImage`:

```js
import { newDoc, addText, addBox, removeElement, bringForward, setLengthMM, find, parseList, addPlaceholder, resolveDoc, planLabels, fitImage } from './state.js';
```

Before the final summary line, add:

```js
const fdoc = newDoc(); // 278 wide x 96 tall
const wide = { id: 1, type: 'image', x: 0, y: 0, w: 10, h: 10, rot: 0, _img: { width: 400, height: 100 } };
fdoc.elements.push(wide); fitImage(fdoc, wide);
check('fit width<=length', wide.w <= 278);
check('fit height<=96', wide.h <= 96);
check('fit preserves 4:1 aspect', Math.abs((wide.w / wide.h) - 4) < 0.15);
check('fit centers x', wide.x === Math.round((278 - wide.w) / 2));

const tall = { id: 2, type: 'image', x: 0, y: 0, w: 10, h: 10, rot: 0, _img: { width: 50, height: 500 } };
fdoc.elements.push(tall); fitImage(fdoc, tall);
check('tall clamps to height 96', tall.h === 96);
check('tall width<=length', tall.w <= 278);
```

- [ ] **Step 2: Run harness to verify it fails**

Reload `http://localhost:8080/state.test.html`.
Expected: FAIL — `fitImage is not a function`.

- [ ] **Step 3: Implement `fitImage` and update `addImage` in `state.js`**

In `wp9523a/internal/server/static/state.js`, replace the existing `addImage` function with:

```js
export function addImage(doc, src, img) {
  const e = { id: ++doc.seq, type: 'image', x: 8, y: 8, w: 80, h: 80, rot: 0, src, _img: img };
  if (img) fitImage(doc, e);
  doc.elements.push(e);
  return e;
}

// fitImage scales e to fit both label dimensions (lengthDots wide x widthDots
// tall) preserving the image aspect ratio, then centers it.
export function fitImage(doc, e) {
  const iw = e._img ? e._img.width : e.w;
  const ih = e._img ? e._img.height : e.h;
  const aspect = iw / ih;
  let w = doc.lengthDots;
  let h = Math.round(w / aspect);
  if (h > doc.widthDots) { h = doc.widthDots; w = Math.round(h * aspect); }
  e.w = w;
  e.h = h;
  e.x = Math.round((doc.lengthDots - w) / 2);
  e.y = Math.round((doc.widthDots - h) / 2);
}
```

- [ ] **Step 4: Reload harness and verify ALL PASS**

Reload `http://localhost:8080/state.test.html`.
Expected: `ALL PASS`.

- [ ] **Step 5: Commit**

```bash
cd wp9523a && git add internal/server/static/state.js internal/server/static/state.test.html && \
git commit -m "feat(labelgui): auto-scale images to label bounds (fitImage)"
```

---

### Task 4: HTML shell + CSS refresh

Add the new controls' markup (Placeholder button, copies input, variant stepper, layers list) and refresh the stylesheet. No behavior yet — Task 5 wires it.

**Files:**
- Modify: `wp9523a/internal/server/static/index.html`
- Modify: `wp9523a/internal/server/static/style.css`

**Interfaces:**
- Consumes: nothing.
- Produces these element ids for `main.js` (Task 5) to wire: `addPlaceholder`, `copies`, `copiesNote`, `variantStepper`, `variantPrev`, `variantNext`, `variantLabel`, `layers`. All existing ids remain.

- [ ] **Step 1: Replace `index.html`**

Replace the entire contents of `wp9523a/internal/server/static/index.html` with:

```html
<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>WP9523A Label Designer</title>
<link rel="stylesheet" href="./style.css">
</head>
<body>
<header><span class="brand">WP9523A</span> Label Designer</header>
<div id="app">
  <div id="stage"><canvas id="editor"></canvas></div>
  <div id="side">
    <div class="panel">
      <h2>Add</h2>
      <div class="row">
        <button id="addText">Text</button>
        <button id="addPlaceholder">Placeholder</button>
        <button id="addImage">Image</button>
        <button id="addBox">Box self-test</button>
        <input type="file" id="imageFile" accept="image/png,image/jpeg" hidden>
      </div>
      <div class="row">
        <button id="rotate">Rotate 90°</button>
        <button id="forward">Forward</button>
        <button id="back">Back</button>
        <button id="delete">Delete</button>
      </div>
      <div class="row"><label class="chk"><input type="checkbox" id="showBitmap"> Preview 1-bpp output</label></div>
    </div>

    <div class="panel" id="propsPanel">
      <h2>Selected element</h2>
      <div id="props"><em>nothing selected</em></div>
    </div>

    <div class="panel">
      <h2>Layers</h2>
      <ul id="layers" class="layers"></ul>
    </div>

    <div class="panel">
      <h2>Label</h2>
      <div class="row"><label>Length (mm)<input type="number" id="lengthMM" value="40" min="1" step="1"></label></div>
      <details>
        <summary>Advanced print settings</summary>
        <div class="row"><label>Density<input type="number" id="density" value="39"></label>
          <label>Feed (mm)<input type="number" id="feedMM" value="0" step="0.5"></label></div>
        <div class="row"><label>Label type<select id="labelType"><option value="2">gap</option><option value="1">continuous</option></select></label>
          <label>Label len (mm)<input type="number" id="labelLenMM" value="40"></label></div>
        <div class="row"><label>Gap (mm)<input type="number" id="gapMM" value="2" step="0.5"></label></div>
        <div class="row"><label>Header wait (ms)<input type="number" id="headerWaitMs" value="1500"></label>
          <label>Print wait (ms)<input type="number" id="printWaitMs" value="3000"></label></div>
      </details>
    </div>

    <div class="panel">
      <h2>Printer</h2>
      <div class="row">
        <button id="scan">Scan</button>
        <select id="devices"><option value="">— scan first —</option></select>
      </div>
      <div class="row">
        <button id="connect">Connect</button>
        <button id="disconnect" disabled>Disconnect</button>
      </div>
      <div id="status"><span class="dot"></span><span id="statusText">disconnected</span></div>
      <div class="row run">
        <label>Copies<input type="number" id="copies" value="1" min="1" step="1"></label>
        <span id="copiesNote" class="note"></span>
      </div>
      <div class="row stepper" id="variantStepper" hidden>
        <button id="variantPrev">◀</button>
        <span id="variantLabel">Row 1 / 1</span>
        <button id="variantNext">▶</button>
      </div>
      <div class="row"><button id="print" class="primary" disabled>Print</button></div>
    </div>
  </div>
</div>
<div id="toast"></div>
<script type="module" src="./main.js"></script>
</body>
</html>
```

- [ ] **Step 2: Replace `style.css`**

Replace the entire contents of `wp9523a/internal/server/static/style.css` with:

```css
* { box-sizing: border-box; }
body { margin: 0; font: 14px system-ui, sans-serif; color: #1f2329; background: #fafbfc; }
header { background: #1a73e8; color: #fff; padding: 10px 16px; font-weight: 600; font-size: 15px; letter-spacing: .2px; }
header .brand { background: rgba(255,255,255,.18); padding: 2px 8px; border-radius: 4px; margin-right: 6px; }
#app { display: grid; grid-template-columns: 1fr 300px; gap: 16px; padding: 16px; align-items: start; }
#stage { overflow: auto; background: #eef0f3; padding: 20px; border-radius: 8px; }
#editor { background: #fff; box-shadow: 0 1px 6px rgba(0,0,0,.18); border-radius: 2px; }
#side { display: flex; flex-direction: column; gap: 14px; }
.panel { border: 1px solid #e3e6ea; border-radius: 8px; padding: 12px; background: #fff; box-shadow: 0 1px 2px rgba(0,0,0,.04); }
.panel h2 { margin: 0 0 10px; font-size: 11px; text-transform: uppercase; letter-spacing: .6px; color: #8a94a6; }
button { font: inherit; padding: 6px 11px; border: 1px solid #c4cad3; border-radius: 6px; background: #fff; cursor: pointer; transition: background .12s, border-color .12s; }
button:hover:not(:disabled) { background: #f1f4f9; border-color: #9aa4b2; }
button.primary { background: #1a73e8; color: #fff; border-color: #1a73e8; width: 100%; font-weight: 600; padding: 9px; }
button.primary:hover:not(:disabled) { background: #1666d0; }
button:disabled { opacity: .5; cursor: default; }
.row { display: flex; gap: 8px; flex-wrap: wrap; align-items: center; margin-bottom: 8px; }
.row:last-child { margin-bottom: 0; }
label { display: flex; flex-direction: column; font-size: 12px; gap: 3px; color: #5a6473; }
label.chk { flex-direction: row; align-items: center; gap: 6px; color: #1f2329; }
.toggles { gap: 14px; }
input, select, textarea { font: inherit; padding: 5px 6px; border: 1px solid #c4cad3; border-radius: 6px; background: #fff; color: #1f2329; }
input[type=number] { width: 72px; }
textarea { resize: vertical; width: 100%; }
.note { font-size: 11px; color: #b06000; }
.run { align-items: flex-end; }
.stepper { align-items: center; }
.stepper button { padding: 4px 9px; }
.stepper #variantLabel { font-size: 12px; color: #5a6473; min-width: 78px; text-align: center; }
.layers { list-style: none; margin: 0; padding: 0; max-height: 180px; overflow: auto; }
.layers li { padding: 6px 8px; border-radius: 5px; cursor: pointer; font-size: 12px; white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
.layers li:hover { background: #f1f4f9; }
.layers li.sel { background: #e6f0fd; color: #1a4fa0; font-weight: 600; }
.layers:empty::after { content: 'no elements yet'; color: #aab2bf; font-style: italic; font-size: 12px; }
#status { font-size: 12px; margin-bottom: 8px; }
.dot { display: inline-block; width: 8px; height: 8px; border-radius: 50%; background: #c00; margin-right: 5px; }
.dot.on { background: #0a0; }
#toast { position: fixed; bottom: 16px; left: 50%; transform: translateX(-50%); background: #1f2329; color: #fff; padding: 9px 16px; border-radius: 6px; display: none; box-shadow: 0 2px 10px rgba(0,0,0,.25); }
details summary { cursor: pointer; font-size: 12px; color: #8a94a6; margin-bottom: 6px; }
```

- [ ] **Step 3: Verify the page renders and embed still builds**

Run: `cd wp9523a && go build ./... && go vet ./...`
Expected: no errors (embedded static files still compile).
Then with `go run ./cmd/labelgui --no-open`, load `http://localhost:8080/` and confirm the new **Placeholder** button, **Copies** input, hidden variant stepper, and empty **Layers** panel render. (Controls are inert until Task 5.)

- [ ] **Step 4: Commit**

```bash
cd wp9523a && git add internal/server/static/index.html internal/server/static/style.css && \
git commit -m "feat(labelgui): add new control markup + CSS refresh"
```

---

### Task 5: Wire everything in `main.js`

Rewrite `main.js` to render the resolved (placeholder-substituted) document, edit placeholder/style/image properties, drive the copies + variant stepper + run-size UI, render the layers list, and print the whole run as sequential POSTs.

**Files:**
- Modify: `wp9523a/internal/server/static/main.js`

**Interfaces:**
- Consumes: `state.resolveDoc`, `state.planLabels`, `state.parseList`, `state.addPlaceholder`, `state.fitImage`, text/placeholder style fields (Tasks 1–3); the element ids from Task 4; `drawEditor`, `rasterize`, `attachCanvas`, `api.*` (unchanged).
- Produces: the running application. No exports.

- [ ] **Step 1: Replace `main.js`**

Replace the entire contents of `wp9523a/internal/server/static/main.js` with:

```js
// main.js — entry point: builds the app context, wires controls, renders, and
// drives connect/print (including placeholder batches and copies).
import * as state from './state.js';
import { drawEditor } from './canvas.js';
import { rasterize } from './raster.js';
import { attachCanvas } from './interactions.js';
import * as api from './api.js';

const canvas = document.getElementById('editor');
const $ = (id) => document.getElementById(id);

const app = {
  doc: state.newDoc(),
  scale: 4,
  selectedId: null,
  showBitmap: false,
  connected: false,
  previewRow: 0,
  select(id) { app.selectedId = id; renderProps(); renderLayers(); },
  render() {
    drawEditor(canvas, state.resolveDoc(app.doc, app.previewRow), app.scale, app.selectedId, app.showBitmap);
    renderLayers();
    updateRunUI();
  },
};

function toast(msg) {
  const t = $('toast');
  t.textContent = msg;
  t.style.display = 'block';
  setTimeout(() => { t.style.display = 'none'; }, 3000);
}

function selected() { return state.find(app.doc, app.selectedId); }

// --- Run sizing (placeholder rows vs copies) ---------------------------------
function placeholders() {
  return app.doc.elements.filter((e) => e.type === 'placeholder' && e.values.length > 0);
}
function copiesValue() {
  return Math.max(1, Math.round(+$('copies').value) || 1);
}
function runSize() {
  const phs = placeholders();
  if (phs.length) return Math.min(...phs.map((p) => p.values.length));
  return copiesValue();
}

function updateRunUI() {
  const phs = placeholders();
  const run = runSize();
  $('copies').disabled = phs.length > 0;
  $('copiesNote').textContent = phs.length > 0 ? 'ignored — placeholder defines run' : '';
  const stepper = $('variantStepper');
  if (phs.length > 0) {
    stepper.hidden = false;
    if (app.previewRow >= run) app.previewRow = run - 1;
    if (app.previewRow < 0) app.previewRow = 0;
    $('variantLabel').textContent = `Row ${app.previewRow + 1} / ${run}`;
    $('variantPrev').disabled = app.previewRow <= 0;
    $('variantNext').disabled = app.previewRow >= run - 1;
  } else {
    stepper.hidden = true;
    app.previewRow = 0;
  }
  $('print').textContent = `Print (${run})`;
}

// --- Properties panel --------------------------------------------------------
function fontAlignRow(e) {
  return `<div class="row"><label>Font px<input type="number" id="pFont" value="${e.fontPx}"></label>
    <label>Align<select id="pAlign">
      <option ${e.align === 'left' ? 'selected' : ''}>left</option>
      <option ${e.align === 'center' ? 'selected' : ''}>center</option>
      <option ${e.align === 'right' ? 'selected' : ''}>right</option></select></label></div>`;
}
function styleRow(e) {
  return `<div class="row toggles">
    <label class="chk"><input type="checkbox" id="pBold" ${e.bold ? 'checked' : ''}> Bold</label>
    <label class="chk"><input type="checkbox" id="pItalic" ${e.italic ? 'checked' : ''}> Italic</label>
    <label class="chk"><input type="checkbox" id="pUnderline" ${e.underline ? 'checked' : ''}> Underline</label>
  </div>`;
}
function wireTextProps(e) {
  $('pFont').oninput = (ev) => { e.fontPx = +ev.target.value || 8; app.render(); };
  $('pAlign').onchange = (ev) => { e.align = ev.target.value; app.render(); };
  $('pBold').onchange = (ev) => { e.bold = ev.target.checked; app.render(); };
  $('pItalic').onchange = (ev) => { e.italic = ev.target.checked; app.render(); };
  $('pUnderline').onchange = (ev) => { e.underline = ev.target.checked; app.render(); };
}

function renderProps() {
  const e = selected();
  const box = $('props');
  if (!e) { box.innerHTML = '<em>nothing selected</em>'; return; }
  if (e.type === 'text') {
    box.innerHTML = `
      <label>Text<textarea id="pText" rows="2">${e.text.replace(/</g, '&lt;')}</textarea></label>
      ${fontAlignRow(e)}
      ${styleRow(e)}`;
    $('pText').oninput = (ev) => { e.text = ev.target.value; app.render(); };
    wireTextProps(e);
  } else if (e.type === 'placeholder') {
    box.innerHTML = `
      <label>Values (one per line or comma-separated)
        <textarea id="pValues" rows="4">${e.values.join('\n').replace(/</g, '&lt;')}</textarea></label>
      ${fontAlignRow(e)}
      ${styleRow(e)}
      <div class="row note">prints one label per row</div>`;
    $('pValues').oninput = (ev) => { e.values = state.parseList(ev.target.value); app.render(); };
    wireTextProps(e);
  } else if (e.type === 'image') {
    box.innerHTML = `<div class="row">image · ${e.w}×${e.h} dots · rot ${e.rot}°</div>
      <div class="row"><button id="pFit">Fit to label</button></div>`;
    $('pFit').onclick = () => { state.fitImage(app.doc, e); app.render(); renderProps(); };
  } else {
    box.innerHTML = `<div class="row">type: ${e.type} · ${e.w}×${e.h} dots · rot ${e.rot}°</div>`;
  }
}

// --- Layers list -------------------------------------------------------------
function layerLabel(e) {
  if (e.type === 'text') return `T  ${(e.text || '').slice(0, 18) || '(empty)'}`;
  if (e.type === 'placeholder') return `{} ${(e.values[0] || '').slice(0, 14)} (${e.values.length})`;
  if (e.type === 'image') return `IMG  ${e.w}×${e.h}`;
  if (e.type === 'rect') return e.stroke ? 'BOX  outline' : 'BOX  filled';
  return e.type;
}
function renderLayers() {
  const ul = $('layers');
  ul.innerHTML = '';
  for (let i = app.doc.elements.length - 1; i >= 0; i--) {
    const e = app.doc.elements[i];
    const li = document.createElement('li');
    li.textContent = layerLabel(e);
    if (e.id === app.selectedId) li.className = 'sel';
    li.onclick = () => { app.select(e.id); app.render(); };
    ul.appendChild(li);
  }
}

// --- Toolbar -----------------------------------------------------------------
$('addText').onclick = () => { app.select(state.addText(app.doc).id); app.render(); };
$('addPlaceholder').onclick = () => { app.select(state.addPlaceholder(app.doc).id); app.render(); };
$('addBox').onclick = () => { app.select(state.addBox(app.doc).id); app.render(); };
$('addImage').onclick = () => $('imageFile').click();
$('imageFile').onchange = (ev) => {
  const file = ev.target.files[0];
  if (!file) return;
  const reader = new FileReader();
  reader.onload = () => {
    const img = new Image();
    img.onload = () => { app.select(state.addImage(app.doc, reader.result, img).id); app.render(); };
    img.src = reader.result;
  };
  reader.readAsDataURL(file);
  ev.target.value = '';
};
$('rotate').onclick = () => { const e = selected(); if (e) { e.rot = (e.rot + 90) % 360; app.render(); renderProps(); } };
$('forward').onclick = () => { if (app.selectedId) { state.bringForward(app.doc, app.selectedId); app.render(); } };
$('back').onclick = () => { if (app.selectedId) { state.sendBack(app.doc, app.selectedId); app.render(); } };
$('delete').onclick = () => { if (app.selectedId) { state.removeElement(app.doc, app.selectedId); app.select(null); app.render(); } };
$('showBitmap').onchange = (ev) => { app.showBitmap = ev.target.checked; app.render(); };
$('lengthMM').oninput = (ev) => { state.setLengthMM(app.doc, +ev.target.value || 1); app.render(); };

// --- Run controls ------------------------------------------------------------
$('copies').oninput = () => updateRunUI();
$('variantPrev').onclick = () => { app.previewRow -= 1; app.render(); };
$('variantNext').onclick = () => { app.previewRow += 1; app.render(); };

// --- Printer controls --------------------------------------------------------
$('scan').onclick = async () => {
  $('scan').disabled = true;
  $('scan').textContent = 'Scanning…';
  try {
    const devs = await api.getDevices();
    const sel = $('devices');
    sel.innerHTML = devs.length ? '' : '<option value="">none found</option>';
    for (const d of devs) {
      const o = document.createElement('option');
      o.value = d.address;
      o.dataset.name = d.name;
      o.textContent = `${d.name || '(no name)'} — ${d.address}`;
      sel.appendChild(o);
    }
  } catch (err) { toast(err.message); }
  $('scan').disabled = false;
  $('scan').textContent = 'Scan';
};

function setConnected(on, name) {
  app.connected = on;
  $('statusText').textContent = on ? `connected: ${name}` : 'disconnected';
  $('status').querySelector('.dot').classList.toggle('on', on);
  $('connect').disabled = on;
  $('disconnect').disabled = !on;
  $('print').disabled = !on;
}

$('connect').onclick = async () => {
  const sel = $('devices');
  const addr = sel.value;
  const name = sel.selectedOptions[0]?.dataset.name || '';
  $('connect').disabled = true;
  $('statusText').textContent = 'connecting…';
  try {
    await api.connect(addr, name);
    setConnected(true, name || addr);
  } catch (err) { toast(err.message); setConnected(false); }
};

$('disconnect').onclick = async () => {
  try { await api.disconnect(); } catch (err) { toast(err.message); }
  setConnected(false);
};

$('print').onclick = async () => {
  const labels = state.planLabels(app.doc, copiesValue());
  // Server-side int fields are rounded so fractional input can't 400 the print
  // (feedMM/gapMM map to float64 and stay fractional).
  const params = {
    density: Math.round(+$('density').value), feedMM: +$('feedMM').value,
    labelType: Math.round(+$('labelType').value), labelLenMM: Math.round(+$('labelLenMM').value),
    gapMM: +$('gapMM').value, headerWaitMs: Math.round(+$('headerWaitMs').value), printWaitMs: Math.round(+$('printWaitMs').value),
  };
  $('print').disabled = true;
  try {
    for (let i = 0; i < labels.length; i++) {
      $('statusText').textContent = `printing ${i + 1}/${labels.length}…`;
      const r = rasterize(labels[i]);
      await api.print({ width: r.width, height: r.height, pixels: r.pixelsBase64, ...params });
    }
    toast(`printed ${labels.length} label${labels.length > 1 ? 's' : ''} ✓`);
    $('statusText').textContent = 'connected (done)';
  } catch (err) {
    toast('print failed: ' + err.message);
    $('statusText').textContent = 'connected';
  }
  $('print').disabled = !app.connected;
};

attachCanvas(canvas, app);
app.render();
renderProps();
```

- [ ] **Step 2: Verify the harnesses still pass and the app builds**

Run: `cd wp9523a && go build ./... && go vet ./...` → no errors.
With `go run ./cmd/labelgui --no-open`, reload `http://localhost:8080/state.test.html` and `http://localhost:8080/raster.test.html` → both `ALL PASS` (main.js does not affect them, but this confirms nothing regressed).

- [ ] **Step 3: Manual / headless end-to-end verification**

With the server running, load `http://localhost:8080/` and confirm:
- **Add → Placeholder** adds an element; selecting it shows the **Values** textarea, font/align, and Bold/Italic/Underline toggles; the **variant stepper** appears showing `Row 1 / 3` and the **Copies** input greys out with the note "ignored — placeholder defines run".
- Editing the Values textarea to two lines updates the stepper to `Row 1 / 2`; the **Print** button reads `Print (2)`; ◀/▶ step the canvas through each row's text.
- Removing all placeholders re-enables Copies; setting Copies to 3 makes the button read `Print (3)`.
- Selecting a **text** element and toggling **Underline**/**Bold**/**Italic** changes the canvas immediately, and the **Preview 1-bpp output** checkbox shows the same styling in the burn preview (preview==print).
- Adding an **Image** auto-fits it within the label; **Fit to label** in its props re-fits after a manual resize.
- The **Layers** panel lists elements top-first; clicking an entry selects it (highlighted), matching the canvas selection.

- [ ] **Step 4: Commit**

```bash
cd wp9523a && git add internal/server/static/main.js && \
git commit -m "feat(labelgui): wire placeholder/copies/styles/layers/batch print"
```

---

### Task 6: Documentation

Update the module README for the new features. Hardware validation is deferred to the human (as in Phases 5–6) — do **not** claim hardware validation until the user confirms a print run.

**Files:**
- Modify: `wp9523a/README.md`
- Modify (on disk, not committed — root is not a git repo): `/Users/junaid/Documents/code/bluetooth/README.md`

**Interfaces:**
- Consumes: nothing.
- Produces: updated docs.

- [ ] **Step 1: Update the `labelgui` section in `wp9523a/README.md`**

In `wp9523a/README.md`, replace the paragraph that begins "A local web app: drag text/image/box elements..." (the first paragraph under `## Label designer GUI (\`labelgui\`)`) with:

```markdown
A local web app: drag text/placeholder/image/box elements onto a horizontal
label, rotate in 90° steps, style text (bold/italic/underline), auto-fit images
to the label, preview the exact 1-bpp output, and print over BLE. A **text
placeholder** holds a list of values (one per line or comma-separated) and
prints one label per row (multiple placeholders zip by row); a **Copies** count
prints N copies of a plain label. Batches print as sequential jobs over one
connection.
```

- [ ] **Step 2: Update the `Tests` note in `wp9523a/README.md`**

In the `## Tests` section, replace the sentence beginning "The browser modules `raster.js` and `state.js` have in-browser assertion harnesses" through the end of that paragraph with:

```markdown
The browser modules `raster.js` and `state.js` have in-browser assertion
harnesses (`/raster.test.html`, `/state.test.html`) covering rasterization,
text styling, placeholder resolution, the batch-run planner, and image
auto-fit; the rest of the UI is verified by the preview==print invariant and an
end-to-end check.
```

(Leave any existing hardware-validation sentence for the original text+image feature unchanged; the new features' hardware validation is added in Step 4 only after the user confirms.)

- [ ] **Step 3: Update the root progress README (on disk only)**

In `/Users/junaid/Documents/code/bluetooth/README.md`, update the Phase 6 row's Notes to mention the added designer features (placeholder batches, copies, text styling, image auto-fit). Keep the existing hardware-validation note for text+image; mark the **new** features' hardware validation as pending until the user confirms. Do not commit this file (the root directory is not a git repo).

- [ ] **Step 4: Commit the module README**

```bash
cd wp9523a && git add README.md && \
git commit -m "docs(labelgui): document placeholder/copies/styling/auto-fit features"
```

---

## Self-Review

**Spec coverage:**
- Text placeholder (zip-by-row) → Task 2 (`addPlaceholder`, `resolveDoc`, `planLabels`), Task 5 (props editor, stepper). ✅
- Copies (plain labels only) → Task 2 (`planLabels`), Task 5 (`copiesValue`, `updateRunUI` greys out during placeholder run). ✅
- Text styling bold/italic/underline → Task 1 (`drawElement`, `addText`), Task 5 (toggles). ✅
- Auto-scale image → Task 3 (`fitImage`, `addImage`), Task 5 (Fit button). ✅
- UI polish → Task 4 (CSS refresh, layers/copies/stepper markup), Task 5 (layers list, run summary on Print button). ✅
- Batch printing client loop → Task 5 (`print.onclick` sequential POSTs). ✅
- Preview==print invariant → styling lives only in shared `drawElement` (Task 1); editor renders `resolveDoc` so placeholder preview matches print (Task 5). ✅
- Testing approach → harness extensions in Tasks 1–3; e2e in Task 5. ✅

**Placeholder scan:** No TBD/TODO; every code step shows complete code; no "add error handling" hand-waves.

**Type consistency:** `parseList`, `addPlaceholder`, `resolveDoc(doc,row)`, `planLabels(doc,copies)`, `fitImage(doc,e)` are defined in Tasks 2–3 and consumed with the same signatures in Task 5. Element fields `bold/italic/underline/values` are introduced in Tasks 1–2 and used consistently. Element ids (`addPlaceholder`, `copies`, `copiesNote`, `variantStepper`, `variantPrev`, `variantNext`, `variantLabel`, `layers`) are declared in Task 4 and wired by the same names in Task 5.
