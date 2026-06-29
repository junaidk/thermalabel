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
