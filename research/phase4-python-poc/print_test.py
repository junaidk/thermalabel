#!/usr/bin/env python3
# /// script
# requires-python = ">=3.11"
# dependencies = ["bleak>=0.22", "pillow>=10"]
# ///
"""
Phase 4 — proof of control for the Vson WP9523A.

Sequence (see notes/phase3-protocol-spec.md):
    subscribe FFF4 -> 01 (init) -> [read width from status] -> 04 (begin)
    -> raster rows -> 82 82 (end)

KEY: the printer self-reports its width in the 01 status (g0()):
    01 <bytesLo bytesHi> <dotsLo dotsHi> ...   e.g. 01 0c 00 60 00 ... = 96 dots.
This unit is 96 dots wide (12 bytes/line), so the encoder packs 4 scanlines per
0x03 packet:  03 yLo yHi n <n*12 bytes>  (n=4, last packet may be fewer).
Raster is 1bpp MSB-first, bit1=burn.

Run from Terminal.app, printer on with a label loaded:
    cd /Users/junaid/Documents/code/bluetooth/phase4
    uv run print_test.py --dry-run
    uv run print_test.py
"""

import argparse
import asyncio
import sys

from PIL import Image, ImageDraw

ADDR = "1E69E259-0979-691E-B86D-C6BD6BE11EB9"
WRITE_UUID = "0000fff1-0000-1000-8000-00805f9b34fb"
NOTIFY_UUID = "0000fff4-0000-1000-8000-00805f9b34fb"

OP_INIT = bytes([0x01])
OP_BEGIN = bytes([0x04])
OP_END = bytes([0x82, 0x82])
OP_BITMAP = 0x03
LINES_PER_PACKET = 4          # encoder uses i7=4 for width==96


def image_header(total_lines: int, label_type: int, density: int,
                 label_len_mm: int = 40, gap_mm: float = 2.0,
                 q: int = 0, offset: int = 0) -> bytes:
    """0x02 draw-image header (G0):
        02 Hlo Hhi Olo Ohi Q labelType R   [K  L*10]   (last 2 bytes: gap only)
    H=total scanlines, labelType 1=continuous / 2=gap, R=density (~19..39),
    K=label length mm, L*10=gap*10 (gap labels only)."""
    h = [0x02,
         total_lines & 0xFF, (total_lines >> 8) & 0xFF,
         offset & 0xFF, (offset >> 8) & 0xFF,
         q & 0xFF, label_type & 0xFF, density & 0xFF]
    if label_type == 2:                                  # gap media
        h += [label_len_mm & 0xFF, int(round(gap_mm * 10)) & 0xFF]
    return bytes(h)


def build_image(pattern: str, width: int, height: int, y_offset: int = 0,
                feed_dots: int = 0) -> Image.Image:
    """Render the pattern in the top `height` rows, optionally shifted by y_offset
    (8 dots = 1mm), on a canvas of `height + feed_dots` rows. The extra `feed_dots`
    are white = a trailing blank ADVANCE (eject/present), counted in the 0x02
    header H so the printer feeds the paper out after burning the content. This is
    the same trick the app's encoder uses for continuous media (the i8 trailing
    feed in t2.i1), ported here to gap media as an explicit option.
    +offset = content moves DOWN (blank at top); -offset = moves UP (top cropped)."""
    if pattern == "black":
        content = Image.new("1", (width, height), 0)
    elif pattern == "white":
        content = Image.new("1", (width, height), 1)
    elif pattern == "marks":
        # 3 full-width bars at top/middle/bottom -> reveals the printable window.
        content = Image.new("1", (width, height), 1)
        d = ImageDraw.Draw(content)
        d.rectangle([0, 0, width - 1, 15], fill=0)                       # TOP bar
        mid = height // 2
        d.rectangle([0, mid - 8, width - 1, mid + 7], fill=0)            # MIDDLE bar
        d.rectangle([0, height - 16, width - 1, height - 1], fill=0)     # BOTTOM bar
        d.rectangle([0, 0, 2, height - 1], fill=0)                       # left edge (orientation)
    else:
        # "box": asymmetric mark -> confirms orientation + bit order.
        content = Image.new("1", (width, height), 1)
        d = ImageDraw.Draw(content)
        d.rectangle([0, 0, width - 1, height - 1], outline=0, width=2)  # border
        d.rectangle([0, 0, 3, height - 1], fill=0)                       # thick LEFT edge
        d.rectangle([0, 0, width - 1, 3], fill=0)                        # thick TOP edge
        sq = min(30, width // 3)
        d.rectangle([6, 6, 6 + sq, 6 + sq], fill=0)                      # square TOP-LEFT
    if y_offset == 0 and feed_dots == 0:
        return content
    canvas = Image.new("1", (width, height + feed_dots), 1)   # white = blank feed
    canvas.paste(content, (0, y_offset))   # PIL crops/blanks for +/- offsets
    return canvas


def pack_rows(img: Image.Image) -> list[bytes]:
    """Group LINES_PER_PACKET scanlines per 0x03 packet: 03 yLo yHi n <n*(W/8)B>."""
    px = img.load()
    w, h = img.size
    bpl = w // 8                       # bytes per line (12 for 96 dots)
    # pad height up to a multiple of LINES_PER_PACKET with white
    pad = (-h) % LINES_PER_PACKET
    packets = []
    y = 0
    while y < h:
        n = min(LINES_PER_PACKET, h - y)
        data = bytearray()
        for line in range(LINES_PER_PACKET):
            row = bytearray(bpl)
            yy = y + line
            if yy < h:                 # padded lines stay white (0x00)
                for x in range(w):
                    if px[x, yy] == 0:               # black -> burn
                        row[x >> 3] |= 0x80 >> (x & 7)
            data += row
        packets.append(bytes([OP_BITMAP, y & 0xFF, (y >> 8) & 0xFF, n]) + bytes(data))
        y += LINES_PER_PACKET
    return packets


def hexs(b: bytes) -> str:
    return b.hex(" ")


def parse_width_dots(status: bytes) -> int | None:
    # status = 01 <bytesLo bytesHi> <dotsLo dotsHi> ...
    if len(status) >= 5 and status[0] == 0x01:
        return int.from_bytes(status[3:5], "little")
    return None


async def run(args) -> None:
    feed_dots = int(round(args.feed * 8))     # 8 dots = 1mm trailing advance
    total_h = args.height + feed_dots          # 0x02 header H counts the feed too

    if args.dry_run:
        img = build_image(args.pattern, args.width, args.height, args.y_offset, feed_dots)
        packets = pack_rows(img)
        print(f"[dry-run] {args.copies}x copy/copies, {args.pattern} "
              f"{args.width}x{args.height}(+{feed_dots} feed)  "
              f"{len(packets)} packets ({LINES_PER_PACKET} lines each, {args.width//8}B/line)")
        hdr = image_header(total_h, args.label_type, args.density,
                           args.label_len, args.gap)
        print(f"  TX 01 / 04")
        print(f"  TX header (02): {hexs(hdr)}   (H={total_h}={args.height}+{feed_dots}, "
              f"type={args.label_type}, density={args.density}, len={args.label_len}mm, "
              f"gap={args.gap}mm)")
        for i, p in enumerate(packets[:3]):
            print(f"  TX pkt{i} (y={p[1]|p[2]<<8}, n={p[3]}): {hexs(p)}")
        if len(packets) > 3:
            print(f"  ... {len(packets)-3} more ...")
        if args.copies > 1:
            print(f"  (each copy is a fresh job repeating the proven single-label "
                  f"sequence: 01 -> 04 -> 02 header -> rows; the 02 gap header "
                  f"re-homes to the next gap between labels)")
        return

    from bleak import BleakClient, BleakScanner
    from bleak.exc import BleakError

    notes: list[bytes] = []
    # progress from notifications: a5 <Plo Phi Olo Ohi Q> -> O = lines printed;
    # a4/a8 = print complete. Used to confirm a label fully printed before we
    # start the next job / disconnect (disconnecting mid-print corrupts state).
    prog = {"O": 0, "done": False}

    def on_notify(_c, data: bytearray):
        b = bytes(data)
        notes.append(b)
        print(f"  RX FFF4 <- {hexs(b)}")
        if not b:
            return
        if b[0] == 0xA5 and len(b) >= 5:
            prog["O"] = b[3] | (b[4] << 8)
        elif b[0] == 0xA4 and len(b) >= 3:
            prog["O"] = b[1] | (b[2] << 8)
            prog["done"] = True
        elif b[0] == 0xA8:
            prog["done"] = True

    print(f"Locating {args.addr} ...")
    dev = await BleakScanner.find_device_by_address(args.addr, timeout=20.0) or args.addr
    try:
        async with BleakClient(dev) as client:
            print(f"CONNECTED {client.address}")
            await client.start_notify(NOTIFY_UUID, on_notify)
            await asyncio.sleep(0.3)

            async def w(data, label):
                await client.write_gatt_char(WRITE_UUID, data, response=False)
                print(f"  TX -> {label}: {hexs(data)}")

            async def wait_printed(target: int, timeout: float) -> bool:
                """Give the label time to physically print before the next job /
                disconnect. The printer prints silently (it only emits a5 in
                RESPONSE to a write, as a request-for-next-row in the app's
                write-without-response pump; with write-with-response we push
                everything and it never reports progress on its own). So this is a
                fixed wait that breaks EARLY only if a real completion notification
                (a4/a8, or a5 with O>=target) does arrive. Returns True if so."""
                loop = asyncio.get_event_loop()
                deadline = loop.time() + timeout
                while loop.time() < deadline:
                    if prog["done"] or prog["O"] >= target:
                        return True
                    await asyncio.sleep(0.1)
                return False

            # reliable writes (response=True) throttle to the printer's buffer
            # drain rate -> no overflow/dropped rows. --fast uses no-response.
            use_response = not args.fast
            width = args.width
            packets: list[bytes] = []

            # Each label is a SEPARATE job = the proven single-label sequence,
            # in order: 01 (init/wake) -> 04 (begin) -> 02 (image header) -> rows.
            # Repeating the whole thing is how the app prints multiple copies for
            # the 9523A (no internal copy loop); the 02 gap header re-homes to the
            # next gap between labels. We confirm each label finished printing
            # (notification) before starting the next job or disconnecting --
            # disconnecting mid-print leaves the printer in a bad state that
            # corrupts the following run.
            for copy in range(args.copies):
                if args.copies > 1:
                    print(f"  --- label {copy + 1}/{args.copies} ---")
                prog["O"] = 0
                prog["done"] = False

                await w(OP_INIT, "init")             # 01: wake + status (width)
                await asyncio.sleep(0.6)

                if copy == 0:
                    for n in notes:                  # auto-detect width from status
                        wd = parse_width_dots(n)
                        if wd:
                            width = wd
                            print(f"  [status] printer reports width = {wd} dots "
                                  f"({wd//8} B/line)")
                            break
                    else:
                        print(f"  [status] no 01 status seen; using --width {width}")
                    img = build_image(args.pattern, width, args.height,
                                      args.y_offset, feed_dots)
                    packets = pack_rows(img)
                    print(f"  encoded {len(packets)} packets for {width}x"
                          f"{args.height}(+{feed_dots} feed)")

                await w(OP_BEGIN, "begin")           # 04: begin data transfer
                await asyncio.sleep(0.2)

                # image header (0x02): total lines (content + feed) + type + density.
                hdr = image_header(total_h, args.label_type, args.density,
                                   args.label_len, args.gap)
                await w(hdr, "header(02)")
                # gap mode: printer feeds to the next gap (homes) after the header.
                # Wait it out so the homing feed doesn't eat our first rows.
                print(f"  waiting {args.header_wait}s for gap homing ...")
                await asyncio.sleep(args.header_wait)

                print(f"  streaming {len(packets)} packets (response={use_response}) ...")
                for i, p in enumerate(packets):
                    try:
                        await client.write_gatt_char(WRITE_UUID, p, response=use_response)
                    except Exception as e:
                        print(f"  write {i} failed ({e}); backing off")
                        await asyncio.sleep(0.2)
                        await client.write_gatt_char(WRITE_UUID, p, response=use_response)
                    if args.delay:
                        await asyncio.sleep(args.delay)

                # Let the label physically print before the next job/disconnect.
                ok = await wait_printed(total_h, args.print_wait)
                print(f"  label {copy + 1}: "
                      f"{'confirmed printed (O=%d)' % prog['O'] if ok else 'printed (silent; waited %.1fs)' % args.print_wait}")
                if copy + 1 < args.copies:
                    await asyncio.sleep(args.copy_settle)

            if args.end_8282:
                await asyncio.sleep(0.2)
                await w(OP_END, "end")
            await asyncio.sleep(0.5)   # final flush before disconnect
            print("done.")
    except BleakError as e:
        print(f"BleakError: {e}", file=sys.stderr)
        if "turned off" in str(e).lower():
            print("Run from Terminal.app and Allow the Bluetooth prompt.", file=sys.stderr)
        sys.exit(1)


def main() -> None:
    ap = argparse.ArgumentParser()
    ap.add_argument("--addr", default=ADDR)
    ap.add_argument("--pattern", choices=["box", "marks", "black", "white"], default="box")
    ap.add_argument("--width", type=int, default=96, help="fallback width in dots if status absent")
    ap.add_argument("--height", type=int, default=278, help="label height in dots (known-good for 12x40mm gap)")
    ap.add_argument("--delay", type=float, default=0.0, help="extra inter-packet delay (s)")
    ap.add_argument("--fast", action="store_true", help="write-without-response (may drop rows)")
    ap.add_argument("--density", type=int, default=39, help="0x02 header density byte (~19..39; was 0=faded)")
    ap.add_argument("--label-type", type=int, default=2, help="0x02 label type: 1=continuous, 2=gap")
    ap.add_argument("--label-len", type=int, default=40, help="gap label length in mm (header K byte)")
    ap.add_argument("--gap", type=float, default=2.0, help="gap between labels in mm (header L*10)")
    ap.add_argument("--y-offset", type=int, default=0, help="blank lines at top to shift content down (8 dots = 1mm)")
    ap.add_argument("--feed", type=float, default=0.0, help="trailing blank advance in mm to eject/present the label after printing (added to header H)")
    ap.add_argument("--copies", type=int, default=1, help="print N labels; each is a fresh 01->04->02->rows job, re-homing between (clean multi-label runs)")
    ap.add_argument("--copy-settle", type=float, default=0.8, help="extra seconds between labels (after the print wait), before the next job")
    ap.add_argument("--print-wait", type=float, default=3.0, help="seconds to let a label physically print before next job/disconnect (breaks early on a4/a8)")
    ap.add_argument("--header-wait", type=float, default=1.5, help="seconds to wait after 0x02 header for gap homing")
    ap.add_argument("--end-8282", action="store_true", help="also send 82 82 after rows")
    ap.add_argument("--dry-run", action="store_true")
    asyncio.run(run(ap.parse_args()))


if __name__ == "__main__":
    main()
