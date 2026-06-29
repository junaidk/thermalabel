package main

import (
	"bytes"
	"encoding/hex"
	"strings"
	"testing"
)

// Parity oracle: captured from `phase4/print_test.py --dry-run` (box 96x278 gap).

func hexb(s string) []byte {
	b, err := hex.DecodeString(strings.ReplaceAll(s, " ", ""))
	if err != nil {
		panic(err)
	}
	return b
}

func TestImageHeaderBoxGap(t *testing.T) {
	// box 96x278, gap (type 2), density 39, len 40mm, gap 2.0mm
	got := imageHeader(278, 2, 39, 40, 2.0)
	want := hexb("02 16 01 00 00 00 02 27 28 14")
	if !bytes.Equal(got, want) {
		t.Fatalf("header\n got %x\nwant %x", got, want)
	}
}

func TestImageHeaderContinuousOmitsGapBytes(t *testing.T) {
	// continuous (type 1) must NOT append the K / L*10 bytes.
	got := imageHeader(278, 1, 39, 40, 2.0)
	want := hexb("02 16 01 00 00 00 01 27")
	if !bytes.Equal(got, want) {
		t.Fatalf("continuous header\n got %x\nwant %x", got, want)
	}
}

func TestPackRowsPacketCount(t *testing.T) {
	got := packRows(buildBox(96, 278))
	if len(got) != 70 { // ceil(278/4) = 70
		t.Fatalf("packet count = %d, want 70", len(got))
	}
}

func TestPackRowsPacket0(t *testing.T) {
	// y=0..3 is the thick top edge: all burn -> 03 00 00 04 + 48*0xff
	got := packRows(buildBox(96, 278))[0]
	want := append(hexb("03 00 00 04"), bytes.Repeat([]byte{0xff}, 48)...)
	if !bytes.Equal(got, want) {
		t.Fatalf("pkt0\n got %x\nwant %x", got, want)
	}
}

func TestPackRowsPacket1(t *testing.T) {
	got := packRows(buildBox(96, 278))[1]
	want := hexb(
		"03 04 00 04 " +
			"f0 00 00 00 00 00 00 00 00 00 00 03 " + // y=4 left edge + right border
			"f0 00 00 00 00 00 00 00 00 00 00 03 " + // y=5
			"f3 ff ff ff f8 00 00 00 00 00 00 03 " + // y=6 corner square begins
			"f3 ff ff ff f8 00 00 00 00 00 00 03") //   y=7
	if !bytes.Equal(got, want) {
		t.Fatalf("pkt1\n got %x\nwant %x", got, want)
	}
}

func TestPackRowsLastPacketShortCount(t *testing.T) {
	// 278 = 69*4 + 2, so the last packet reports n=2, but (matching
	// print_test.py) still carries a full linesPerPacket of data; the 2 extra
	// lines stay white. y index = 69*4 = 276 -> 0x0114 little-endian = 14 01.
	pkts := packRows(buildBox(96, 278))
	last := pkts[len(pkts)-1]
	if last[3] != 2 {
		t.Fatalf("last packet n = %d, want 2", last[3])
	}
	// header(4) + 4 lines * 12 bytes = 52
	if len(last) != 52 {
		t.Fatalf("last packet len = %d, want 52", len(last))
	}
	if last[1] != 0x14 || last[2] != 0x01 {
		t.Fatalf("last packet y = %02x %02x, want 14 01", last[1], last[2])
	}
	// real lines 276,277 are the bottom thick border (all burn); the 2 padding
	// lines 278,279 are white.
	if !bytes.Equal(last[4:28], bytes.Repeat([]byte{0xff}, 24)) {
		t.Fatalf("last packet content lines\n got %x\nwant 24*0xff", last[4:28])
	}
	if !bytes.Equal(last[28:52], bytes.Repeat([]byte{0x00}, 24)) {
		t.Fatalf("last packet padding lines\n got %x\nwant 24*0x00", last[28:52])
	}
}
