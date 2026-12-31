# WP9523A Desktop Label Printer Driver — Progress

Reverse-engineering the **Vson WP9523A** Bluetooth thermal label printer to drive
it from a desktop without the stock **iLabel** app. End goal: a Go `labelprint`
CLI. See [ilabel-brief.md](ilabel-brief.md) for the original brief.

**Status: complete.** Protocol fully reverse-engineered and validated; the
production Go module (`labelprint` CLI + `labelgui` web designer) prints
text/image/box labels — plus placeholder batches and copies from the GUI — on
the WP9523A over BLE, validated on hardware (2026-06-29). The PoCs and research
that got us here are archived under `research/` and `docs/`; the historical
phase log below is retained for context.

---

## Phase status

| Phase | State | Notes |
|---|---|---|
| 0 — Determine transport | ✅ | **BLE GATT** (not Classic SPP). Scanner archived in `scratch/phase0/` (outside the repo). |
| 1 — Decompile iLabel APK | ✅ | Protocol is in-app (`com.vson.ilabel.ui.bt`), no SDK. [protocol/phase1-protocol.md](protocol/phase1-protocol.md) |
| 2 — HCI snoop capture | ⛔ blocked | Samsung writes an empty btsnoop; superseded by source reconstruction. Captures archived in `scratch/phase2/`. |
| 3 — Decode framing + encoder | ✅ | Full spec from source. [protocol/phase3-protocol-spec.md](protocol/phase3-protocol-spec.md) |
| 4 — Proof of control | ✅ working | [research/phase4-python-poc/print_test.py](../research/phase4-python-poc/print_test.py) prints real labels. Alignment calibration ongoing. |
| 5 — Go port + CLI | ✅ working | `labelprint` CLI prints text/image/box over BLE (this module), **validated on hardware (`--text` + `--image`, 2026-06-29)**. Packages: `internal/{raster,transport,protocol}` + `cmd/labelprint`; full non-BLE logic unit-tested (23 tests). The original POC is kept in [research/phase5-go-poc/](../research/phase5-go-poc/). |
| 6 — Label designer GUI | ✅ working | `labelgui` web app: drag-and-drop text/placeholder/image/box designer (horizontal canvas, 90° rotation), text styling (bold/italic/underline), image auto-fit, copies, and placeholder batches (one label per row, zip-by-row), browser renders the 1-bpp raster, Go server drives the print over BLE ([cmd/labelgui](../cmd/labelgui/)). Server unit-tested against a fake transport; designer verified end-to-end in a headless browser; **validated on hardware (text, image, placeholder batches, copies — 2026-06-29)**. |

---

## The printer (confirmed on hardware)

- **Transport:** BLE GATT. Device `9523A_1AE5`, macOS CoreBluetooth UUID
  `1E69E259-0979-691E-B86D-C6BD6BE11EB9`, BLE MAC `95:23:A1:23:1A:E5`.
- **GATT:** service **FFF0**; **write → FFF1** (`WRITE_TYPE_NO_RESPONSE`);
  **notify ← FFF4** (subscribe via CCCD `2902` = `01 00`). App requests MTU 240.
- **Width:** **96 dots / 12 mm**, **203 dpi (8 dots/mm)** — the printer
  *self-reports* this in the `01` status (don't hardcode; read it).
- **Framing:** none — raw `opcode [+ args]` written straight to FFF1. No magic
  header / length / CRC. (This is why the unrelated cat-printer reference code,
  which uses `0x51 0x78 … CRC8`, never worked — wrong protocol, same transport.)

## Working print sequence (BLE)

```
1. connect GATT, discover, cache FFF1
2. subscribe FFF4 (CCCD 01 00)
3. TX 01                      init/wake   → RX 01 <status: width, flags, fw>
4. TX 04                      begin       → RX 04 00 (ack)
5. TX 02 <header>             image header (REQUIRED, see below)
6. WAIT ~2.5s                 printer homes (feeds) to the label gap
7. stream 03 rows            one per scanline-group, WRITE-WITH-RESPONSE
8. (printer prints; RX a5 progress notifications)
```

### `0x02` image header
```
02  Hlo Hhi  Olo Ohi  Q  type  R   [K  Lx10]
```
- `H` = total scanlines, `O` = 0, `Q` = 0.
- `type`: **1 = continuous, 2 = gap** (gap appends the last two bytes).
- `R` = **density** (~19..39; **39** prints solid, **0 = faded** — early bug).
- `K` = label length mm, `Lx10` = gap mm × 10 (gap only).
- Known-good for 12×40 mm gap media: `02 ... 02 27 28 14`.

### Raster row (`0x03`)
```
03  yLo  yHi  n  <n × (W/8) bytes>
```
- `W=96` ⇒ **12 bytes/line**; encoder packs **4 lines/packet** (`n=4`), `y` += 4.
- **1 bpp, MSB-first, bit 1 = burn (black), 0 = white.** No RLE.
- Gray pixels → Floyd–Steinberg dithered (in the app's OpenCV encoder).

### Flow control (important)
The printer answers `02` with `a5 <Plo Phi> <Olo Ohi> <Q>`, where **P = free
buffer bytes (~800)**. Blasting more than that, faster than it drains, **drops
rows**. Fix used: **write WITH response** (Write Request) — self-throttles. `O`
in later `a5`s = lines printed (progress).

---

## Calibration findings (12 × 40 mm gap labels)

- `40 mm` is the **pitch** (label + gap). Usable print height ≈ **36 mm**.
- **~4 mm leading dead zone**: the printer feeds ~4 mm before it can burn
  (gap-sensor → printhead distance). Inherent — the app has it too; design
  content to start after it. Usable ≈ **288 lines** (36 mm).
- Must **wait for gap homing** after the `02` header before streaming, or the
  homing feed eats the first rows. **~1.5 s** is enough (was over-waiting at 2.5).
- **Known-good for 12×40 mm gap: `--height 278 --header-wait 1.5`** — prints the
  whole box with only a thin white margin on the left/right edges. These are now
  the script defaults.
- **Update 2026-12-31:** a photo of a printed label shows a label length of about 40 mm.
  Text prints centered when `labelgui` uses the full length of 40 mm (320 lines). The
  4 mm dead zone did not occur. The bottom and right lines of a full-size box did not
  show, so keep content 1 to 2 mm from the edges.
- ⚠️ **Physical placement matters**: how the roll rests / is seated inside the
  printer measurably shifts the output between runs. Some of the offset wandering
  we chased is mechanical, not protocol. Re-seat the roll consistently before
  comparing prints.

---

## Repo layout

This is the consolidated **`thermalabel/`** Git repository — the whole project lives
here. The PoCs and research that led to the production driver are archived under
`research/` and `docs/`. Large or unrelated material (APK decompile, raw HCI
captures, the BLE scanner) is preserved on disk in a sibling `scratch/`
directory that is **not** committed.

```
thermalabel/                       ← this repository
├── README.md                  module README (labelprint + labelgui)
├── go.mod  go.sum
├── cmd/                        labelprint (CLI) + labelgui (web designer)
├── internal/                  raster · transport · protocol · server
├── docs/
│   ├── PROGRESS.md             ← this file (master progress / phase history)
│   ├── ilabel-brief.md         original project brief + phase checklist
│   ├── protocol/               phase1 (APK findings), phase3 (authoritative spec)
│   └── superpowers/            design specs + implementation plans
└── research/
    ├── phase4-python-poc/      working proof-of-control printer (Python/bleak)
    └── phase5-go-poc/          Go single-file POC that de-risked the port (own module)

scratch/  (sibling dir, NOT committed)  apk/ decompile · phase0/ scanner · phase2/ HCI captures · build artifacts
```

---

## How to run (macOS)

Everything runs from **Terminal.app** (needs Bluetooth permission — VS Code's
headless terminal can't prompt). The production driver is the Go module; the
historical Python tooling lives under `research/` (and the scanner in `scratch/`).
`uv` handles the Python deps via inline script metadata.

```bash
# Production driver (Go) — from the repo root:
go run ./cmd/labelprint --list                  # find the printer
go run ./cmd/labelprint --text "Hello\nWorld"   # print a text label
go run ./cmd/labelgui                           # launch the web designer

# Historical Python proof-of-control:
cd research/phase4-python-poc
uv run print_test.py --dry-run                  # inspect bytes, send nothing
uv run print_test.py --pattern box              # full bordered label, known-good
uv run print_test.py --pattern box --copies 3   # 3 labels, re-homing between
```
`print_test.py` flags: `--pattern {box,marks,black,white}`, `--height` (lines),
`--density` (19..39), `--label-type` (1 cont / 2 gap), `--gap`, `--label-len`,
`--y-offset` (±dots, 8=1 mm), `--header-wait` (gap-homing seconds), `--fast`,
`--feed` (mm trailing advance to eject/present), `--copies` (N labels),
`--copy-settle` (s between copies). The BLE scanner (`scan.py`) is archived in
`scratch/phase0/`.

---

## Next steps (Phase 5)

1. **Finish alignment calibration** with the roll seated consistently; confirm
   the 4 mm dead zone is stable (default `--height 278`). Dial in the empirical
   `--feed` mm so a single label clears the tear bar, and verify `--copies` runs
   stay aligned (tune `--copy-settle` if homing clips the previous label).
2. **Port to Go** — ✅ done. This module: `cmd/labelprint` +
   `internal/{raster,transport,protocol}`. Supports `--text`/`--image`/box, with
   density/height/gap/feed flags. Full non-BLE logic unit-tested; validated on
   hardware. (POC kept in [research/phase5-go-poc/](../research/phase5-go-poc/).)
3. Confirm inferred control opcodes (table in the spec) if/when needed.

### Open questions
- ~~End/finish + feed-to-next-label command~~ — **resolved**: no dedicated feed
  opcode for 9523A gap; end is just `01`, advancement is implicit via the next
  `02` gap header's homing. Driver now exposes `--feed` (trailing blank advance,
  counted in header `H`) and `--copies`. **Each copy repeats the whole proven
  single-label sequence in order: `01`→`04`→`02`→rows** (re-sending only
  `02`+rows leaves the printer in "done" state → 2nd label dropped; sending `01`
  *after* `04` races the job → random partial/empty prints). The driver also waits
  for each label to finish (a4/a8/`a5` `O`) before the next job/disconnect, since
  disconnecting mid-print corrupts the next run. See the spec.
- Empirical `--feed` mm to clear the tear bar; `--copy-settle` for clean copies.
- Whether `01`/`04` are strictly required or the printer accepts `02`+rows alone.
