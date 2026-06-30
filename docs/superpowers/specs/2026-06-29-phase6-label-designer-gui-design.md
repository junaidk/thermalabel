# Phase 6 — Label Designer GUI Design

**Date:** 2026-06-29
**Status:** Approved design (pre-plan)
**Builds on:** the `wp9523a` production Go module (Phase 5).

## Goal

A local web app — `labelgui` — giving a WYSIWYG label designer for the Vson
WP9523A BLE thermal printer. Drag text and image elements onto a horizontal
(landscape) label canvas, rotate them in 90° steps, set the label length,
preview exactly what will print, and Print over BLE.

## Architecture

**The browser is the renderer; Go is the printer.**

```
┌────────────────── Browser (the designer) ───────────────────┐
│ Drag/rotate text + image elements on a horizontal canvas    │
│ Composite to an OFFSCREEN canvas at exact printer resolution │
│    → 96 dots wide × H dots tall, 1-bpp (threshold + dither)  │
│ The on-screen canvas IS the bitmap that prints              │
└──────────────┬───────────────────────────────────────────────┘
               │ POST /api/print { width:96, height, packed bitmap, params }
               ▼
┌────────────────── Go server (wp9523a module) ───────────────┐
│ internal/server → holds the live BLE connection             │
│ Rebuilds a raster.Image from the posted bitmap              │
│ Calls EXISTING protocol.New(ble, job).Print(...)            │
│    → reuses transport + protocol + raster.Pack/Header AS-IS │
└──────────────────────────────────────────────────────────────┘
```

**Why this split:** a free-drag canvas needs instant feedback; doing layout in
the browser keeps dragging smooth (no per-move server round-trip). Because the
browser rasterizes at the printer's exact 96-dot resolution, the on-screen
preview is literally the bytes sent — **preview-equals-print is guaranteed by
construction**, not approximated.

**Tradeoff:** image dithering (Floyd–Steinberg) moves into JS rather than
reusing Go's validated `LoadImage` dithering. ~15 lines of JS, buys the
preview==print guarantee. Go's `LoadImage`/`RenderText` remain for the CLI; the
GUI does not route through them.

**Run path:** launched from Terminal.app (`go run ./cmd/labelgui`), which
inherits the macOS Bluetooth permission and auto-opens the browser — same
permission path as the CLI, no `.app` bundling.

## Canvas orientation

The editing canvas displays **horizontally (landscape)**: the label length runs
left-to-right; the 12 mm printer width is the short vertical axis. Designing is
natural and wide; "text running lengthwise" is the upright default.

- On-screen / model surface: `length` dots wide × `96` dots tall.
- Default length: 278 dots (≈40 mm, the validated 12×40 mm gap label),
  adjustable in mm.
- **On export, the composite is rotated 90°** to produce the printer's actual
  raster: **96 dots wide × `length` dots tall**.

## Front-end (the designer)

Single-page app served from `internal/server/static/`.

### Canvas
- Model surface = `length` (dots, wide) × `96` (dots, tall), drawn scaled up
  (~4–6×) for editing. The real dot grid is the source of truth.
- A **"show 1-bpp" toggle** renders the thresholded/dithered burn pixels
  in-place so exact output is visible before printing.

### Elements (any number, freely combined)
- **Text** — string + font size; canvas font; multi-line.
- **Image** — uploaded PNG/JPEG, scaled to a draggable box, Floyd–Steinberg
  dithered into the preview.
- Per element: drag to position, resize (handles), rotate 0/90/180/270, delete,
  layer order (forward/back).

### Panels
- **Toolbar:** Add Text · Add Image · Box self-test · Rotate · Delete ·
  Forward/Back.
- **Properties** (selected element): text/font-size or image fit; rotation;
  x/y/size readouts.
- **Label settings:** length (mm), plus an **Advanced** collapsible: density,
  feed, label-type, label-len, gap, header-wait, print-wait.
- **Device bar:** Scan → pick device → Connect (status: disconnected /
  connected / printing / done) → **Print**.

### Rasterize-on-print
Composite all elements onto an offscreen 96×length grid → threshold text/shapes,
dither images → rotate 90° → pack to 1-bpp bytes (MSB-first, bit 1 = burn) →
POST.

## Go server

All new code lives inside the existing `wp9523a` module; transport/protocol/
raster are reused unchanged.

### Files
- `cmd/labelgui/main.go` — flags (`--port` default `:8080`, `--scan-timeout`),
  start server, open browser.
- `internal/server/server.go` — HTTP mux, handlers, connection state.
- `internal/server/static/` — `index.html`, `app.js`, `style.css`, embedded via
  `go:embed`.

### Connection state
One optional live `*transport.BLE` behind a mutex (single local user). Connect
once, print many — each print re-runs the full `01→04→02→rows` sequence on the
same connection (per the protocol README), so a persistent connection supports
multiple labels.

### Endpoints
| Method | Path | Does |
|---|---|---|
| GET  | `/`              | serves the SPA |
| GET  | `/api/devices`   | scan, return `[{name, address}]` |
| POST | `/api/connect`   | `{addr}` → scan+connect, store connection |
| POST | `/api/disconnect`| drop connection |
| GET  | `/api/status`    | `{state, deviceName, width}` |
| POST | `/api/print`     | print the posted bitmap |

### Print contract (`POST /api/print`)
```json
{ "width": 96, "height": 278,
  "pixels": "<base64 of packed 1-bpp rows, MSB-first, bit1=burn>",
  "density": 39, "feedMM": 0, "labelType": 2,
  "labelLenMM": 40, "gapMM": 2.0,
  "headerWaitMs": 1500, "printWaitMs": 3000 }
```
Server decodes `pixels` → `raster.Image` → `protocol.New(ble, job).Print(func(w)
{ return img })`. Validates posted `width` against the printer's detected width;
errors on mismatch rather than printing garbage.

## Testing

- **Go (automated):** the only hardware touchpoint is scan/connect. A small
  connector interface in `server` (default impl wraps `transport.Connect`) lets
  handler tests inject a **fake transport**, reusing the pattern in
  `protocol_test.go`. Covered: bitmap decode → `raster.Image`, the print
  contract end-to-end against the fake, connection lifecycle (connect/status/
  disconnect), and width-mismatch rejection.
- **Browser:** rasterization is verified by the preview==print invariant plus a
  manual hardware check. No new JS test toolchain is added to this Go repo.

## Error handling

- No device found / connect timeout → JSON error → UI toast.
- Print mid-failure → surfaced from `protocol` (already wraps `01`/`04`/header
  write errors).
- Unsupported/oversized image → validated in the browser before adding.
- Posted-width ≠ detected-width → server rejects with a clear error.
- Disconnect during print is avoided: `protocol.Print` waits for the label to
  finish before returning.

## Out of scope (v1 — YAGNI)

- Saving/loading designs (could add `localStorage` later).
- Free-angle rotation (90° steps only).
- Multiple printers / multi-client (single local user assumed).
- Authentication (binds to localhost).

## Repo placement

New code in `wp9523a/` (its own git repo). Spec/plan docs in the root
`docs/superpowers/` tree (not under git, consistent with Phase 5).
