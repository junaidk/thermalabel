// Package raster is the pure, hardware-free encoder for the WP9523A. It mirrors
// phase4/print_test.py byte-for-byte. See notes/phase3-protocol-spec.md.
package raster

// LinesPerPacket is the number of scanlines of data per 0x03 packet (i7=4 for
// width 96).
const LinesPerPacket = 4

// Image is a 1-bpp bitmap; Px[y*W+x] == true means black (burn).
type Image struct {
	W, H int
	Px   []bool
}

// New allocates a white (all-false) Image.
func New(w, h int) *Image { return &Image{W: w, H: h, Px: make([]bool, w*h)} }

// Set paints one pixel if in bounds.
func (img *Image) Set(x, y int, black bool) {
	if x >= 0 && x < img.W && y >= 0 && y < img.H {
		img.Px[y*img.W+x] = black
	}
}

// Fill paints the inclusive rectangle [x0,y0]..[x1,y1].
func (img *Image) Fill(x0, y0, x1, y1 int, black bool) {
	for y := y0; y <= y1; y++ {
		for x := x0; x <= x1; x++ {
			img.Set(x, y, black)
		}
	}
}

// Header builds the 0x02 draw-image header:
//
//	02 Hlo Hhi Olo Ohi Q labelType R [K L*10]   (last 2 bytes: gap media only)
//
// total = scanline count, labelType 1=continuous / 2=gap, density ~19..39,
// labelLenMM = K, gapMM*10 = L (gap labels only).
func Header(total, labelType, density, labelLenMM int, gapMM float64) []byte {
	h := []byte{
		0x02,
		byte(total), byte(total >> 8),
		0x00, 0x00, // O = 0
		0x00,            // Q = 0
		byte(labelType), //
		byte(density),   // R
	}
	if labelType == 2 { // gap media appends K and L*10
		h = append(h, byte(labelLenMM), byte(int(gapMM*10+0.5)))
	}
	return h
}

// Pack groups LinesPerPacket scanlines per 0x03 packet:
//
//	03 yLo yHi n <n*(W/8) bytes>, 1-bpp MSB-first, bit 1 = burn.
//
// y advances by LinesPerPacket; the final packet always carries LinesPerPacket
// lines of data (padding lines stay white) but reports the real count in n.
func Pack(img *Image) [][]byte {
	bpl := img.W / 8 // bytes per line (12 for 96 dots)
	var packets [][]byte
	for y := 0; y < img.H; y += LinesPerPacket {
		n := LinesPerPacket
		if rem := img.H - y; rem < n {
			n = rem
		}
		data := make([]byte, 0, bpl*LinesPerPacket)
		for line := 0; line < LinesPerPacket; line++ {
			row := make([]byte, bpl)
			yy := y + line
			if yy < img.H {
				for x := 0; x < img.W; x++ {
					if img.Px[yy*img.W+x] { // black -> burn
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

// BuildBox renders the known-good "box" self-test pattern: full border (width 2),
// a thick top edge and thick left edge, and a filled corner square.
func BuildBox(w, h int) *Image {
	img := New(w, h)
	img.Fill(0, 0, w-1, 1, true)     // top
	img.Fill(0, h-2, w-1, h-1, true) // bottom
	img.Fill(0, 0, 1, h-1, true)     // left
	img.Fill(w-2, 0, w-1, h-1, true) // right
	img.Fill(0, 0, w-1, 3, true)     // thick top edge
	img.Fill(0, 0, 3, h-1, true)     // thick left edge
	sq := min(30, w/3)
	img.Fill(6, 6, 6+sq, 6+sq, true) // corner square
	return img
}
