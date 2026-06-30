# Phase 5 POC — Go full-print proof of control (WP9523A)

**Date:** 2026-06-29
**Status:** approved, ready to implement

## Goal

Prove that a Go program using `tinygo.org/x/bluetooth` can drive the Vson
WP9523A over CoreBluetooth on macOS by porting the **entire** validated print
path and printing the known-good `box` label. This de-risks the BLE library
before committing to the real package layout (`cmd/labelprint` +
`internal/{transport,protocol,raster}`).

The raster packing and protocol byte-sequences are deterministic and trivially
portable from the Python reference ([phase4/print_test.py](../../../phase4/print_test.py));
the **only** real unknown is whether the Go BLE stack works against this device
on macOS. The POC targets exactly that unknown while exercising the full pipeline.

## Location

`phase5/poc/` — its own Go module (`module wp9523a-poc`), one `main.go`,
parallel to `phase4/`. Throwaway-grade; the production split comes after this
validates. Pure functions live in a sibling file with tests so the encoder can
be validated without hardware.

## Components (single binary, mirrors print_test.py for easy diffing)

1. **Transport** — `tinygo.org/x/bluetooth`:
   enable adapter → scan, match device **by name** `9523A_1AE5` (macOS hides
   MACs; CoreBluetooth exposes opaque peripheral UUIDs, so name-match is the
   robust path; `--addr` accepts an explicit CoreBluetooth UUID to skip the scan)
   → connect → discover service FFF0 → cache characteristics FFF1 (write) and
   FFF4 (notify) → enable notifications on FFF4.
2. **Protocol** — proven single-label sequence:
   `01` (init/wake; read width from the status reply) → `04` (begin) →
   `02 <header>` → wait `header-wait` for gap homing → stream `03` rows
   **write-with-response** (self-throttles, no dropped rows) → fixed `print-wait`.
   Notification handler decodes `a5 <Plo Phi Olo Ohi Q>` (O = lines printed),
   `a4`/`a8` (complete) for progress; breaks the print-wait early on completion.
3. **Raster** — render `box` at 96×278; pack 1-bpp **MSB-first** (`bit 1 =
   burn/black`), 4 scanlines per `03` packet: `03 yLo yHi n <n×12 bytes>`.
4. **Header builder** — gap media: `02 Hlo Hhi 00 00 00 02 R K Lx10`.

## Defaults (known-good, from README)

width 96 (auto-read from `01` status, fallback to flag), height 278,
density 39, label-type 2 (gap), label-len 40 mm, gap 2.0 mm,
header-wait 1.5 s, print-wait 3.0 s.

## Flags (minimal)

`--dry-run` (build + dump bytes, send nothing — hardware-free), `--addr`,
`--density`, `--height`, `--feed`. The full flag surface belongs to the real CLI.

## Testing

- **Pure-function unit tests** (no hardware): assert the Go header builder and
  raster packer produce byte-for-byte the same output as the Python reference:
  - header for box 96×278 gap = `02 16 01 00 00 00 02 27 28 14`
  - 70 packets total, 4 lines each, 12 B/line
  - pkt0 (y=0,n=4) = `03 00 00 04` + 48×`0xff` (thick top edge, all burn)
  - pkt1 (y=4,n=4) starts `03 04 00 04 f0 00 ...` (left thick edge)
- **Dry-run parity**: `go run . --dry-run` output matches
  `print_test.py --dry-run` for header + first packets.
- **Hardware proof** (final): run from Terminal.app (Bluetooth permission),
  printer on with a 12×40 mm gap label loaded — a real `box` label prints.

## Out of scope (POC)

`--copies`/multi-label, `--text`/`--image` PNG input, Floyd–Steinberg dithering,
the `internal/` package split. Box pattern only.
