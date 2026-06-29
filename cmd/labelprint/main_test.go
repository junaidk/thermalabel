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
