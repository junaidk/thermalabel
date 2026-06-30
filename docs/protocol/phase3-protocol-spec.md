# Phase 3 — WP9523A protocol spec (reconstructed from iLabel source)

Derived by reading the decompiled APK (Phase 1), since Samsung's HCI snoop log
came back empty (Phase 2). Ground-truth validation happens in Phase 4 by driving
the printer. Source refs are `apk/ilabel_src/sources/com/vson/ilabel/...`.

## Transport (confirmed Phase 0 + source)
- BLE GATT. Service **FFF0**; write **FFF1** (`WRITE_TYPE_NO_RESPONSE`); notify
  **FFF4** (subscribe via CCCD `2902` = `01 00`).
- App requests **MTU 240**. Each GATT write must be ≤ (MTU−3) bytes; `t2.m1()`
  fragments larger rows. At default 384-wide a row is 52 bytes → one write.
- **No framing**: every command is raw `opcode [+ args]` written straight to FFF1
  (`t2.l1()` → `VsonPtBLE.K()`). No magic header, no length, no CRC.
- **Flow control**: send one packet, wait for the GATT write callback
  (`onCharacteristicWrite`), then send the next. Printer status arrives as FFF4
  notifications (`onCharacteristicChanged` → `t2.h0(String[])`).

## ✅ Phase 4 — VALIDATED ON HARDWARE (prints correctly)
Working sequence: `01` → (read status) → `04` → `02 <header>` → `03` rows → done.
(`82 82` is NOT needed for the image path; that's the `G`/direct-frame branch.)

- **This unit is 96 dots / 12 mm wide** (self-reported in `01` status), 203 dpi
  (8 dots/mm). Raster packs **4 scanlines × 12 bytes per `03` packet**, `n=4`.
- **`0x02` image header is REQUIRED** before rows or the printer drops them:
  ```
  02  Hlo Hhi  Olo Ohi  Q  type  R   [K  Lx10]
  ```
  - H = total scanlines (e.g. 320 for a 40 mm label), O = 0.
  - **type**: 1 = continuous, **2 = gap** (gap needs the extra `K`,`Lx10`).
  - **R = density** (byte 7). Range ~19..39; **0 = far too faint** (our first bug).
    39 ≈ app default and prints solid. Maps from a level: narrow printer uses
    `24-5`(L), `32-5`(M), `B3-5`(H).
  - **K** = label length mm, **Lx10** = gap mm × 10 (gap labels only).
  - Confirmed-good header for the 12×40 mm gap label:
    `02 40 01 00 00 00 02 27 28 14`.
- **Flow control**: the printer answers `02` with `a5 <Plo Phi> <Olo Ohi> <Q>`,
  where **P = free buffer bytes** (≈800). Blasting > P bytes faster than it
  drains drops rows. Fix: **write WITH response** (Write Request) to self-throttle,
  or honor `P`. `O` in an `a5` = lines printed so far.
- ⚠️ **`a5` is sent only in RESPONSE to a write** — it's the app's
  *request-for-next-row* in a write-*without*-response pump (each `a5` triggers
  `k0()`→`r0()` to send the next row). With **write-with-response** we push every
  row and then stop writing, so the printer goes **silent** — no autonomous
  progress and **no `a4`/`a8` completion** arrives. The label still prints (in
  ~2 s for 278 lines); there's just no notification to wait on. So: either adopt
  the app's `a5`-driven pump (write-without-response, send next row per `a5`) to
  get real progress/completion, or just use a fixed post-stream delay (what
  `print_test.py` does: `--print-wait`, ~3 s) and never disconnect mid-print.
- Gap alignment has a residual ~2 mm sensor-to-head offset; `l1.b()`/`c()` return
  0 for the 9523, so it's empirical (tune via top `y_offset` and label length).

## Minimal print sequence (BLE)
1. Connect GATT → discover services → cache FFF1.
2. Subscribe FFF4 (write CCCD `01 00`).
3. On subscribe success → **`01`** (`t2.A0`) — init/wake + clears status flags.
   Printer answers on FFF4.
4. (App requests MTU 240 here; optional but recommended.)
5. **`04`** (`t2.M0`) — begin/start data transfer.
6. Stream raster rows (see below), one per write-ack.
7. End of data → image mode sends **`82 82`** (`t2.k0`); continuous/label mode
   issues a feed instead.

> Config opcodes (density/region/quality, table below) are settings-driven and
> not required for a minimal print — the encoder bakes in scaling and the printer
> uses its defaults. Add them once the basic raster prints.

## Printer width — SELF-REPORTED in the `01` status (CONFIRMED on hardware)
The `01` status reply decodes (via `g0()`) as:
```
01  bytesLo bytesHi  dotsLo dotsHi  J  K L M N  [b10 b11]  [N2] ...
```
- width(bytes) = `bytesHi<<8 | bytesLo`, width(dots) = `dotsHi<<8 | dotsLo`.
- **Our WP9523A reports `01 0c 00 60 00 ...` ⇒ 12 bytes / 96 dots wide (~12 mm).**
  So the default `F=384` in code is just a placeholder; the device overrides it.
- K/L/M/N (bytes 6–9) are boolean flags (cover/paper/error/busy — exact mapping TBD).

## Raster row format  (opcode `03`)  — CORRECTED for 96-dot width
```
03  yLo  yHi  n   <n × (W/8) bytes of packed 1-bpp data>
```
- `W` = printer's reported width in dots (**96** here ⇒ W/8 = **12 bytes/line**).
- `yLo,yHi` = 16-bit little-endian index of the FIRST scanline in this packet.
- `n` = scanlines packed in this packet. The encoder uses **`i7=4` for W=96**, so a
  full packet is `03 yLo yHi 04 <4×12 = 48 bytes>` (52 bytes total); `y` advances by
  4 per packet; the last packet may have `n<4`. (Other widths use different `i7`:
  384→4 legacy / 1 on SDK≥29, 576→3, etc.)
- Data is **1 bpp, MSB-first, row-major, W/8 bytes per scanline**.
  **Bit = 1 → burn (black); 0 → white.** No RLE — raw rows.
- ⚠️ Sending 48 data bytes with `n=1` (treating it as one 384-wide line) is what
  made the printer **silently drop every row** in the first Phase-4 attempt.

## Encoder  (`com.vson.ilabel.util.t.I(boolean, Bitmap, int, boolean)`)
OpenCV-assisted. Per pixel (ARGB int):
- `0xFFFFFFFF` (white) or `0` (transparent) → bit **0**.
- `0xFF000000` (black) → bit **1**.
- anything else → threshold + **Floyd–Steinberg error diffusion** (`q()` quantizes
  to black/white, residual error pushed to right/below neighbors). `z6=true`
  disables the contrast factor (`f29343j`: 0.0 vs 0.969).
- Bits accumulate MSB-first into each byte (first pixel = bit 0x80).
- Output `byte[][]`: `rows = ceil(height / lineStep)`, each row
  `(W/8)*lineStep + 4` bytes with the `03 yLo yHi n` header in `[0..3]`.

Other encoders in `t.java`: `H()`/`G()` build a different 6-byte-header format
for the A4/document path (not used for label images).

## Command opcode reference (call site → meaning)
Confidence: **C**=confirmed by logic, **I**=inferred from context, **?**=unknown.

| Opcode | Args | Conf | Method | Meaning |
|---|---|---|---|---|
| `03` | yLo,yHi,n,data | C | encoder | print raster scanline(s) |
| `01` | — | C | A0 | init/wake after notify subscribe; clears status |
| `04` | — | C | M0 | begin/start data transfer |
| `82 82` | — | I | k0 | end-of-data / commit (image mode) |
| `BF` | y-2000,mon,d,h,m,s | C | y1 | set RTC clock |
| `C1` | 1 byte | I | q1 | set density/energy |
| `B5` | 2 bytes | I | s1 | set param pair |
| `CB` | 4 bytes | I | u1 | set print region/box |
| `B7` | 2 bytes | I | g1 | set width/paper |
| `07` | 0\|1 | I | VsonPtBLE.w | toggle (mode?) |
| `C2`/`B2`/`B4`/`B1` | — | ? | C0/D0/E0/F0 | status/query handshake group |
| `CE`/`CC`/`CF` | — | ? | I0/V0/K0 | control |
| `B6` | — | ? | h1 | control |
| `E1` | — | ? | j1 | control |
| `AC` | — | I | l0 | stop/cancel or feed |
| `B3`/`D3`/`D1`/`D2`/`09` | — | ? | v0/w0/x0/z0/y0 | control |

## Feed / eject / multi-label — RESOLVED (no dedicated opcode for 9523A gap)
Traced the end-of-print and feed paths in `t2.java` against the model gating in
`bt/l1.java`. For our unit (`f26891e = "9523"`): `l1.i()` = true, but `l1.s()`,
`l1.m()`, `l1.r()`, `l1.n()`, `l1.o()`, `l1.d()` all = **false**. Consequences:
- **End-of-print sends `01`** (`A0`), *not* `82 82` (that's `this.G`, the A4-document
  path) and *not* `09` (`y0`, gated behind `l1.s()` → 9530/9582 only).
- **No trailing feed is baked into the gap raster.** In `i1()` the trailing-feed
  count `i8` is computed **only** inside `if (l1.F == continuous)`; for gap it
  stays 0. (`iB`, a leading trim, is also 0 because `i1` forces copies `i6=1`
  for `l1.i() && gap`.) So a gap buffer is exactly `H` scanlines.
- **`0xAC`** (`l0`) is the `VSON_BLE_DO_PRINT_CHECK` paper/gap check (replies
  `e0.f26848v` → `DO_PRINT_CHECK_OK`), **not** a user feed.
- **Label advancement is implicit**: the printer feeds-to-gap (homes) when it
  receives the next `02` *gap* header (`type=2`). This is the same homing we wait
  `header-wait` for.
- **Multi-copy = re-run the WHOLE job per label.** The app's print entry `i1`
  starts every print with `04` (`M0`, begin) then 300 ms later `01` (`A0`, via
  `k2`); the `01` status reply runs `a0()`, which posts `T0()` → `G0()` (the `02`
  header) **and resets the line counter `O=0`**. There is *no* internal copy loop
  for the 9523A — `a0()`'s copy branches are gated behind `l1.s()` (9530/9582) and
  `l1.m()` (9520/95121), both false here, so it falls straight to "all printed".
  ⚠️ **Re-sending only `02`+rows for a 2nd copy does nothing** — without a fresh
  begin the printer stays in "job done" state and drops the next label's identical
  `y=0..N` rows. (Observed: `--copies 2` printed a single label.) The fix is to
  repeat the **whole proven single-label sequence per copy, in order:
  `01` → `04` → `02` → rows.** ⚠️ Do *not* send `01` *after* `04` (i.e. `04`→`01`):
  an `01` mid-job makes the printer re-query/reset and races the header+rows —
  observed as random partial/empty prints that degrade across runs. Also wait for
  the print to actually finish (a4/a8, or `a5` `O` reaching `H`) before the next
  job or before disconnecting; disconnecting mid-print corrupts the next run.

**Driver implementation (phase4/print_test.py):**
- `--feed MM` → trailing white scanlines added to the image and counted in the
  `02` header `H` (the printer advances paper for every `03` row, burnt or blank).
  This is exactly the app's continuous-media `i8` feed, applied to gap on demand —
  use it to eject/present a single label for tearing.
- `--copies N` → repeat `02`+rows N times; the gap header re-homes between labels.

## Open / to confirm in Phase 4
- Are `01` and `04` strictly required, or will bare `03` rows + `82 82` print?
- Exact density default and whether `C1` must precede raster for good contrast.
- `q()` luminance threshold (for our own dithering parity).
- Empirical `--feed` mm to cleanly clear the tear bar, and whether `--copies`
  needs a tweak to `--copy-settle` so homing doesn't clip the previous label.

## Key source files
- `ui/bt/VsonPtBLE.java` — GATT transport, `K()` write to FFF1
- `ui/bt/t2.java` — protocol manager: `l1` send, `i1` print, `r0/a1/m1` row pump,
  `M0`=04, `A0`=01, `k0`=82 82, opcode setters
- `util/t.java` — `I()` 1-bpp encoder (recovered via `jadx --show-bad-code`,
  see `apk/ilabel_bad/`)
- `ui/printer/PrinterShowPrintPicActivity.java` — calls `t.I(...)`, posts rows
- `ui/main/MainActivity.java` — receives rows (EventBus) → `s9.i1(...)`
