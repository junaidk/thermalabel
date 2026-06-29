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
