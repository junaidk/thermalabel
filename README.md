# Phase 5 — `labelprint` (Go production CLI)

Drives the Vson WP9523A BLE thermal label printer from macOS. Lifts the validated
[poc/](poc/) into clean packages and adds text + image content.

## Layout

- `cmd/labelprint` — CLI entry point.
- `internal/raster` — pure encoder: `Header` (0x02), `Pack` (0x03), `BuildBox`,
  `RenderText` (bundled Go font), `LoadImage` (PNG/JPEG, scaled + Floyd–Steinberg).
- `internal/transport` — BLE central (scan/connect/discover/subscribe/write).
- `internal/protocol` — the `01→04→02→rows` sequence, width auto-detect, flow control.

## Run (from Terminal.app — needs the Bluetooth permission prompt)

```bash
cd phase5
go run ./cmd/labelprint --dry-run                 # dump bytes, no hardware
go run ./cmd/labelprint                            # box self-test label
go run ./cmd/labelprint --text "Hello\nWorld"      # text label
go run ./cmd/labelprint --image logo.png           # image label
go run ./cmd/labelprint --list                     # list BLE devices
```

Flags: `--addr`, `--text`, `--image`, `--font-size`, `--density` (39),
`--height` (278, box only), `--feed` (mm), `--label-type` (2), `--label-len`
(40), `--gap` (2.0), `--header-wait` (1.5s), `--print-wait` (3s),
`--scan-timeout` (20s), `--dry-run`, `--list`.

## Tests

```bash
cd phase5 && go test ./... && go vet ./...
```

All non-BLE logic is unit-tested (encoder byte-parity, text/image rendering,
matcher, and the full print sequence against a fake transport). The BLE
transport is the same path proven on hardware in [poc/](poc/); on-hardware
validation of this packaged CLI is pending — run the commands above from
Terminal.app with the printer on.
