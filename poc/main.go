// Phase 5 POC — Go full-print proof of control for the Vson WP9523A.
//
// Ports the entire validated print path (phase4/print_test.py) to Go using
// tinygo.org/x/bluetooth, to prove the Go BLE stack can drive the printer on
// macOS before committing to the real cmd/labelprint + internal/* layout.
//
// Sequence (notes/phase3-protocol-spec.md):
//   scan(by name) -> connect -> discover FFF0 -> cache FFF1(write)/FFF4(notify)
//   -> subscribe FFF4 -> 01 (read width from status) -> 04 -> 02 header
//   -> wait gap-homing -> stream 03 rows (write-with-response) -> print-wait.
//
// Run from Terminal.app (needs the Bluetooth permission prompt):
//   cd phase5/poc && go run . --dry-run      # no hardware, dump bytes
//   go run .                                  # connect + print a box label
package main

import (
	"flag"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"

	"tinygo.org/x/bluetooth"
)

const (
	deviceName = "9523A_1AE5"
	widthDots  = 96  // fallback; the printer self-reports in the 01 status
	heightDef  = 278 // known-good for 12x40mm gap media
)

var (
	svcUUID    = bluetooth.New16BitUUID(0xFFF0)
	writeUUID  = bluetooth.New16BitUUID(0xFFF1)
	notifyUUID = bluetooth.New16BitUUID(0xFFF4)
)

type opts struct {
	addr       string
	density    int
	height     int
	feedMM     float64
	headerWait  time.Duration
	printWait   time.Duration
	scanTimeout time.Duration
	dryRun      bool
	list        bool
}

func main() {
	var o opts
	flag.StringVar(&o.addr, "addr", "", "CoreBluetooth peripheral UUID to match (default: match by name "+deviceName+")")
	flag.IntVar(&o.density, "density", 39, "0x02 header density byte (~19..39)")
	flag.IntVar(&o.height, "height", heightDef, "label height in dots")
	flag.Float64Var(&o.feedMM, "feed", 0, "trailing blank advance in mm to eject the label (added to header H)")
	flag.DurationVar(&o.headerWait, "header-wait", 1500*time.Millisecond, "wait after 0x02 header for gap homing")
	flag.DurationVar(&o.printWait, "print-wait", 3*time.Second, "wait for the label to print before disconnect (breaks early on a4/a8)")
	flag.DurationVar(&o.scanTimeout, "scan-timeout", 20*time.Second, "give up scanning if the printer is not found")
	flag.BoolVar(&o.dryRun, "dry-run", false, "build and dump bytes; send nothing")
	flag.BoolVar(&o.list, "list", false, "scan and list all BLE devices seen, then exit")
	flag.Parse()

	if err := run(o); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run(o opts) error {
	feedDots := int(o.feedMM*8 + 0.5) // 8 dots = 1mm
	totalH := o.height + feedDots
	// gap media, label-len 40mm, gap 2.0mm (known-good)
	header := imageHeader(totalH, 2, o.density, 40, 2.0)

	if o.dryRun {
		// width is unknown without hardware; use the fallback for the dump.
		img := buildBoxFeed(widthDots, o.height, feedDots)
		pkts := packRows(img)
		fmt.Printf("[dry-run] box %dx%d(+%d feed)  %d packets (%d lines each, %dB/line)\n",
			widthDots, o.height, feedDots, len(pkts), linesPerPacket, widthDots/8)
		fmt.Printf("  TX 01 / 04\n")
		fmt.Printf("  TX header (02): % x   (H=%d, type=2, density=%d, len=40mm, gap=2.0mm)\n",
			header, totalH, o.density)
		for i := 0; i < len(pkts) && i < 3; i++ {
			fmt.Printf("  TX pkt%d (y=%d, n=%d): % x\n", i, int(pkts[i][1])|int(pkts[i][2])<<8, pkts[i][3], pkts[i])
		}
		if len(pkts) > 3 {
			fmt.Printf("  ... %d more ...\n", len(pkts)-3)
		}
		return nil
	}

	adapter := bluetooth.DefaultAdapter
	if err := adapter.Enable(); err != nil {
		return fmt.Errorf("enable BLE adapter: %w", err)
	}

	if o.list {
		fmt.Printf("listing all BLE devices for %s (printer should be ON)...\n", o.scanTimeout)
		return listDevices(adapter, o.scanTimeout)
	}

	fmt.Printf("scanning for %q ...\n", deviceName)
	result, err := scan(adapter, o.addr, o.scanTimeout)
	if err != nil {
		return err
	}
	fmt.Printf("found %s (%s, rssi %d)\n", result.LocalName(), result.Address.String(), result.RSSI)

	device, err := adapter.Connect(result.Address, bluetooth.ConnectionParams{})
	if err != nil {
		return fmt.Errorf("connect: %w", err)
	}
	defer device.Disconnect()
	fmt.Println("CONNECTED")

	writeChar, notifyChar, err := discover(device)
	if err != nil {
		return err
	}
	fmt.Println("discovered FFF0 / FFF1(write) / FFF4(notify)")

	st := newStatus()
	if err := notifyChar.EnableNotifications(st.onNotify); err != nil {
		return fmt.Errorf("subscribe FFF4: %w", err)
	}
	fmt.Println("subscribed FFF4")
	time.Sleep(300 * time.Millisecond)

	// write-with-response self-throttles to the printer's buffer drain rate.
	w := func(data []byte, label string) error {
		_, err := writeChar.Write(data)
		fmt.Printf("  TX %s: % x\n", label, data)
		return err
	}

	// 01: init/wake; the reply carries the printer's true width.
	if err := w([]byte{0x01}, "init"); err != nil {
		return err
	}
	time.Sleep(600 * time.Millisecond)
	width := widthDots
	if wd := st.width(); wd > 0 {
		width = wd
		fmt.Printf("  [status] printer reports width = %d dots (%d B/line)\n", wd, wd/8)
	} else {
		fmt.Printf("  [status] no 01 status seen; using fallback width %d\n", width)
	}

	img := buildBoxFeed(width, o.height, feedDots)
	pkts := packRows(img)
	fmt.Printf("  encoded %d packets for %dx%d(+%d feed)\n", len(pkts), width, o.height, feedDots)

	if err := w([]byte{0x04}, "begin"); err != nil {
		return err
	}
	time.Sleep(200 * time.Millisecond)

	if err := w(header, "header(02)"); err != nil {
		return err
	}
	fmt.Printf("  waiting %s for gap homing ...\n", o.headerWait)
	time.Sleep(o.headerWait)

	fmt.Printf("  streaming %d packets (write-with-response) ...\n", len(pkts))
	for i, p := range pkts {
		if _, err := writeChar.Write(p); err != nil {
			return fmt.Errorf("write packet %d: %w", i, err)
		}
	}

	// let the label physically print before disconnect; break early on a4/a8.
	if st.waitPrinted(totalH, o.printWait) {
		fmt.Printf("  confirmed printed (O=%d)\n", st.lines())
	} else {
		fmt.Printf("  printed (silent; waited %s)\n", o.printWait)
	}
	time.Sleep(500 * time.Millisecond) // final flush before disconnect
	fmt.Println("done.")
	return nil
}

// scan returns the first advertisement matching addr (CoreBluetooth UUID) when
// given, else the first whose LocalName == deviceName.
func scan(adapter *bluetooth.Adapter, addr string, timeout time.Duration) (bluetooth.ScanResult, error) {
	var found bluetooth.ScanResult
	var hit bool
	// StopScan after timeout so a missing printer fails cleanly instead of
	// blocking forever.
	timer := time.AfterFunc(timeout, func() { _ = adapter.StopScan() })
	seen := map[string]bool{}
	err := adapter.Scan(func(a *bluetooth.Adapter, r bluetooth.ScanResult) {
		// diagnostic: log every unique device once so we can see what's actually
		// advertising (and under what name) if the match fails.
		key := r.Address.String()
		if !seen[key] {
			seen[key] = true
			fmt.Printf("  saw %s  name=%q  rssi=%d\n", key, r.LocalName(), r.RSSI)
		}
		if matchesPrinter(r.LocalName(), r.Address.String(), addr) && !hit {
			hit = true
			found = r
			_ = a.StopScan()
		}
	})
	timer.Stop()
	if err != nil {
		return found, fmt.Errorf("scan: %w", err)
	}
	if !hit {
		return found, fmt.Errorf("device not found within %s (name %q / addr %q)", timeout, deviceName, addr)
	}
	return found, nil
}

// matchesPrinter reports whether an advertisement is our printer. When wantAddr
// is set it matches the CoreBluetooth UUID case-insensitively; otherwise it
// matches the advertised LocalName, which the printer space-pads
// ("9523A_1AE5        "), so it must be trimmed before comparing.
func matchesPrinter(localName, address, wantAddr string) bool {
	if wantAddr != "" {
		return strings.EqualFold(address, wantAddr)
	}
	return strings.TrimSpace(localName) == deviceName
}

// listDevices scans for the timeout and prints every unique advertisement, then
// returns. Diagnostic only — no connect.
func listDevices(adapter *bluetooth.Adapter, timeout time.Duration) error {
	seen := map[string]bool{}
	n := 0
	timer := time.AfterFunc(timeout, func() { _ = adapter.StopScan() })
	err := adapter.Scan(func(a *bluetooth.Adapter, r bluetooth.ScanResult) {
		key := r.Address.String()
		if seen[key] {
			return
		}
		seen[key] = true
		n++
		fmt.Printf("  [%2d] %s  name=%q  rssi=%d\n", n, key, r.LocalName(), r.RSSI)
	})
	timer.Stop()
	if err != nil {
		return fmt.Errorf("scan: %w", err)
	}
	fmt.Printf("%d device(s) seen.\n", n)
	return nil
}

func discover(device bluetooth.Device) (write, notify bluetooth.DeviceCharacteristic, err error) {
	svcs, err := device.DiscoverServices([]bluetooth.UUID{svcUUID})
	if err != nil {
		return write, notify, fmt.Errorf("discover FFF0: %w", err)
	}
	if len(svcs) == 0 {
		return write, notify, fmt.Errorf("service FFF0 not found")
	}
	chars, err := svcs[0].DiscoverCharacteristics([]bluetooth.UUID{writeUUID, notifyUUID})
	if err != nil {
		return write, notify, fmt.Errorf("discover characteristics: %w", err)
	}
	var gotW, gotN bool
	for _, c := range chars {
		switch c.UUID() {
		case writeUUID:
			write, gotW = c, true
		case notifyUUID:
			notify, gotN = c, true
		}
	}
	if !gotW || !gotN {
		return write, notify, fmt.Errorf("missing FFF1(%v) or FFF4(%v)", gotW, gotN)
	}
	return write, notify, nil
}

// buildBoxFeed renders the box in the top `height` rows on a canvas of
// height+feedDots rows; the extra rows are white = a trailing blank advance,
// counted in the 0x02 header H so the printer ejects the label after burning.
func buildBoxFeed(w, height, feedDots int) *image {
	box := buildBox(w, height)
	if feedDots == 0 {
		return box
	}
	canvas := &image{w: w, h: height + feedDots, px: make([]bool, w*(height+feedDots))}
	copy(canvas.px, box.px)
	return canvas
}

// status tracks notifications from FFF4 (printer status + print progress).
type status struct {
	mu        sync.Mutex
	widthDots int
	linesDone int
	done      bool
}

func newStatus() *status { return &status{} }

func (s *status) onNotify(b []byte) {
	fmt.Printf("  RX FFF4 <- % x\n", b)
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

func (s *status) width() int { s.mu.Lock(); defer s.mu.Unlock(); return s.widthDots }
func (s *status) lines() int { s.mu.Lock(); defer s.mu.Unlock(); return s.linesDone }

// waitPrinted blocks up to timeout, returning true if a completion (a4/a8, or
// a5 with O>=target) arrives. The printer prints silently under
// write-with-response, so this is mostly a fixed delay that can finish early.
func (s *status) waitPrinted(target int, timeout time.Duration) bool {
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
