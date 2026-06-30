# Phase 1 — iLabel APK decompile: findings

APK: `com.vson.ilabel` (pulled from APKPure → `apk/com.vson.ilabel.apk`, 82 MB,
build date 2026-04-21). Decompiled with jadx 1.5.5 → `apk/ilabel_src/`.
Bundles **OpenCV** (`libopencv_java4.so`) and **pdfium** native libs.

## Headline

- There is **no third-party print SDK** — the printer protocol is implemented
  directly in `com.vson.ilabel.ui.bt`. The app supports **both** transports:
  `VsonPtBLE.java` (BLE GATT) and `VsonPtClassic.java` (Bluetooth Classic SPP).
  Our WP9523A is BLE (Phase 0).
- **Commands are raw `opcode + args` bytes with NO framing** — no `0x51 0x78`
  magic, no length prefix, no CRC. `t2.l1(byte[])` passes the array straight to
  `VsonPtBLE.K()` / `VsonPtClassic.z()`. **This is why the `printer/` reference
  code failed**: it used the cat-printer `0x51 0x78 … CRC8 … 0xFF` framing, which
  this printer does not speak. Same transport, different protocol.

## BLE transport (from VsonPtBLE.java)

| Item | Value |
|---|---|
| Service | `0000fff0-0000-1000-8000-00805f9b34fb` |
| Write char (`f26639b`) | `0000fff1-…` — `setWriteType(1)` = WRITE_TYPE_NO_RESPONSE |
| Notify char | `0000fff4-…` — subscribed via CCCD `00002902` ENABLE_NOTIFICATION |
| MTU | requests **240** (`requestMtu`), default ATT ~185 → ~182-byte payload |

Write method: `VsonPtBLE.K(byte[])` → `setValue(bytes); setWriteType(1);
gatt.writeCharacteristic(fff1)`.

### Flow control (important for the Go port)
Rows/commands are **not** blasted. The app sends one chunk, then waits for
`onCharacteristicWrite` (→ Handler msg `what=3` → `t2.k0()`), which triggers the
next send. Status/handshake bytes arrive on **FFF4** `onCharacteristicChanged`
(→ msg `what=2` → `t2.h0(String[])`). So: **send → await write callback → send
next**, with FFF4 notifications carrying printer status (battery, charging,
paper, busy/ready).

## Raster / image format (from t2.java ~L1870–2080)

- Print width **`F = 384` dots** (default) ⇒ **48 bytes/row** packed 1-bpp
  (≈48 mm head @ 203 dpi). May vary per label/model.
- Each print line is one `byte[]`: **`0x03, yLo, yHi [, step], <row bytes…>`**
  - `0x03` = print-bitmap-line opcode
  - `yLo,yHi` = 16-bit line/Y counter (`i11 & 255`, `(i11>>8)&255`)
  - header is 4 bytes normally, **7 bytes** in `G` (direct-image) mode
  - `this.S` = vertical scale/step (default 4): `S = ((len - header) * 8) / F`
- Rows are assembled into `byte[][] this.I` and streamed via the
  send→ack→send loop above. `n1(byte[][])` loads a pre-packed frame directly.
- The RGBA→1-bpp packing happens upstream in the print activities
  (`ui/printer/PrinterShowPrintPicActivity`, `ui/draw/NewCanvasDrawActivity`,
  label editors) — OpenCV likely does the thresholding/dither. **Exact bit order
  (MSB-first assumed) to be confirmed against a Phase 2 capture.**

## Command opcode table (signed Java byte → hex; semantics confirmed/inferred)

| Hex | Args | Status | Note (from call site `t2.java`) |
|---|---|---|---|
| `0x03` | yLo,yHi,[step],row | **confirmed** | print bitmap line |
| `0xBF` | y-2000,mon,day,h,m,s | **confirmed** | set RTC clock (L2172) |
| `0xC1` | 1 byte | inferred | single-param set — likely density/energy (L2081) |
| `0xB5` | 2 bytes | inferred | set (i6,i7) (L2103) |
| `0xCB` | 4 bytes | inferred | set (i6..i9) (L2114) |
| `0xB7` | 2 bytes (hex) | inferred | set width/paper? (L1379) |
| `0x1f?`| 8 bytes (2 coords)| inferred | set print region x0y0x1y1 (L1332) |
| `0x82 0x82` | — | inferred | end/commit frame (L1989, `G` mode) |
| `0xAC` | — | inferred | stop/cancel or feed (L2005, `l0()`) |
| `0xE1` | — | inferred | (L1964, `j1()`) |
| `0x07` | 0/1 | inferred | toggle (VsonPtBLE.w()) |
| `0x01 0x04 0x09` | — | unknown | bare opcodes (L1206/471/2167) |
| `0xC2 0xB2 0xB4 0xB1 0xCE 0xCC 0xCF 0xB6 0xB3 0xD3 0xD1 0xD2` | — | unknown | bare control opcodes (L1225–2176) |

## Open for Phase 2/3 (capture-confirmed)
- Exact semantics of the control opcodes above.
- 1-bpp bit order + whether any RLE/compression (looks raw per-row here).
- Init/config sequence the app sends before raster (density, region, mode).
- Whether FFF4 notify subscription is required before printing (app does it).

## Key files
- `apk/ilabel_src/sources/com/vson/ilabel/ui/bt/VsonPtBLE.java` — BLE transport
- `apk/ilabel_src/sources/com/vson/ilabel/ui/bt/VsonPtClassic.java` — Classic
- `apk/ilabel_src/sources/com/vson/ilabel/ui/bt/t2.java` — protocol manager (2178 lines)
