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
