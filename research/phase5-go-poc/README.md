# Phase 5 POC — Go full-print proof of control

A self-contained Go port of the validated print path
([phase4 Python POC](../phase4-python-poc/print_test.py)) using
[`tinygo.org/x/bluetooth`](https://pkg.go.dev/tinygo.org/x/bluetooth). It exists
to answer one question: **can the Go BLE stack drive the WP9523A on macOS?**
before we build the real `cmd/labelprint` + `internal/{transport,protocol,raster}`
layout.

Spec: [docs/superpowers/specs/2026-06-29-phase5-go-poc-design.md](../../docs/superpowers/specs/2026-06-29-phase5-go-poc-design.md).

## Files

- `raster.go` — pure encoder: `imageHeader` (0x02), `buildBox`, `packRows` (0x03).
- `raster_test.go` — byte-for-byte parity tests against the Python reference.
- `main.go` — BLE transport (scan/connect/discover/subscribe) + the
  `01 → 04 → 02 → rows` protocol + flags.

## Run

```bash
# hardware-free: dump the exact bytes, send nothing (matches print_test.py --dry-run)
go run . --dry-run

# unit tests (no hardware)
go test ./...

# print a box label — MUST run from Terminal.app (Bluetooth permission prompt;
# VS Code's headless terminal can't prompt). Printer on, 12x40mm gap label loaded.
go run .
```

Flags: `--addr` (CoreBluetooth peripheral UUID; default matches by name
`9523A_1AE5`), `--density` (~19..39, default 39), `--height` (dots, default 278),
`--feed` (mm trailing advance to eject), `--header-wait` (gap homing, default
1.5s), `--print-wait` (default 3s), `--scan-timeout` (default 20s).

## Status — ✅ VALIDATED ON HARDWARE (2026-06-29)

`go run .` from Terminal.app prints a real box label. Full trace matched the spec:

```
RX FFF4 <- 01 0c 00 60 00 ...   -> width = 96 dots (auto-detected)
RX FFF4 <- 04 00                -> begin ack
RX FFF4 <- a5 20 03 00 00 00    -> P = 0x0320 = 800 free buffer bytes
70 packets streamed write-with-response; label prints (silent, as expected).
```

- ✅ Encoder + protocol bytes: **byte-for-byte identical** to the Python
  (`--dry-run` + unit tests).
- ✅ BLE transport: `tinygo.org/x/bluetooth` v0.15.0 scans, connects, discovers
  FFF0/FFF1/FFF4, subscribes, and write-with-response drives a real print on
  macOS CoreBluetooth.

### Gotcha (cost us the first run)

The printer advertises its BLE LocalName **space-padded**: `"9523A_1AE5        "`.
Match it with `strings.TrimSpace(...)`, not exact equality. macOS also exposes an
opaque per-host CoreBluetooth UUID (`1e69e259-...`) instead of the MAC; `--addr`
matches it case-insensitively.

Conclusion: **the Go port is viable.** Next is the production layout
(`cmd/labelprint` + `internal/{transport,protocol,raster}`).
