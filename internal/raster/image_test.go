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

func TestLoadImageTransparentRegionNotBurned(t *testing.T) {
	// A PNG with a transparent left half and an opaque-black right half.
	// Transparent pixels must resolve toward white (no burn), not black.
	w, h := 48, 24
	src := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			if x < w/2 {
				src.SetNRGBA(x, y, color.NRGBA{0, 0, 0, 0}) // fully transparent
			} else {
				src.SetNRGBA(x, y, color.NRGBA{0, 0, 0, 255}) // opaque black
			}
		}
	}
	path := filepath.Join(t.TempDir(), "alpha.png")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, src); err != nil {
		f.Close()
		t.Fatal(err)
	}
	f.Close()

	img, err := LoadImage(path, 96)
	if err != nil {
		t.Fatal(err)
	}
	leftBurn, rightBurn := 0, 0
	for y := 0; y < img.H; y++ {
		for x := 0; x < img.W; x++ {
			if img.Px[y*img.W+x] {
				if x < img.W/2 {
					leftBurn++
				} else {
					rightBurn++
				}
			}
		}
	}
	if leftBurn != 0 {
		t.Fatalf("transparent half should have no burn, got %d", leftBurn)
	}
	if rightBurn == 0 {
		t.Fatal("opaque-black half should burn")
	}
}
