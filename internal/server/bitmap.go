// Package server hosts the labelgui HTTP app: it serves the designer SPA and
// turns posted 1-bpp bitmaps into prints over a persistent BLE connection.
package server

import (
	"encoding/base64"
	"fmt"

	"github.com/junaidk/thermalabel/internal/raster"
)

// decodeBitmap rebuilds a raster.Image from a packed 1-bpp payload (base64 of
// height rows x width/8 bytes, MSB-first, bit 1 = burn) — the inverse of
// raster.Pack's row encoding.
func decodeBitmap(width, height int, b64 string) (*raster.Image, error) {
	if width <= 0 || width%8 != 0 {
		return nil, fmt.Errorf("width must be a positive multiple of 8, got %d", width)
	}
	if height <= 0 {
		return nil, fmt.Errorf("height must be positive, got %d", height)
	}
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return nil, fmt.Errorf("decode pixels: %w", err)
	}
	bpl := width / 8
	if len(raw) != bpl*height {
		return nil, fmt.Errorf("pixel data is %d bytes, want %d (%dx%d)", len(raw), bpl*height, width, height)
	}
	img := raster.New(width, height)
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			if raw[y*bpl+x/8]&(0x80>>(x%8)) != 0 {
				img.Px[y*width+x] = true
			}
		}
	}
	return img, nil
}
