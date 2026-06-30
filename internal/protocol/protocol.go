// Package protocol runs the WP9523A print sequence
// (01 init -> 04 begin -> 02 header -> 03 rows) over any Transport, so it is
// unit-testable against a fake. See notes/phase3-protocol-spec.md.
package protocol

import (
	"fmt"
	"sync"
	"time"

	"github.com/junaidk/thermalabel/internal/raster"
)

// Transport is the minimal BLE surface the protocol needs. *transport.BLE
// implements it; tests use a fake.
type Transport interface {
	Subscribe(onNotify func([]byte)) error
	Write(data []byte) error
}

// Job holds the print parameters for one label.
type Job struct {
	Density      int     // 0x02 header density (~19..39)
	LabelType    int     // 1=continuous, 2=gap
	LabelLenMM   int     // header K (gap only)
	GapMM        float64 // header L*10 (gap only)
	FeedMM       float64 // trailing blank advance to eject (added to header H)
	DefaultWidth int     // fallback if the printer reports no width
	HeaderWait   time.Duration
	PrintWait    time.Duration
}

// Build renders the label content once the printer's true width is known.
type Build func(width int) (*raster.Image, error)

// Printer drives one Transport. sleep is indirected so tests can disable the
// real-time settle delays.
type Printer struct {
	t     Transport
	job   Job
	sleep func(time.Duration)
}

// New returns a Printer using real time.Sleep delays.
func New(t Transport, job Job) *Printer {
	return &Printer{t: t, job: job, sleep: time.Sleep}
}

// NewWithSleep is New with an injectable sleep, so callers (and tests) can skip
// or shorten the real-time settle delays.
func NewWithSleep(t Transport, job Job, sleep func(time.Duration)) *Printer {
	return &Printer{t: t, job: job, sleep: sleep}
}

// Print runs the proven single-label sequence:
//
//	subscribe -> 01 (read width) -> build(width) -> 04 -> 02 header
//	-> wait gap homing -> stream 03 rows -> wait printed.
func (p *Printer) Print(build Build) error {
	st := &Status{}
	if err := p.t.Subscribe(st.onNotify); err != nil {
		return fmt.Errorf("subscribe: %w", err)
	}
	p.sleep(300 * time.Millisecond)

	if err := p.t.Write([]byte{0x01}); err != nil { // init/wake; reply carries width
		return fmt.Errorf("write init (01): %w", err)
	}
	p.sleep(600 * time.Millisecond)
	width := p.job.DefaultWidth
	if wd := st.Width(); wd > 0 {
		width = wd
	}

	img, err := build(width)
	if err != nil {
		return fmt.Errorf("build content: %w", err)
	}

	feedDots := int(p.job.FeedMM*8 + 0.5) // 8 dots = 1mm
	totalH := img.H + feedDots
	if feedDots > 0 { // extend the canvas with white feed rows
		canvas := raster.New(img.W, totalH)
		copy(canvas.Px, img.Px)
		img = canvas
	}

	if err := p.t.Write([]byte{0x04}); err != nil { // begin
		return fmt.Errorf("write begin (04): %w", err)
	}
	p.sleep(200 * time.Millisecond)

	header := raster.Header(totalH, p.job.LabelType, p.job.Density, p.job.LabelLenMM, p.job.GapMM)
	if err := p.t.Write(header); err != nil { // 02 image header
		return err
	}
	p.sleep(p.job.HeaderWait) // gap homing

	for i, pkt := range raster.Pack(img) {
		if err := p.t.Write(pkt); err != nil {
			return fmt.Errorf("write packet %d: %w", i, err)
		}
	}

	st.waitPrinted(totalH, p.job.PrintWait) // best-effort; printer prints silently
	p.sleep(500 * time.Millisecond)         // final flush before caller disconnects
	return nil
}

// Status tracks FFF4 notifications (printer status + print progress).
type Status struct {
	mu        sync.Mutex
	widthDots int
	linesDone int
	done      bool
}

func (s *Status) onNotify(b []byte) {
	if len(b) == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	switch {
	case b[0] == 0x01 && len(b) >= 5: // status: width(dots) = b[3] | b[4]<<8
		s.widthDots = int(b[3]) | int(b[4])<<8
	case b[0] == 0xA5 && len(b) >= 5: // progress: O = lines printed
		s.linesDone = int(b[3]) | int(b[4])<<8
	case b[0] == 0xA4 && len(b) >= 3:
		s.linesDone = int(b[1]) | int(b[2])<<8
		s.done = true
	case b[0] == 0xA8:
		s.done = true
	}
}

// Width returns the printer-reported width in dots (0 if none seen).
func (s *Status) Width() int { s.mu.Lock(); defer s.mu.Unlock(); return s.widthDots }

// Lines returns the printer-reported lines printed.
func (s *Status) Lines() int { s.mu.Lock(); defer s.mu.Unlock(); return s.linesDone }

// waitPrinted blocks up to timeout, returning true if a completion (a4/a8, or a5
// with O>=target) arrives. With timeout 0 it returns immediately.
func (s *Status) waitPrinted(target int, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		s.mu.Lock()
		ok := s.done || s.linesDone >= target
		s.mu.Unlock()
		if ok {
			return true
		}
		time.Sleep(100 * time.Millisecond)
	}
	return false
}
