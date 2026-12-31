// packets.js — builds the WP9523A packets. It gives the same bytes as Header
// and Pack in internal/raster. static/testdata/jobs.json proves this.

const LINES_PER_PACKET = 4;

// header builds the 0x02 image header. Gap labels (labelType 2) add the label
// length and the gap in 0.1 mm.
export function header(total, labelType, density, labelLenMM, gapMM) {
  const h = [0x02, total, total >> 8, 0, 0, 0, labelType, density];
  if (labelType === 2) h.push(labelLenMM, Math.floor(gapMM * 10 + 0.5));
  return Uint8Array.from(h);
}

// rowPackets splits packed rows (width / 8 bytes each) into 0x03 packets. The
// last packet has the full data size, but its count gives only the real rows.
export function rowPackets(packed, width, height) {
  const bpl = width / 8;
  const packets = [];
  for (let y = 0; y < height; y += LINES_PER_PACKET) {
    const pkt = new Uint8Array(4 + bpl * LINES_PER_PACKET);
    pkt.set([0x03, y, y >> 8, Math.min(LINES_PER_PACKET, height - y)]);
    pkt.set(packed.subarray(y * bpl, (y + LINES_PER_PACKET) * bpl), 4);
    packets.push(pkt);
  }
  return packets;
}
