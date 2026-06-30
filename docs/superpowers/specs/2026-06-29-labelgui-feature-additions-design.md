# labelgui Feature Additions — Design

**Date:** 2026-06-29
**Status:** Approved design (pre-plan)
**Builds on:** the `labelgui` web app (Phase 6) in the `wp9523a` module.

## Goal

Add five features to the existing `labelgui` WYSIWYG label designer:

1. **Text placeholder** — an element holding a list of strings (comma- or
   newline-separated); printing emits one label per row.
2. **Copies** — print N copies of a plain (non-placeholder) label.
3. **Text styling** — bold / italic / underline on text and placeholder
   elements.
4. **Auto-scale image** — fit an image to the label bounds preserving aspect.
5. **UI polish** — a tasteful refresh, staying vanilla-JS / offline / no build
   step.

## Scope of change

**Browser modules + HTML/CSS only. No Go server changes.** Batch printing
(placeholders, copies) is a **client-side loop of sequential POSTs** over the
existing, tested `POST /api/print`. Each POST already runs the full proven
`01→04→02→rows` sequence and blocks until the label finishes, which is exactly
the per-label contract a multi-label run needs. The print contract, the
`internal/server` package, and `internal/{protocol,transport,raster}` are
untouched.

This preserves the **preview==print invariant**: `drawElement` in `raster.js`
is shared by the on-screen canvas and the offscreen rasterizer, so any styling
added there appears identically in both.

## Feature designs

### 1. Text placeholder (zip-by-row)

- New element type `placeholder`: identical geometry and text properties as a
  text element (`fontPx`, `align`, `bold`, `italic`, `underline`) plus
  `values: []` (an array of strings).
- `parseList(str)` splits a raw string on **newlines or commas**, trims each,
  and drops empties → the `values` array.
- **Run length:** if any placeholder has a non-empty list, the run prints one
  label per row, with `run = min(values.length)` across all **non-empty**
  placeholder lists (ragged lists truncate to the shortest). Multiple
  placeholders **zip by row index**: label *i* uses each placeholder's *i*-th
  value.
- `resolveDoc(doc, row)` returns a shallow-cloned doc in which every
  `placeholder` element is replaced by a plain `text` element with
  `text = values[row] ?? ''` — same `id`, geometry, and styles. Everything
  downstream (canvas rendering, rasterize) operates on a resolved doc and never
  needs to know placeholders exist.

### 2. Copies

- A `copies` integer control (default 1, min 1).
- **Applies only when no placeholder is present.** When a placeholder run is
  active, `copies` is ignored and the control is greyed with the note
  "ignored — placeholder defines run".

### 3. Text styling (bold / italic / underline)

Implemented in `raster.js` `drawElement` (the shared draw path):

- `font = \`${italic ? 'italic ' : ''}${bold ? 'bold ' : ''}${fontPx}px sans-serif\``.
- **Underline:** canvas has no underline, so draw a `fillRect` under each text
  line — thickness `max(1, Math.round(fontPx / 12))`, positioned just below the
  glyphs — reusing the per-line width already measured for alignment.
- `addText` gains `bold/italic/underline` defaulting to `false`; placeholders
  carry the same fields.

### 4. Auto-scale image to label bounds

- `fitImage(doc, e)` scales element `e` to fit **both** label dimensions
  (`lengthDots` wide × `widthDots` = 96 tall) preserving aspect ratio, then
  centers it.
- `addImage` calls `fitImage` automatically, so dropped images auto-fit.
- A **"Fit to label"** button in the image properties re-fits after a manual
  resize.

### 5. Batch printing (client loop)

`planLabels(doc, copies)` returns the ordered list of resolved docs to print:

- placeholders present → `[resolveDoc(doc, 0), … resolveDoc(doc, run-1)]`
  (copies ignored);
- otherwise → `copies` repeats of the doc.

On Print, the UI iterates that list, rasterizes each, and POSTs sequentially
(`await` each before the next). Progress is shown as "printing *k*/*N*…"; on a
failed label the loop stops and reports which label failed. The Print button
reads **"Print (N)"** showing the run size.

### 6. UI polish (tasteful refresh)

- New **Placeholder** toolbar button.
- Properties panel: a list `<textarea>` for placeholder values; **bold /
  italic / underline** toggles for text and placeholder elements; **Fit to
  label** button for images.
- **Copies** number input (greyed + noted during a placeholder run).
- **Variant stepper** ("Row ◀ 1 / N ▶"), visible only when a placeholder is
  present, drives the editor preview via `resolveDoc(doc, previewRow)`.
- **Layers list** panel: elements by type + a short snippet, click-to-select,
  reflecting z-order; complements the existing Forward/Back buttons.
- CSS refresh: spacing, grouping, typography. No framework, no CDN, no build
  step — fully offline, embedded via the existing `go:embed`.

## Editor rendering with placeholders

The editor renders `resolveDoc(app.doc, app.previewRow)` so placeholders show
their current row's value. Because `resolveDoc` keeps element `id`s, selection
highlighting and the layers list still map by id; drag/resize continue to
mutate the original `app.doc` (geometry is identical between original and
resolved). The properties panel reads from `app.doc` so the value list stays
editable.

## Testing

Matches the existing approach (no new JS test toolchain; pure logic gets
in-browser assertion harnesses verified headlessly, the rest is manual +
hardware).

- **`state.test.html`** (extended): `parseList` (comma/newline/trim/empties),
  `resolveDoc` (placeholder→text, ids preserved), `planLabels` (zip, ragged
  truncation, copies-without-placeholder, copies-ignored-with-placeholder),
  `fitImage` (fits both dims, preserves aspect, centers).
- **`raster.test.html`** (extended): underline adds burn pixels a plain line
  lacks; bold/italic still rasterize to expected dimensions; a resolved
  placeholder rasterizes its row's text.
- **Rest:** preview==print invariant + a headless end-to-end check, then a
  hardware print run (a multi-row placeholder batch and a copies run).

## Out of scope (YAGNI)

- Saving/loading designs.
- Copies multiplying a placeholder run (explicitly excluded by design).
- Cartesian-product placeholders (zip-by-row only).
- Server-side batching or a new print endpoint.
- Free-angle rotation, multi-client, authentication (unchanged from Phase 6).

## Repo placement

All code changes are in `wp9523a/internal/server/static/` (plus minor
`index.html`/`style.css`). Spec/plan docs live in the root `docs/superpowers/`
tree (not under git, consistent with Phases 5–6).
