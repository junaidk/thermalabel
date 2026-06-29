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
	for i := range scaled.Pix { // white canvas so transparent source pixels don't invert
		scaled.Pix[i] = 255
	}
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
