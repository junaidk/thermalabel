# Phase 5 — Go Production Port (`labelprint` CLI) Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Lift the validated single-file POC ([phase5/poc/](../../../phase5/poc/)) into a clean, tested Go package layout and add real content inputs — `labelprint --text "…"` and `labelprint --image foo.png` — that drive the Vson WP9523A over BLE.

**Architecture:** Three internal packages plus a thin CLI. `internal/raster` is the pure, hardware-free encoder (1-bpp bitmap, `0x02` header, `0x03` row packer) extended with text rendering and image dithering. `internal/transport` owns BLE (scan/connect/discover/subscribe/write) and exposes a tiny `Write`/`Subscribe` surface. `internal/protocol` runs the proven `01→04→02→rows` sequence against a `Transport` interface — so it is fully unit-testable against a fake, with no hardware. Width is auto-detected from the printer's `01` status and passed into a `build(width)` callback, so text/image content renders at the printer's true width. `cmd/labelprint` wires flags to a content builder and the protocol.

**Tech Stack:** Go (go1.26, darwin/arm64). `tinygo.org/x/bluetooth` v0.15.0 (CoreBluetooth). `golang.org/x/image` for font rendering (`font/gofont/goregular` + `font/opentype`) and scaling (`draw`). Stdlib `image/png`, `image/jpeg` for decode.

## Global Constraints

- Module path: `wp9523a`, rooted at `phase5/` (`phase5/go.mod`). The existing `phase5/poc/` is a separate nested module — do NOT touch it.
- Printer protocol is authoritative in [notes/phase3-protocol-spec.md](../../../notes/phase3-protocol-spec.md). Byte output MUST stay byte-for-byte identical to [phase4/print_test.py](../../../phase4/print_test.py) for the box pattern.
- GATT: service `FFF0`, write `FFF1`, notify `FFF4`. No protocol framing — raw opcodes.
- Raster: width is a multiple of 8 (printer reports 96). `0x03` packs exactly `LinesPerPacket = 4` lines of data per packet, padding lines stay white, header `n` reports the real count.
- `0x02` gap header known-good for 12×40 mm gap media: `02 … 02 27 28 14` (type 2, density 39, len 40 mm, gap 2.0 mm). These are the defaults.
- Default density `39`, default label height `278` dots (box self-test), `--header-wait` `1.5s`, `--print-wait` `3s`, `--scan-timeout` `20s`.
- The printer advertises its BLE LocalName space-padded (`"9523A_1AE5        "`) — match with `strings.TrimSpace`. `--addr` matches the CoreBluetooth peripheral UUID case-insensitively.
- Write-with-response (`DeviceCharacteristic.Write`) self-throttles — that is the flow-control mechanism. Do not switch to write-without-response.
- TDD throughout: failing test first, watch it fail, minimal code, watch it pass, commit. `go vet ./...` must stay clean. Hardware-touching code (`internal/transport` BLE calls, the live print path in `cmd`) is validated manually on the printer, not in unit tests.

---

## File Structure

```
phase5/
├── go.mod                          module wp9523a
├── go.sum
├── README.md                       (Task 7) production CLI usage
├── cmd/labelprint/
│   └── main.go                     flags, content-builder selection, dry-run, run
└── internal/
    ├── raster/
    │   ├── raster.go               Image, Header, Pack, BuildBox (lifted, exported)
    │   ├── raster_test.go          byte-parity tests vs the Python
    │   ├── text.go                 RenderText (gofont/goregular + opentype), wrapText
    │   ├── text_test.go
    │   ├── image.go                LoadImage (decode/scale/dither), ditherFloydSteinberg
    │   └── image_test.go
    ├── transport/
    │   ├── transport.go            BLE, Connect, scan, discover, MatchesPrinter
    │   └── transport_test.go       MatchesPrinter tests (no hardware)
    └── protocol/
        ├── protocol.go             Transport iface, Job, Build, Printer, Status
        └── protocol_test.go        Print orchestration vs a fake transport
```

`phase5/poc/` is left untouched (separate module).

---

### Task 1: Module + raster core (encoder)

Lift the proven encoder from the POC into `internal/raster` with exported names. Same bytes, package-qualified.

**Files:**
- Create: `phase5/go.mod`
- Create: `phase5/internal/raster/raster.go`
- Test: `phase5/internal/raster/raster_test.go`

**Interfaces:**
- Consumes: nothing.
- Produces: `raster.LinesPerPacket = 4`; `type Image struct { W, H int; Px []bool }` (`Px[y*W+x] == true` means black/burn); `func New(w, h int) *Image`; `func (*Image) Set(x, y int, black bool)`; `func (*Image) Fill(x0, y0, x1, y1 int, black bool)`; `func Header(total, labelType, density, labelLenMM int, gapMM float64) []byte`; `func Pack(img *Image) [][]byte`; `func BuildBox(w, h int) *Image`.

- [ ] **Step 1: Create the module file**

`phase5/go.mod`:

```
module wp9523a

go 1.26
```

- [ ] **Step 2: Write the failing parity tests**

`phase5/internal/raster/raster_test.go`:

```go
package raster

import (
	"bytes"
	"testing"
)

func TestHeaderBoxGap(t *testing.T) {
	// known-good 12x40mm gap header: H=278, type 2, density 39, len 40, gap 2.0.
	got := Header(278, 2, 39, 40, 2.0)
	want := []byte{0x02, 0x16, 0x01, 0x00, 0x00, 0x00, 0x02, 0x27, 0x28, 0x14}
	if !bytes.Equal(got, want) {
		t.Fatalf("Header = % x, want % x", got, want)
	}
}

func TestHeaderContinuousOmitsGapBytes(t *testing.T) {
	got := Header(278, 1, 39, 40, 2.0)
	if len(got) != 8 {
		t.Fatalf("continuous header len = %d, want 8 (no K/L bytes)", len(got))
	}
}

func TestPackPacketCount(t *testing.T) {
	img := BuildBox(96, 278) // 278 lines / 4 per packet = 70 packets (ceil)
	if n := len(Pack(img)); n != 70 {
		t.Fatalf("packet count = %d, want 70", n)
	}
}

func TestPackPacket0Header(t *testing.T) {
	img := New(96, 8)
	img.Fill(0, 0, 95, 0, true) // top line all black
	pkts := Pack(img)
	// 03 yLo yHi n, then 4 lines * 12 bytes; line 0 = 12x0xff.
	if pkts[0][0] != 0x03 || pkts[0][1] != 0x00 || pkts[0][2] != 0x00 || pkts[0][3] != 0x04 {
		t.Fatalf("packet0 header = % x", pkts[0][:4])
	}
	for i := 4; i < 4+12; i++ {
		if pkts[0][i] != 0xff {
			t.Fatalf("packet0 line0 byte %d = %#x, want 0xff", i, pkts[0][i])
		}
	}
}

func TestPackLastPacketShortCount(t *testing.T) {
	// height 22 -> last packet starts at y=20, n=2, but still carries 4 lines
	// of data (48 bytes), padding lines stay white. Matches print_test.py.
	img := New(96, 22)
	pkts := Pack(img)
	last := pkts[len(pkts)-1]
	if last[1] != 0x14 || last[2] != 0x00 {
		t.Fatalf("last packet y = %d", int(last[1])|int(last[2])<<8)
	}
	if last[3] != 0x02 {
		t.Fatalf("last packet n = %d, want 2", last[3])
	}
	if len(last) != 4+48 {
		t.Fatalf("last packet len = %d, want 52", len(last))
	}
}

func TestBuildBoxHasBorder(t *testing.T) {
	img := BuildBox(96, 40)
	if !img.Px[0] {
		t.Fatal("top-left pixel should be black (border)")
	}
}
```

- [ ] **Step 3: Run tests to verify they fail**

Run: `cd phase5 && go test ./internal/raster/`
Expected: FAIL — `undefined: Header` / `undefined: BuildBox` etc.

- [ ] **Step 4: Write the encoder**

`phase5/internal/raster/raster.go`:

```go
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
```

- [ ] **Step 5: Run tests to verify they pass**

Run: `cd phase5 && go test ./internal/raster/ && go vet ./internal/raster/`
Expected: PASS, vet clean.

- [ ] **Step 6: Commit**

```bash
cd phase5
git add go.mod internal/raster/raster.go internal/raster/raster_test.go 2>/dev/null || true
git commit -m "feat(raster): port WP9523A encoder into internal/raster" 2>/dev/null || echo "no git repo; skipping commit"
```

> Note: this repo is not a git repository (`git rev-parse` fails). Each commit step is best-effort — run it, and if there is no repo it is a no-op. Do not initialize a repo.

---

### Task 2: Text rendering (`RenderText`)

Render newline-separated, word-wrapped text into a 1-bpp `Image` using the bundled Go font (no external assets).

**Files:**
- Create: `phase5/internal/raster/text.go`
- Test: `phase5/internal/raster/text_test.go`
- Modify: `phase5/go.mod` (adds `golang.org/x/image` via `go get`)

**Interfaces:**
- Consumes: `raster.New`, `raster.Image` (Task 1).
- Produces: `func RenderText(text string, width int, ptSize float64) (*Image, error)` — returns an Image of the given width whose height fits the wrapped lines; `func wrapText(text string, width int, face font.Face) []string` (unexported helper).

- [ ] **Step 1: Add the dependency**

Run: `cd phase5 && go get golang.org/x/image@latest`
Expected: `go.mod` now requires `golang.org/x/image`; `go.sum` created.

- [ ] **Step 2: Write the failing test**

`phase5/internal/raster/text_test.go`:

```go
package raster

import "testing"

func TestRenderTextDimensionsAndInk(t *testing.T) {
	img, err := RenderText("Hello", 96, 24)
	if err != nil {
		t.Fatal(err)
	}
	if img.W != 96 {
		t.Fatalf("width = %d, want 96", img.W)
	}
	if img.H <= 0 {
		t.Fatalf("height = %d, want > 0", img.H)
	}
	black := 0
	for _, b := range img.Px {
		if b {
			black++
		}
	}
	if black == 0 {
		t.Fatal("rendered text has no black pixels")
	}
}

func TestRenderTextMultiLineIsTaller(t *testing.T) {
	one, err := RenderText("A", 96, 20)
	if err != nil {
		t.Fatal(err)
	}
	two, err := RenderText("A\nB", 96, 20)
	if err != nil {
		t.Fatal(err)
	}
	if two.H <= one.H {
		t.Fatalf("two lines (%d) should be taller than one (%d)", two.H, one.H)
	}
}

func TestWrapTextSplitsLongInput(t *testing.T) {
	img, err := RenderText("the quick brown fox jumps over the lazy dog", 96, 16)
	if err != nil {
		t.Fatal(err)
	}
	// a long sentence at 16pt cannot fit 96 dots on one line, so it must wrap
	// to a taller bitmap than a single short word.
	short, _ := RenderText("the", 96, 16)
	if img.H <= short.H {
		t.Fatalf("wrapped sentence (%d) should exceed single word (%d)", img.H, short.H)
	}
}
```

- [ ] **Step 3: Run test to verify it fails**

Run: `cd phase5 && go test ./internal/raster/ -run TestRenderText`
Expected: FAIL — `undefined: RenderText`.

- [ ] **Step 4: Write the implementation**

`phase5/internal/raster/text.go`:

```go
package raster

import (
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"strings"

	"golang.org/x/image/font"
	"golang.org/x/image/font/gofont/goregular"
	"golang.org/x/image/font/opentype"
	"golang.org/x/image/math/fixed"
)

// RenderText renders text (newline-separated paragraphs, greedily word-wrapped to
// width) at the given point size into a 1-bpp Image. Height is computed from the
// wrapped line count. Uses the bundled Go font, so no external font files.
func RenderText(text string, width int, ptSize float64) (*Image, error) {
	f, err := opentype.Parse(goregular.TTF)
	if err != nil {
		return nil, fmt.Errorf("parse font: %w", err)
	}
	face, err := opentype.NewFace(f, &opentype.FaceOptions{
		Size: ptSize, DPI: 72, Hinting: font.HintingFull,
	})
	if err != nil {
		return nil, fmt.Errorf("new face: %w", err)
	}
	defer face.Close()

	lines := wrapText(text, width, face)
	m := face.Metrics()
	lineH := (m.Ascent + m.Descent).Ceil()
	if lineH <= 0 {
		lineH = int(ptSize) + 2
	}
	const pad = 2
	height := pad*2 + lineH*len(lines)

	// Render black text on a white grayscale canvas, then threshold to 1-bpp.
	canvas := image.NewGray(image.Rect(0, 0, width, height))
	draw.Draw(canvas, canvas.Bounds(), image.NewUniform(color.Gray{Y: 255}), image.Point{}, draw.Src)
	d := &font.Drawer{Dst: canvas, Src: image.NewUniform(color.Gray{Y: 0}), Face: face}
	y := pad + m.Ascent.Ceil()
	for _, ln := range lines {
		d.Dot = fixed.P(pad, y)
		d.DrawString(ln)
		y += lineH
	}

	img := New(width, height)
	for yy := 0; yy < height; yy++ {
		for xx := 0; xx < width; xx++ {
			if canvas.GrayAt(xx, yy).Y < 128 { // dark -> burn
				img.Px[yy*width+xx] = true
			}
		}
	}
	return img, nil
}

// wrapText greedily word-wraps each newline-separated paragraph to fit width.
// Empty paragraphs produce a blank line.
func wrapText(text string, width int, face font.Face) []string {
	var out []string
	for _, para := range strings.Split(text, "\n") {
		words := strings.Fields(para)
		if len(words) == 0 {
			out = append(out, "")
			continue
		}
		line := words[0]
		for _, word := range words[1:] {
			trial := line + " " + word
			if font.MeasureString(face, trial).Ceil() <= width {
				line = trial
			} else {
				out = append(out, line)
				line = word
			}
		}
		out = append(out, line)
	}
	return out
}
```

- [ ] **Step 5: Run tests to verify they pass**

Run: `cd phase5 && go mod tidy && go test ./internal/raster/ && go vet ./internal/raster/`
Expected: PASS, vet clean.

- [ ] **Step 6: Commit**

```bash
cd phase5
git add go.mod go.sum internal/raster/text.go internal/raster/text_test.go 2>/dev/null || true
git commit -m "feat(raster): render text labels with the bundled Go font" 2>/dev/null || echo "no git repo; skipping commit"
```

---

### Task 3: Image loading + dithering (`LoadImage`)

Decode a PNG/JPEG, scale to printer width preserving aspect, Floyd–Steinberg dither to 1-bpp.

**Files:**
- Create: `phase5/internal/raster/image.go`
- Test: `phase5/internal/raster/image_test.go`

**Interfaces:**
- Consumes: `raster.New`, `raster.Image` (Task 1).
- Produces: `func LoadImage(path string, width int) (*Image, error)`; `func ditherFloydSteinberg(g *image.Gray) *Image` (unexported helper).

- [ ] **Step 1: Write the failing test**

`phase5/internal/raster/image_test.go`:

```go
package raster

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

// writeTestPNG makes a w*h PNG split half white / half black down the middle.
func writeTestPNG(t *testing.T, w, h int) string {
	t.Helper()
	img := image.NewGray(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if x < w/2 {
				img.SetGray(x, y, color.Gray{Y: 255}) // white
			} else {
				img.SetGray(x, y, color.Gray{Y: 0}) // black
			}
		}
	}
	path := filepath.Join(t.TempDir(), "t.png")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadImageScalesToWidthAndAspect(t *testing.T) {
	path := writeTestPNG(t, 48, 24) // 2:1
	img, err := LoadImage(path, 96)
	if err != nil {
		t.Fatal(err)
	}
	if img.W != 96 {
		t.Fatalf("width = %d, want 96", img.W)
	}
	if img.H != 48 { // 96 * 24/48
		t.Fatalf("height = %d, want 48 (aspect preserved)", img.H)
	}
}

func TestLoadImageDithersDarkSide(t *testing.T) {
	path := writeTestPNG(t, 48, 24)
	img, err := LoadImage(path, 96)
	if err != nil {
		t.Fatal(err)
	}
	// the right (black) half must carry far more burn than the left (white) half.
	leftBlack, rightBlack := 0, 0
	for y := 0; y < img.H; y++ {
		for x := 0; x < img.W; x++ {
			if img.Px[y*img.W+x] {
				if x < img.W/2 {
					leftBlack++
				} else {
					rightBlack++
				}
			}
		}
	}
	if rightBlack <= leftBlack {
		t.Fatalf("dark side burn (%d) should exceed light side (%d)", rightBlack, leftBlack)
	}
}

func TestLoadImageMissingFile(t *testing.T) {
	if _, err := LoadImage("/no/such/file.png", 96); err == nil {
		t.Fatal("expected error for missing file")
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `cd phase5 && go test ./internal/raster/ -run TestLoadImage`
Expected: FAIL — `undefined: LoadImage`.

- [ ] **Step 3: Write the implementation**

`phase5/internal/raster/image.go`:

```go
package raster

import (
	"fmt"
	"image"
	_ "image/jpeg" // register JPEG decoder
	_ "image/png"  // register PNG decoder
	"os"

	xdraw "golang.org/x/image/draw"
)

// LoadImage decodes a PNG/JPEG file, scales it to width preserving aspect ratio,
// converts to grayscale, and Floyd–Steinberg dithers to a 1-bpp Image (dark
// pixels -> burn). width should be a multiple of 8 (the printer reports 96).
func LoadImage(path string, width int) (*Image, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	src, _, err := image.Decode(f)
	if err != nil {
		return nil, fmt.Errorf("decode %s: %w", path, err)
	}
	b := src.Bounds()
	if b.Dx() == 0 || b.Dy() == 0 {
		return nil, fmt.Errorf("empty image %s", path)
	}
	height := int(float64(width) * float64(b.Dy()) / float64(b.Dx()))
	if height < 1 {
		height = 1
	}

	scaled := image.NewGray(image.Rect(0, 0, width, height))
	xdraw.CatmullRom.Scale(scaled, scaled.Bounds(), src, b, xdraw.Over, nil)
	return ditherFloydSteinberg(scaled), nil
}

// ditherFloydSteinberg converts a grayscale image to 1-bpp via error diffusion.
func ditherFloydSteinberg(g *image.Gray) *Image {
	w, h := g.Bounds().Dx(), g.Bounds().Dy()
	buf := make([]float64, w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			buf[y*w+x] = float64(g.GrayAt(g.Bounds().Min.X+x, g.Bounds().Min.Y+y).Y)
		}
	}
	img := New(w, h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			old := buf[y*w+x]
			newv := 255.0
			if old < 128 { // dark -> burn
				newv = 0
				img.Px[y*w+x] = true
			}
			qerr := old - newv
			if x+1 < w {
				buf[y*w+x+1] += qerr * 7 / 16
			}
			if y+1 < h {
				if x > 0 {
					buf[(y+1)*w+x-1] += qerr * 3 / 16
				}
				buf[(y+1)*w+x] += qerr * 5 / 16
				if x+1 < w {
					buf[(y+1)*w+x+1] += qerr * 1 / 16
				}
			}
		}
	}
	return img
}
```

- [ ] **Step 4: Run tests to verify they pass**

Run: `cd phase5 && go test ./internal/raster/ && go vet ./internal/raster/`
Expected: PASS, vet clean.

- [ ] **Step 5: Commit**

```bash
cd phase5
git add internal/raster/image.go internal/raster/image_test.go 2>/dev/null || true
git commit -m "feat(raster): load and Floyd-Steinberg dither image labels" 2>/dev/null || echo "no git repo; skipping commit"
```

---

### Task 4: Transport (BLE + matcher)

Lift BLE scan/connect/discover and `MatchesPrinter` into `internal/transport`, exposing the `Write`/`Subscribe` surface protocol needs.

**Files:**
- Create: `phase5/internal/transport/transport.go`
- Test: `phase5/internal/transport/transport_test.go`

**Interfaces:**
- Consumes: nothing from sibling packages.
- Produces: `transport.DeviceName = "9523A_1AE5"`; `func MatchesPrinter(localName, address, wantAddr string) bool`; `type BLE struct{…}` with methods `Write(data []byte) error`, `Subscribe(cb func([]byte)) error`, `Disconnect() error`; `func Connect(addr string, scanTimeout time.Duration) (*BLE, error)`; `func List(scanTimeout time.Duration) error` (diagnostic). `*BLE` satisfies `protocol.Transport` (Task 5).

- [ ] **Step 1: Add the BLE dependency**

Run: `cd phase5 && go get tinygo.org/x/bluetooth@v0.15.0`
Expected: `go.mod` requires `tinygo.org/x/bluetooth v0.15.0`.

- [ ] **Step 2: Write the failing test (matcher only — no hardware)**

`phase5/internal/transport/transport_test.go`:

```go
package transport

import "testing"

func TestMatchesPrinterByPaddedName(t *testing.T) {
	if !MatchesPrinter("9523A_1AE5        ", "1e69e259-0979-691e-b86d-c6bd6be11eb9", "") {
		t.Fatal("space-padded name should match")
	}
}

func TestMatchesPrinterByAddressCaseInsensitive(t *testing.T) {
	if !MatchesPrinter("", "1e69e259-0979-691e-b86d-c6bd6be11eb9", "1E69E259-0979-691E-B86D-C6BD6BE11EB9") {
		t.Fatal("address should match case-insensitively")
	}
}

func TestMatchesPrinterRejectsOtherDevices(t *testing.T) {
	if MatchesPrinter("S38 DBA8 LE", "ff03798d-0cdc-9bba-79fc-2baccdb24ef4", "") {
		t.Fatal("unrelated device should not match by name")
	}
}

func TestMatchesPrinterAddressTakesPrecedence(t *testing.T) {
	if MatchesPrinter("9523A_1AE5        ", "deadbeef-0000-0000-0000-000000000000", "1e69e259-0979-691e-b86d-c6bd6be11eb9") {
		t.Fatal("wrong address must not match even with the right name")
	}
}
```

- [ ] **Step 3: Run test to verify it fails**

Run: `cd phase5 && go test ./internal/transport/`
Expected: FAIL — `undefined: MatchesPrinter`.

- [ ] **Step 4: Write the implementation**

`phase5/internal/transport/transport.go`:

```go
// Package transport drives the WP9523A over BLE GATT (service FFF0, write FFF1,
// notify FFF4) using tinygo.org/x/bluetooth. It exposes a small Write/Subscribe
// surface so internal/protocol can be tested against a fake.
package transport

import (
	"fmt"
	"strings"
	"time"

	"tinygo.org/x/bluetooth"
)

// DeviceName is the printer's (trimmed) advertised BLE LocalName.
const DeviceName = "9523A_1AE5"

var (
	svcUUID    = bluetooth.New16BitUUID(0xFFF0)
	writeUUID  = bluetooth.New16BitUUID(0xFFF1)
	notifyUUID = bluetooth.New16BitUUID(0xFFF4)
)

// MatchesPrinter reports whether an advertisement is our printer. When wantAddr
// is set it matches the CoreBluetooth peripheral UUID case-insensitively;
// otherwise it matches the advertised LocalName, which the printer space-pads
// ("9523A_1AE5        "), so it must be trimmed before comparing.
func MatchesPrinter(localName, address, wantAddr string) bool {
	if wantAddr != "" {
		return strings.EqualFold(address, wantAddr)
	}
	return strings.TrimSpace(localName) == DeviceName
}

// BLE is a connected printer transport. It satisfies protocol.Transport.
type BLE struct {
	device     bluetooth.Device
	writeChar  bluetooth.DeviceCharacteristic
	notifyChar bluetooth.DeviceCharacteristic
}

// Write sends data to FFF1 write-with-response (self-throttling flow control).
func (b *BLE) Write(data []byte) error { _, err := b.writeChar.Write(data); return err }

// Subscribe enables notifications on FFF4.
func (b *BLE) Subscribe(cb func([]byte)) error { return b.notifyChar.EnableNotifications(cb) }

// Disconnect drops the BLE link.
func (b *BLE) Disconnect() error { return b.device.Disconnect() }

// Connect scans for the printer (by addr or name), connects, discovers FFF0 and
// caches FFF1/FFF4.
func Connect(addr string, scanTimeout time.Duration) (*BLE, error) {
	adapter := bluetooth.DefaultAdapter
	if err := adapter.Enable(); err != nil {
		return nil, fmt.Errorf("enable BLE adapter: %w", err)
	}
	result, err := scan(adapter, addr, scanTimeout)
	if err != nil {
		return nil, err
	}
	device, err := adapter.Connect(result.Address, bluetooth.ConnectionParams{})
	if err != nil {
		return nil, fmt.Errorf("connect: %w", err)
	}
	b := &BLE{device: device}
	if err := b.discover(); err != nil {
		_ = device.Disconnect()
		return nil, err
	}
	return b, nil
}

// scan returns the first advertisement matching addr (CoreBluetooth UUID) when
// given, else the first whose trimmed LocalName == DeviceName.
func scan(adapter *bluetooth.Adapter, addr string, timeout time.Duration) (bluetooth.ScanResult, error) {
	var found bluetooth.ScanResult
	var hit bool
	timer := time.AfterFunc(timeout, func() { _ = adapter.StopScan() })
	err := adapter.Scan(func(a *bluetooth.Adapter, r bluetooth.ScanResult) {
		if !hit && MatchesPrinter(r.LocalName(), r.Address.String(), addr) {
			hit = true
			found = r
			_ = a.StopScan()
		}
	})
	timer.Stop()
	if err != nil {
		return found, fmt.Errorf("scan: %w", err)
	}
	if !hit {
		return found, fmt.Errorf("device not found within %s (name %q / addr %q)", timeout, DeviceName, addr)
	}
	return found, nil
}

func (b *BLE) discover() error {
	svcs, err := b.device.DiscoverServices([]bluetooth.UUID{svcUUID})
	if err != nil {
		return fmt.Errorf("discover FFF0: %w", err)
	}
	if len(svcs) == 0 {
		return fmt.Errorf("service FFF0 not found")
	}
	chars, err := svcs[0].DiscoverCharacteristics([]bluetooth.UUID{writeUUID, notifyUUID})
	if err != nil {
		return fmt.Errorf("discover characteristics: %w", err)
	}
	var gotW, gotN bool
	for _, c := range chars {
		switch c.UUID() {
		case writeUUID:
			b.writeChar, gotW = c, true
		case notifyUUID:
			b.notifyChar, gotN = c, true
		}
	}
	if !gotW || !gotN {
		return fmt.Errorf("missing FFF1(%v) or FFF4(%v)", gotW, gotN)
	}
	return nil
}

// List scans for the timeout and prints every unique advertisement, then
// returns. Diagnostic only — no connect.
func List(scanTimeout time.Duration) error {
	adapter := bluetooth.DefaultAdapter
	if err := adapter.Enable(); err != nil {
		return fmt.Errorf("enable BLE adapter: %w", err)
	}
	seen := map[string]bool{}
	n := 0
	timer := time.AfterFunc(scanTimeout, func() { _ = adapter.StopScan() })
	err := adapter.Scan(func(a *bluetooth.Adapter, r bluetooth.ScanResult) {
		key := r.Address.String()
		if seen[key] {
			return
		}
		seen[key] = true
		n++
		fmt.Printf("  [%2d] %s  name=%q  rssi=%d\n", n, key, r.LocalName(), r.RSSI)
	})
	timer.Stop()
	if err != nil {
		return fmt.Errorf("scan: %w", err)
	}
	fmt.Printf("%d device(s) seen.\n", n)
	return nil
}
```

- [ ] **Step 5: Run tests + build to verify**

Run: `cd phase5 && go mod tidy && go test ./internal/transport/ && go vet ./internal/transport/`
Expected: PASS (matcher tests), package compiles, vet clean.

- [ ] **Step 6: Commit**

```bash
cd phase5
git add go.mod go.sum internal/transport/transport.go internal/transport/transport_test.go 2>/dev/null || true
git commit -m "feat(transport): BLE central + printer matcher" 2>/dev/null || echo "no git repo; skipping commit"
```

---

### Task 5: Protocol (orchestration, hardware-free testable)

Run the proven `01→04→02→rows` sequence behind a `Transport` interface, with width auto-detect feeding a `build(width)` callback. This is the highest-value new test surface: the whole sequence verified against a fake, no hardware.

**Files:**
- Create: `phase5/internal/protocol/protocol.go`
- Test: `phase5/internal/protocol/protocol_test.go`

**Interfaces:**
- Consumes: `raster.Image`, `raster.New`, `raster.Header`, `raster.Pack` (Task 1). Satisfied by `*transport.BLE` (Task 4).
- Produces:
  - `type Transport interface { Subscribe(onNotify func([]byte)) error; Write(data []byte) error }`
  - `type Job struct { Density, LabelType, LabelLenMM int; GapMM, FeedMM float64; DefaultWidth int; HeaderWait, PrintWait time.Duration }`
  - `type Build func(width int) (*raster.Image, error)`
  - `type Printer struct { … }`, `func New(t Transport, job Job) *Printer`, `func (*Printer) Print(build Build) error`
  - `type Status struct { … }` with `Width() int`, `Lines() int`.

- [ ] **Step 1: Write the failing test**

`phase5/internal/protocol/protocol_test.go`:

```go
package protocol

import (
	"bytes"
	"testing"

	"wp9523a/internal/raster"
)

// fakeTransport records writes and, after the 01 init write, replays a canned
// status notification so width auto-detect has something to read.
type fakeTransport struct {
	writes   [][]byte
	onNotify func([]byte)
	status   []byte // nil = printer reports nothing
}

func (f *fakeTransport) Subscribe(cb func([]byte)) error { f.onNotify = cb; return nil }

func (f *fakeTransport) Write(data []byte) error {
	f.writes = append(f.writes, append([]byte(nil), data...))
	if len(data) == 1 && data[0] == 0x01 && f.status != nil {
		f.onNotify(f.status)
	}
	return nil
}

// newTestPrinter builds a Printer with all real-time sleeps disabled.
func newTestPrinter(t Transport, job Job) *Printer {
	p := New(t, job)
	p.sleep = func(d interface{ String() string }) {} // replaced below; see note
	return p
}

func baseJob() Job {
	return Job{Density: 39, LabelType: 2, LabelLenMM: 40, GapMM: 2.0, DefaultWidth: 96}
}

func TestPrintSequenceAndWidthAutodetect(t *testing.T) {
	f := &fakeTransport{status: []byte{0x01, 0x0c, 0x00, 0x60, 0x00}} // width 96
	p := New(f, baseJob())
	p.sleep = func(_ interface{}) {} // no-op delays
	build := func(width int) (*raster.Image, error) { return raster.BuildBox(width, 8), nil }
	if err := p.Print(build); err != nil {
		t.Fatal(err)
	}
	if len(f.writes) < 4 {
		t.Fatalf("expected >=4 writes, got %d", len(f.writes))
	}
	if !bytes.Equal(f.writes[0], []byte{0x01}) {
		t.Fatalf("write0 = % x, want 01", f.writes[0])
	}
	if !bytes.Equal(f.writes[1], []byte{0x04}) {
		t.Fatalf("write1 = % x, want 04", f.writes[1])
	}
	wantHdr := raster.Header(8, 2, 39, 40, 2.0)
	if !bytes.Equal(f.writes[2], wantHdr) {
		t.Fatalf("write2 = % x, want header % x", f.writes[2], wantHdr)
	}
	// remaining writes are 0x03 row packets (height 8 -> 2 packets).
	rows := f.writes[3:]
	if len(rows) != 2 {
		t.Fatalf("row packets = %d, want 2", len(rows))
	}
	for i, p := range rows {
		if p[0] != 0x03 {
			t.Fatalf("row %d opcode = %#x, want 0x03", i, p[0])
		}
	}
}

func TestPrintFallbackWidthWhenNoStatus(t *testing.T) {
	f := &fakeTransport{status: nil} // printer reports nothing
	job := baseJob()
	job.DefaultWidth = 96
	p := New(f, job)
	p.sleep = func(_ interface{}) {}
	gotWidth := 0
	build := func(width int) (*raster.Image, error) {
		gotWidth = width
		return raster.BuildBox(width, 8), nil
	}
	if err := p.Print(build); err != nil {
		t.Fatal(err)
	}
	if gotWidth != 96 {
		t.Fatalf("build width = %d, want fallback 96", gotWidth)
	}
}

func TestPrintFeedAddsToHeaderHeight(t *testing.T) {
	f := &fakeTransport{status: []byte{0x01, 0x0c, 0x00, 0x60, 0x00}}
	job := baseJob()
	job.FeedMM = 2.0 // +16 dots
	p := New(f, job)
	p.sleep = func(_ interface{}) {}
	build := func(width int) (*raster.Image, error) { return raster.BuildBox(width, 8), nil }
	if err := p.Print(build); err != nil {
		t.Fatal(err)
	}
	wantHdr := raster.Header(8+16, 2, 39, 40, 2.0) // content 8 + 16 feed dots
	if !bytes.Equal(f.writes[2], wantHdr) {
		t.Fatalf("header = % x, want % x (feed added to H)", f.writes[2], wantHdr)
	}
}
```

> Note for the implementer: `Printer.sleep` has type `func(time.Duration)`. The tests assign `func(_ interface{}){}` only as shorthand in this plan text — when you write the code, define `sleep func(time.Duration)` and in the tests assign `p.sleep = func(time.Duration) {}`. Delete the stray `newTestPrinter` helper above; the three tests construct `New(...)` directly and set `p.sleep = func(time.Duration) {}`. (This is the one spot to reconcile the type; everything else is literal.)

- [ ] **Step 2: Run test to verify it fails**

Run: `cd phase5 && go test ./internal/protocol/`
Expected: FAIL — `undefined: New` / `undefined: Printer`.

- [ ] **Step 3: Write the implementation**

`phase5/internal/protocol/protocol.go`:

```go
// Package protocol runs the WP9523A print sequence
// (01 init -> 04 begin -> 02 header -> 03 rows) over any Transport, so it is
// unit-testable against a fake. See notes/phase3-protocol-spec.md.
package protocol

import (
	"fmt"
	"sync"
	"time"

	"wp9523a/internal/raster"
)

// Transport is the minimal BLE surface the protocol needs. *transport.BLE
// implements it; tests use a fake.
type Transport interface {
	Subscribe(onNotify func([]byte)) error
	Write(data []byte) error
}

// Job holds the print parameters for one label.
type Job struct {
	Density      int     // 0x02 header density (~19..39)
	LabelType    int     // 1=continuous, 2=gap
	LabelLenMM   int     // header K (gap only)
	GapMM        float64 // header L*10 (gap only)
	FeedMM       float64 // trailing blank advance to eject (added to header H)
	DefaultWidth int     // fallback if the printer reports no width
	HeaderWait   time.Duration
	PrintWait    time.Duration
}

// Build renders the label content once the printer's true width is known.
type Build func(width int) (*raster.Image, error)

// Printer drives one Transport. sleep is indirected so tests can disable the
// real-time settle delays.
type Printer struct {
	t     Transport
	job   Job
	sleep func(time.Duration)
}

// New returns a Printer using real time.Sleep delays.
func New(t Transport, job Job) *Printer {
	return &Printer{t: t, job: job, sleep: time.Sleep}
}

// Print runs the proven single-label sequence:
//
//	subscribe -> 01 (read width) -> build(width) -> 04 -> 02 header
//	-> wait gap homing -> stream 03 rows -> wait printed.
func (p *Printer) Print(build Build) error {
	st := &Status{}
	if err := p.t.Subscribe(st.onNotify); err != nil {
		return fmt.Errorf("subscribe: %w", err)
	}
	p.sleep(300 * time.Millisecond)

	if err := p.t.Write([]byte{0x01}); err != nil { // init/wake; reply carries width
		return err
	}
	p.sleep(600 * time.Millisecond)
	width := p.job.DefaultWidth
	if wd := st.Width(); wd > 0 {
		width = wd
	}

	img, err := build(width)
	if err != nil {
		return fmt.Errorf("build content: %w", err)
	}

	feedDots := int(p.job.FeedMM*8 + 0.5) // 8 dots = 1mm
	totalH := img.H + feedDots
	if feedDots > 0 { // extend the canvas with white feed rows
		canvas := raster.New(img.W, totalH)
		copy(canvas.Px, img.Px)
		img = canvas
	}

	if err := p.t.Write([]byte{0x04}); err != nil { // begin
		return err
	}
	p.sleep(200 * time.Millisecond)

	header := raster.Header(totalH, p.job.LabelType, p.job.Density, p.job.LabelLenMM, p.job.GapMM)
	if err := p.t.Write(header); err != nil { // 02 image header
		return err
	}
	p.sleep(p.job.HeaderWait) // gap homing

	for i, pkt := range raster.Pack(img) {
		if err := p.t.Write(pkt); err != nil {
			return fmt.Errorf("write packet %d: %w", i, err)
		}
	}

	st.waitPrinted(totalH, p.job.PrintWait) // best-effort; printer prints silently
	p.sleep(500 * time.Millisecond)         // final flush before caller disconnects
	return nil
}

// Status tracks FFF4 notifications (printer status + print progress).
type Status struct {
	mu        sync.Mutex
	widthDots int
	linesDone int
	done      bool
}

func (s *Status) onNotify(b []byte) {
	if len(b) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case b[0] == 0x01 && len(b) >= 5: // status: width(dots) = b[3] | b[4]<<8
		s.widthDots = int(b[3]) | int(b[4])<<8
	case b[0] == 0xA5 && len(b) >= 5: // progress: O = lines printed
		s.linesDone = int(b[3]) | int(b[4])<<8
	case b[0] == 0xA4 && len(b) >= 3:
		s.linesDone = int(b[1]) | int(b[2])<<8
		s.done = true
	case b[0] == 0xA8:
		s.done = true
	}
}

// Width returns the printer-reported width in dots (0 if none seen).
func (s *Status) Width() int { s.mu.Lock(); defer s.mu.Unlock(); return s.widthDots }

// Lines returns the printer-reported lines printed.
func (s *Status) Lines() int { s.mu.Lock(); defer s.mu.Unlock(); return s.linesDone }

// waitPrinted blocks up to timeout, returning true if a completion (a4/a8, or a5
// with O>=target) arrives. With timeout 0 it returns immediately.
func (s *Status) waitPrinted(target int, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		s.mu.Lock()
		ok := s.done || s.linesDone >= target
		s.mu.Unlock()
		if ok {
			return true
		}
		time.Sleep(100 * time.Millisecond)
	}
	return false
}
```

- [ ] **Step 4: Run tests to verify they pass**

Run: `cd phase5 && go test ./internal/protocol/ && go vet ./internal/protocol/`
Expected: PASS, vet clean. (With `p.sleep` no-op and `PrintWait` zero, tests run instantly.)

- [ ] **Step 5: Commit**

```bash
cd phase5
git add internal/protocol/protocol.go internal/protocol/protocol_test.go 2>/dev/null || true
git commit -m "feat(protocol): print sequence orchestration with width autodetect" 2>/dev/null || echo "no git repo; skipping commit"
```

---

### Task 6: CLI (`cmd/labelprint`)

Wire flags to a content builder (`--text` / `--image` / default box), `--dry-run`, `--list`, and the live print path.

**Files:**
- Create: `phase5/cmd/labelprint/main.go`
- Test: `phase5/cmd/labelprint/main_test.go`

**Interfaces:**
- Consumes: `raster.{Image,New,Header,Pack,BuildBox,RenderText,LoadImage}` (Tasks 1–3), `transport.{Connect,List}` (Task 4), `protocol.{New,Job,Build}` (Task 5).
- Produces: CLI binary `labelprint`. Testable seam: `func contentBuilder(o opts) protocol.Build` and `type opts struct{…}`.

- [ ] **Step 1: Write the failing test (builder selection — no hardware)**

`phase5/cmd/labelprint/main_test.go`:

```go
package main

import "testing"

func TestContentBuilderDefaultsToBox(t *testing.T) {
	o := opts{height: 40}
	img, err := contentBuilder(o)(96)
	if err != nil {
		t.Fatal(err)
	}
	if img.W != 96 || img.H != 40 {
		t.Fatalf("box = %dx%d, want 96x40", img.W, img.H)
	}
}

func TestContentBuilderText(t *testing.T) {
	o := opts{text: "Hi", fontSize: 24}
	img, err := contentBuilder(o)(96)
	if err != nil {
		t.Fatal(err)
	}
	if img.W != 96 || img.H <= 0 {
		t.Fatalf("text image = %dx%d", img.W, img.H)
	}
}

func TestContentBuilderImageMissingFileErrors(t *testing.T) {
	o := opts{imagePath: "/no/such/file.png"}
	if _, err := contentBuilder(o)(96); err == nil {
		t.Fatal("expected error for missing image file")
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `cd phase5 && go test ./cmd/labelprint/`
Expected: FAIL — `undefined: opts` / `undefined: contentBuilder`.

- [ ] **Step 3: Write the implementation**

`phase5/cmd/labelprint/main.go`:

```go
// Command labelprint drives the Vson WP9523A BLE label printer: print text, an
// image, or a built-in box self-test. Run from Terminal.app (Bluetooth prompt).
//
//	labelprint --text "Hello\nWorld"
//	labelprint --image logo.png
//	labelprint --dry-run            # dump bytes, no hardware
package main

import (
	"flag"
	"fmt"
	"os"
	"time"

	"wp9523a/internal/protocol"
	"wp9523a/internal/raster"
	"wp9523a/internal/transport"
)

const (
	fallbackWidth = 96  // printer self-reports; used for --dry-run and as fallback
	defaultHeight = 278 // known-good box height for 12x40mm gap media
)

type opts struct {
	addr        string
	text        string
	imagePath   string
	fontSize    float64
	density     int
	height      int
	feedMM      float64
	labelType   int
	labelLenMM  int
	gapMM       float64
	headerWait  time.Duration
	printWait   time.Duration
	scanTimeout time.Duration
	dryRun      bool
	list        bool
}

func main() {
	o := parseFlags(os.Args[1:])
	if err := run(o); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func parseFlags(argv []string) opts {
	var o opts
	fs := flag.NewFlagSet("labelprint", flag.ExitOnError)
	fs.StringVar(&o.addr, "addr", "", "CoreBluetooth peripheral UUID to match (default: match by name)")
	fs.StringVar(&o.text, "text", "", "text to print (\\n for line breaks); word-wrapped to width")
	fs.StringVar(&o.imagePath, "image", "", "PNG/JPEG file to print (scaled to width, dithered)")
	fs.Float64Var(&o.fontSize, "font-size", 24, "text point size")
	fs.IntVar(&o.density, "density", 39, "0x02 header density (~19..39)")
	fs.IntVar(&o.height, "height", defaultHeight, "box self-test height in dots (ignored for --text/--image)")
	fs.Float64Var(&o.feedMM, "feed", 0, "trailing blank advance in mm to eject the label")
	fs.IntVar(&o.labelType, "label-type", 2, "0x02 label type: 1=continuous, 2=gap")
	fs.IntVar(&o.labelLenMM, "label-len", 40, "gap label length in mm (header K)")
	fs.Float64Var(&o.gapMM, "gap", 2.0, "gap between labels in mm (header L*10)")
	fs.DurationVar(&o.headerWait, "header-wait", 1500*time.Millisecond, "wait after 0x02 header for gap homing")
	fs.DurationVar(&o.printWait, "print-wait", 3*time.Second, "wait for the label to print before disconnect")
	fs.DurationVar(&o.scanTimeout, "scan-timeout", 20*time.Second, "give up scanning after this long")
	fs.BoolVar(&o.dryRun, "dry-run", false, "build and dump bytes; send nothing")
	fs.BoolVar(&o.list, "list", false, "scan and list all BLE devices, then exit")
	_ = fs.Parse(argv)
	return o
}

// contentBuilder picks the content source: --text, then --image, else the box
// self-test. The returned Build renders at the printer's detected width.
func contentBuilder(o opts) protocol.Build {
	return func(width int) (*raster.Image, error) {
		switch {
		case o.text != "":
			return raster.RenderText(unescapeNewlines(o.text), width, o.fontSize)
		case o.imagePath != "":
			return raster.LoadImage(o.imagePath, width)
		default:
			return raster.BuildBox(width, o.height), nil
		}
	}
}

// unescapeNewlines turns the literal two-character sequence "\n" (as typed on a
// shell) into real newlines for multi-line text.
func unescapeNewlines(s string) string {
	out := make([]rune, 0, len(s))
	rs := []rune(s)
	for i := 0; i < len(rs); i++ {
		if rs[i] == '\\' && i+1 < len(rs) && rs[i+1] == 'n' {
			out = append(out, '\n')
			i++
			continue
		}
		out = append(out, rs[i])
	}
	return string(out)
}

func (o opts) job() protocol.Job {
	return protocol.Job{
		Density:      o.density,
		LabelType:    o.labelType,
		LabelLenMM:   o.labelLenMM,
		GapMM:        o.gapMM,
		FeedMM:       o.feedMM,
		DefaultWidth: fallbackWidth,
		HeaderWait:   o.headerWait,
		PrintWait:    o.printWait,
	}
}

func run(o opts) error {
	if o.dryRun {
		return dryRun(o)
	}
	if o.list {
		fmt.Printf("listing BLE devices for %s (printer should be ON)...\n", o.scanTimeout)
		return transport.List(o.scanTimeout)
	}

	fmt.Printf("scanning for the printer (timeout %s) ...\n", o.scanTimeout)
	ble, err := transport.Connect(o.addr, o.scanTimeout)
	if err != nil {
		return err
	}
	defer ble.Disconnect()
	fmt.Println("connected; printing ...")

	if err := protocol.New(ble, o.job()).Print(contentBuilder(o)); err != nil {
		return err
	}
	fmt.Println("done.")
	return nil
}

// dryRun builds the content at the fallback width and dumps the bytes without
// touching hardware.
func dryRun(o opts) error {
	img, err := contentBuilder(o)(fallbackWidth)
	if err != nil {
		return err
	}
	feedDots := int(o.feedMM*8 + 0.5)
	totalH := img.H + feedDots
	header := raster.Header(totalH, o.labelType, o.density, o.labelLenMM, o.gapMM)
	pkts := raster.Pack(raster.BuildBox(img.W, totalH)) // packet count for totalH
	_ = pkts
	allPkts := packWithFeed(img, feedDots)
	fmt.Printf("[dry-run] %dx%d(+%d feed)  %d packets (%d lines each, %dB/line)\n",
		img.W, img.H, feedDots, len(allPkts), raster.LinesPerPacket, img.W/8)
	fmt.Println("  TX 01 / 04")
	fmt.Printf("  TX header (02): % x   (H=%d, type=%d, density=%d)\n", header, totalH, o.labelType, o.density)
	for i := 0; i < len(allPkts) && i < 3; i++ {
		p := allPkts[i]
		fmt.Printf("  TX pkt%d (y=%d, n=%d): % x\n", i, int(p[1])|int(p[2])<<8, p[3], p)
	}
	if len(allPkts) > 3 {
		fmt.Printf("  ... %d more ...\n", len(allPkts)-3)
	}
	return nil
}

// packWithFeed mirrors protocol's feed handling for the dry-run dump.
func packWithFeed(img *raster.Image, feedDots int) [][]byte {
	if feedDots == 0 {
		return raster.Pack(img)
	}
	canvas := raster.New(img.W, img.H+feedDots)
	copy(canvas.Px, img.Px)
	return raster.Pack(canvas)
}
```

> Implementer note: delete the dead `pkts := … ; _ = pkts` lines if you prefer — they are vestigial. The authoritative packet list is `allPkts := packWithFeed(...)`. Keep `dryRun` output honest (it must reflect `packWithFeed`, not the box).

- [ ] **Step 4: Clean up the dead lines and run tests**

Remove the two `pkts`/`_ = pkts` lines from `dryRun` (they compute nothing used). Then:

Run: `cd phase5 && go test ./cmd/labelprint/ && go vet ./...`
Expected: PASS, vet clean across all packages.

- [ ] **Step 5: Full build + dry-run smoke**

Run:
```bash
cd phase5
go build ./...
go run ./cmd/labelprint --dry-run
go run ./cmd/labelprint --text "Hello\nWorld" --dry-run
```
Expected: builds; each `--dry-run` prints a header line, `TX 01 / 04`, a `02` header, and the first few `03` packets. Text dry-run shows a different packet count than the box.

- [ ] **Step 6: Commit**

```bash
cd phase5
git add cmd/labelprint/main.go cmd/labelprint/main_test.go 2>/dev/null || true
git commit -m "feat(cli): labelprint --text/--image/--dry-run" 2>/dev/null || echo "no git repo; skipping commit"
```

---

### Task 7: Docs + hardware validation

Document the production CLI and validate the three content paths on the printer.

**Files:**
- Create: `phase5/README.md`
- Modify: `README.md` (root, Phase 5 row + next-steps)

**Interfaces:**
- Consumes: the finished CLI.
- Produces: documentation; a recorded hardware validation result.

- [ ] **Step 1: Write `phase5/README.md`**

`phase5/README.md`:

```markdown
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
transport itself is validated on hardware.
```

- [ ] **Step 2: Hardware validation (manual, from Terminal.app)**

Printer ON, 12×40 mm gap label loaded, roll seated. Run each and confirm a label prints:
```bash
cd phase5
go run ./cmd/labelprint                       # box
go run ./cmd/labelprint --text "Hello World"  # text
go run ./cmd/labelprint --image <some.png>    # image
```
Expected: each prints. Record the `01` status width (should be 96) and that rows stream without error. If a run fails to find the printer, use `--list` to confirm the advertised name/UUID (the name is space-padded — already handled).

- [ ] **Step 3: Update the root README**

In `README.md`, change the Phase 5 table row to:

```markdown
| 5 — Go port + CLI | ✅ working | `labelprint` CLI prints text/image/box over BLE ([phase5/](phase5/)). Packages: `internal/{raster,transport,protocol}` + `cmd/labelprint`; full non-BLE logic unit-tested, validated on hardware. |
```

And update the Phase 5 next-steps "Port to Go" item (point 2) to note it is done: the production layout exists in `phase5/` (`cmd/labelprint` + `internal/{raster,transport,protocol}`) with `--text`/`--image`/box, validated on hardware. Leave the alignment-calibration item (point 1) as-is.

- [ ] **Step 4: Commit**

```bash
cd /Users/junaid/Documents/code/bluetooth
git add phase5/README.md README.md 2>/dev/null || true
git commit -m "docs: document labelprint production CLI; mark Phase 5 working" 2>/dev/null || echo "no git repo; skipping commit"
```

---

## Self-Review

**Spec coverage** (against the README Phase 5 goal "labelprint --text … / --image foo.png, exposing density/height/gap/offset" and the three-package layout):
- `internal/transport` (BLE) → Task 4. ✅
- `internal/protocol` (01/04/02/03, header, homing wait, a5 flow control) → Task 5. ✅
- `internal/raster` (1-bpp packer + dithering, 4-lines/packet) → Tasks 1–3. ✅
- `cmd/labelprint --text / --image` exposing density/height/gap → Task 6. ✅
- Bundled-TTF text rendering (user decision) → Task 2. ✅
- Floyd–Steinberg dithering (matches the app) → Task 3. ✅
- Byte-for-byte parity with the Python → Task 1 tests. ✅
- Note: `--offset`/`--copies` from the Python are intentionally **not** in v1 (YAGNI for the first production cut; `--feed` is included because it affects the header). If wanted, add later — `--copies` is "repeat the whole `Print` call per label" and `--y-offset` is "shift content down on the canvas."

**Placeholder scan:** No "TBD"/"handle errors appropriately" placeholders. Two implementer notes call out (a) the `protocol_test.go` `sleep` type reconciliation and (b) the vestigial `pkts` lines in `dryRun` — both are explicit fix instructions, not vague placeholders.

**Type consistency:** `raster.Image{W,H,Px}` used consistently across raster/protocol/cmd. `Header(total, labelType, density, labelLenMM int, gapMM float64)` signature identical in definition (Task 1) and all callers (Tasks 5, 6). `protocol.Build = func(width int) (*raster.Image, error)` matches `contentBuilder`'s return and `Print`'s parameter. `Transport{Subscribe,Write}` defined in Task 5 and satisfied by `*transport.BLE` in Task 4 (same method names/signatures). `Job` fields referenced in Task 6's `opts.job()` all exist in Task 5's `Job`.

## Execution Handoff

**Plan complete and saved to `docs/superpowers/plans/2026-06-29-phase5-go-production-port.md`. Two execution options:**

**1. Subagent-Driven (recommended)** — I dispatch a fresh subagent per task, review between tasks, fast iteration.

**2. Inline Execution** — Execute tasks in this session using executing-plans, batch execution with checkpoints.

**Which approach?**
