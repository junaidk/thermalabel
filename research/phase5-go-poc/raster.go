package main

// Pure, hardware-free encoding for the WP9523A. Mirrors phase4/print_test.py so
// the two can be diffed for byte-for-byte parity. See
// notes/phase3-protocol-spec.md.

const linesPerPacket = 4 // encoder uses i7=4 for width==96

// image is a 1-bpp bitmap; px[y*w+x] == true means black (burn).
type image struct {
	w, h int
	px   []bool
}

// imageHeader builds the 0x02 draw-image header (G0):
//
//	02 Hlo Hhi Olo Ohi Q labelType R [K L*10]   (last 2 bytes: gap media only)
//
// total = scanline count, labelType 1=continuous / 2=gap, density ~19..39,
// labelLenMM = K, gapMM*10 = L (gap labels only).
func imageHeader(total, labelType, density, labelLenMM int, gapMM float64) []byte {
	h := []byte{
		0x02,
		byte(total), byte(total >> 8),
		0x00, 0x00, // O = 0
		0x00,             // Q = 0
		byte(labelType),  //
		byte(density),    // R
	}
	if labelType == 2 { // gap media appends K and L*10
		h = append(h, byte(labelLenMM), byte(int(gapMM*10+0.5)))
	}
	return h
}

// buildBox renders the known-good "box" pattern: full border (width 2), a thick
// top edge and thick left edge, and a filled square in the top-left corner.
func buildBox(w, h int) *image {
	img := &image{w: w, h: h, px: make([]bool, w*h)}
	set := func(x, y int) {
		if x >= 0 && x < w && y >= 0 && y < h {
			img.px[y*w+x] = true
		}
	}
	fill := func(x0, y0, x1, y1 int) {
		for y := y0; y <= y1; y++ {
			for x := x0; x <= x1; x++ {
				set(x, y)
			}
		}
	}
	// border, outline width 2
	fill(0, 0, w-1, 1)     // top
	fill(0, h-2, w-1, h-1) // bottom
	fill(0, 0, 1, h-1)     // left
	fill(w-2, 0, w-1, h-1) // right
	// thick top + thick left edges (matches print_test.py box)
	fill(0, 0, w-1, 3)
	fill(0, 0, 3, h-1)
	// filled square in the top-left corner
	sq := min(30, w/3)
	fill(6, 6, 6+sq, 6+sq)
	return img
}

// packRows groups linesPerPacket scanlines per 0x03 packet:
//
//	03 yLo yHi n <n*(w/8) bytes>, 1-bpp MSB-first, bit 1 = burn.
//
// y advances by linesPerPacket; the final packet may carry n<linesPerPacket.
func packRows(img *image) [][]byte {
	bpl := img.w / 8 // bytes per line (12 for 96 dots)
	var packets [][]byte
	for y := 0; y < img.h; y += linesPerPacket {
		n := linesPerPacket
		if rem := img.h - y; rem < n {
			n = rem
		}
		// data is always linesPerPacket lines; lines beyond img.h stay white,
		// but only n is reported in the header (matches print_test.py).
		data := make([]byte, 0, bpl*linesPerPacket)
		for line := range linesPerPacket {
			row := make([]byte, bpl)
			yy := y + line
			if yy < img.h {
				for x := 0; x < img.w; x++ {
					if img.px[yy*img.w+x] { // black -> burn
						row[x>>3] |= 0x80 >> (x & 7)
					}
				}
			}
			data = append(data, row...)
		}
		pkt := append([]byte{0x03, byte(y), byte(y >> 8), byte(n)}, data...)
		packets = append(packets, pkt)
	}
	return packets
}
