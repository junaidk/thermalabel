package protocol

import (
	"bytes"
	"testing"
	"time"

	"github.com/junaidk/thermalabel/internal/raster"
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

func baseJob() Job {
	return Job{Density: 39, LabelType: 2, LabelLenMM: 40, GapMM: 2.0, DefaultWidth: 96}
}

func TestPrintSequenceAndWidthAutodetect(t *testing.T) {
	f := &fakeTransport{status: []byte{0x01, 0x0c, 0x00, 0x60, 0x00}} // width 96
	p := New(f, baseJob())
	p.sleep = func(time.Duration) {} // no-op delays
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
	p.sleep = func(time.Duration) {}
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
	p.sleep = func(time.Duration) {}
	build := func(width int) (*raster.Image, error) { return raster.BuildBox(width, 8), nil }
	if err := p.Print(build); err != nil {
		t.Fatal(err)
	}
	wantHdr := raster.Header(8+16, 2, 39, 40, 2.0) // content 8 + 16 feed dots
	if !bytes.Equal(f.writes[2], wantHdr) {
		t.Fatalf("header = % x, want % x (feed added to H)", f.writes[2], wantHdr)
	}
}

func TestNewWithSleepUsesInjectedSleep(t *testing.T) {
	f := &fakeTransport{status: []byte{0x01, 0x0c, 0x00, 0x60, 0x00}} // width 96
	n := 0
	p := NewWithSleep(f, baseJob(), func(time.Duration) { n++ })
	build := func(width int) (*raster.Image, error) { return raster.BuildBox(width, 8), nil }
	if err := p.Print(build); err != nil {
		t.Fatal(err)
	}
	if n == 0 {
		t.Fatal("injected sleep was never called")
	}
}
