package server

import (
	"encoding/base64"
	"testing"
)

func TestDecodeBitmapRoundTrip(t *testing.T) {
	// 8x2 image: row0 = 0b10000001 (x0 and x7 burn), row1 = 0b00000000 (white).
	packed := []byte{0x81, 0x00}
	img, err := decodeBitmap(8, 2, base64.StdEncoding.EncodeToString(packed))
	if err != nil {
		t.Fatal(err)
	}
	if img.W != 8 || img.H != 2 {
		t.Fatalf("dims = %dx%d, want 8x2", img.W, img.H)
	}
	if !img.Px[0] || !img.Px[7] {
		t.Fatalf("row0 x0/x7 should burn: %v", img.Px[:8])
	}
	for x := 1; x < 7; x++ {
		if img.Px[x] {
			t.Fatalf("row0 x%d should be white", x)
		}
	}
	for x := 0; x < 8; x++ {
		if img.Px[8+x] {
			t.Fatalf("row1 x%d should be white", x)
		}
	}
}

func TestDecodeBitmapWrongLength(t *testing.T) {
	// width 8 -> 1 byte/row; 2 rows need 2 bytes, supply 1.
	_, err := decodeBitmap(8, 2, base64.StdEncoding.EncodeToString([]byte{0x00}))
	if err == nil {
		t.Fatal("expected error for short pixel data")
	}
}

func TestDecodeBitmapWidthNotMultipleOf8(t *testing.T) {
	_, err := decodeBitmap(7, 1, base64.StdEncoding.EncodeToString([]byte{0x00}))
	if err == nil {
		t.Fatal("expected error for width not a multiple of 8")
	}
}

func TestDecodeBitmapBadBase64(t *testing.T) {
	_, err := decodeBitmap(8, 1, "not!base64!")
	if err == nil {
		t.Fatal("expected error for invalid base64")
	}
}
