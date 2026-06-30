# WP9523A Desktop Label Printer Driver

Reverse-engineer the **Vson WP9523A** Bluetooth thermal label printer and build a
desktop **CLI** (GUI later) to replace the clunky stock **iLabel** app.

> This file doubles as the project brief for Claude Code. Rename to `CLAUDE.md`
> if you want it auto-loaded as context.

---

## Goal

Print labels (text + images) to the WP9523A directly from a desktop,
without the phone app. Deliverable order:

1. A library that connects to the printer and sends a raw, known-good print.
2. A bitmap encoder (text/image → the printer's wire format).
3. A `labelprint` CLI.
4. (Stretch) A small GUI.

Language: **Go**.

---

## Status

- [x] Phase 0 — Determine transport: **BLE GATT** (confirmed live, see `phase0/`)
- [x] Phase 1 — Decompile iLabel APK; protocol is in-app (no SDK), see `notes/phase1-protocol.md`
- [~] Phase 2 — HCI snoop capture: BLOCKED (Samsung writes empty btsnoop); superseded by source reconstruction
- [x] Phase 3 — Decode framing + bitmap encoding: done from source, see `notes/phase3-protocol-spec.md`
- [x] Phase 4 — Proof of control: prints real labels from the Mac (`phase4/print_test.py`); alignment calibration ongoing (partly physical). See `README.md`.
- [x] Phase 5 — Generalize: render → 1-bpp bitmap → send; build CLI
- [ ] Phase 6 — GUI

---

## What we know

- **Printer:** Vson Technology WP9523A, a cheap direct-thermal label printer. The
  `WP` prefix is Vson's; thermal head is almost certainly 203 dpi.
- **App:** `iLabel` (Vson's house app). It also drives WP9510 / WP9530 / WP9539 /
  WP9582 and others, so the protocol is very likely **shared across the WP9xxx
  family** — reversing it once covers more than this one unit.
- **Rebrands:** these units are OEM-relabeled widely (e.g. "Meoligr"). Cheap label
  printers normally share one underlying print SDK across all rebrands, so the SDK
  name found in the APK is the real identity of the protocol.
- **No off-the-shelf desktop driver / public protocol repo** was found for the
  WP9523A specifically (as of 2026-06). We do the capture ourselves, using
  comparable cheap-printer reverses as templates (see References).
- The image **encoding** logic almost always has to be read out of the app — raw
  traffic shows the bytes but not how the bitmap was packed.

---

## Tech stack

| Concern | Choice |
|---|---|
| Language | Go |
| BLE (if GATT) | `tinygo.org/x/bluetooth` — Linux via BlueZ/D-Bus, acts as BLE central; also macOS/Windows |
| Classic (if SPP) | RFCOMM socket: `AF_BLUETOOTH` / `BTPROTO_RFCOMM` via `golang.org/x/sys/unix`, or bind `/dev/rfcommN` |
| Raster / image | stdlib `image` + a 1-bpp packer |
| Text rendering | `golang.org/x/image/font` + `font/opentype` |
| Target OS | Linux (BlueZ) |

---

## Reverse-engineering workflow

### Phase 0 — transport (5 min)
Power on, then scan:
```bash
bluetoothctl
# > scan on        # note the MAC + name
```
Or use the **nRF Connect** phone app. If you see GATT services/characteristics →
**BLE**. If it only pairs as a serial device with no GATT → **Bluetooth Classic
(SPP/RFCOMM)**, which changes Phase 4. Confirm rather than assume — Vson has
shipped both.

### Phase 1 — decompile the app
```bash
jadx -d ilabel_src ilabel.apk
# find UUIDs, the SDK package, and the send/encode routines:
grep -rEi '0000[0-9a-f]{4}-0000-1000-8000-00805f9b34fb|writeCharacteristic|GattCharacteristic|sendData|bitmap|0xFF' ilabel_src
```
Looking for: the SDK package namespace, the **writable** characteristic UUID, the
**notify** UUID, and the function that turns a bitmap into the byte stream.

### Phase 2 — capture a reference print
1. Android: Developer Options → enable **Bluetooth HCI snoop log**.
2. Print three controlled labels from iLabel: **all black**, **all white**, a
   **known simple pattern** (so diffs are obvious).
3. Pull and open:
```bash
adb bugreport bugreport.zip      # snoop log is inside
# or: adb pull /sdcard/btsnoop_hci.log   # path varies by device/Android version
wireshark btsnoop_hci.log        # filter: btatt
```

### Phase 3 — decode
- Identify which characteristic handle (or RFCOMM stream) carries the bulk data.
- Separate fixed **init/config/feed** commands from the **image payload**.
- Bitmap is almost certainly **1 bpp, MSB-first, row-major, each row padded to a
  byte boundary**. Determine dots-per-row (label width × 203 dpi).
- Check for run-length encoding vs raw rows.

### Phase 4 — replay (proof of control)
Minimal Go: connect → find write characteristic → send the **exact captured
bytes**. If a label comes out, the model is validated.

### Phase 5 — generalize + CLI
Render text/image → 1-bpp bitmap → frame with the discovered commands → chunk to
the BLE write size → stream. Wrap as `labelprint --text "hello"` /
`labelprint --image foo.png`.

---

## Resolved (Phase 0 — BLE GATT, confirmed live 2026-06-28)

- **Transport:** BLE GATT (not Classic SPP). Mac peripheral UUID
  `1E69E259-0979-691E-B86D-C6BD6BE11EB9`, name `9523A_1AE5`, advertises **FFF0**.
- **Service:** `0000fff0-…` (vendor specific).
- **Write char:** `0000fff1-…` (write + write-without-response). `fff2` also writable.
- **Notify char:** `0000fff4-…`.
- **Chunk size:** max write-without-response = **182 bytes** → chunk payloads ≤182.

## Open questions to resolve

- Print width in **dots** (label width × dpi)?
- Inter-chunk delay needed at 182-byte writes?
- Does the printer require subscribing to **fff4 notify** for a ready/busy handshake?
- fff1 vs fff2 — which carries bulk image data vs control?
- Command set: ESC/POS-like or proprietary Vson?
- Image encoding: raw 1-bpp rows or RLE?

---

## Proposed layout

```
.
├── README.md
├── go.mod
├── cmd/
│   └── labelprint/
│       └── main.go          # CLI entrypoint
├── internal/
│   ├── transport/           # BLE (tinygo bluetooth) or RFCOMM, behind one interface
│   ├── protocol/            # command framing, init/feed, chunking
│   └── raster/              # text/image → 1-bpp bitmap packer
└── captures/                # snoop logs + decoded notes (gitignored if large)
```

---

## References (comparable cheap-printer reverses)

- **lisp3r/bluetooth-thermal-printer** — step-by-step diary reversing a cat printer + its app, incl. image encoding: https://github.com/lisp3r/bluetooth-thermal-printer
- **WerWolv — cat_printer** — reversing the Chinese iPrint app to drive a printer from Python over BLE: https://werwolv.net/blog/cat_printer/
- **Fichero / AiYin D11** (Hackaday, 2026-03) — full protocol + web GUI for a 10€ rebrand, structurally similar: https://hackaday.com/2026/03/09/reverse-engineering-the-bluetooth-fichero-thermal-label-printer-protocol/
- **Reverse Engineering BLE Devices** — general GATT methodology: https://reverse-engineering-ble-devices.readthedocs.io/en/latest/
- **tinygo.org/x/bluetooth** — Go BLE library: https://pkg.go.dev/tinygo.org/x/bluetooth

---

## Gotchas

- BLE writes are usually **write-without-response**; throttle and chunk to MTU or
  data gets dropped.
- May need to **subscribe to notify** for status before/after sending.
- Pairing/bonding is typically **not** required for these printers.
- Thermal = monochrome 1 bpp: set bit = burn dot (black), clear bit = white.
- The print head gets hot — physical caution when testing with the cover open.