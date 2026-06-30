// Command labelprint drives the Vson WP9523A BLE label printer: print text, an
// image, or a built-in box self-test. Run from Terminal.app (Bluetooth prompt).
//
//	labelprint --text "Hello\nWorld"
//	labelprint --image logo.png
//	labelprint --dry-run            # dump bytes, no hardware
package main

import (
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/junaidk/thermalabel/internal/protocol"
	"github.com/junaidk/thermalabel/internal/raster"
	"github.com/junaidk/thermalabel/internal/transport"
)

const (
	fallbackWidth = 96  // printer self-reports; used for --dry-run and as fallback
	defaultHeight = 278 // known-good box height for 12x40mm gap media
)

type opts struct {
	addr        string
	text        string
	imagePath   string
	fontSize    float64
	density     int
	height      int
	feedMM      float64
	labelType   int
	labelLenMM  int
	gapMM       float64
	headerWait  time.Duration
	printWait   time.Duration
	scanTimeout time.Duration
	dryRun      bool
	list        bool
}

func main() {
	o := parseFlags(os.Args[1:])
	if err := run(o); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func parseFlags(argv []string) opts {
	var o opts
	fs := flag.NewFlagSet("labelprint", flag.ExitOnError)
	fs.StringVar(&o.addr, "addr", "", "CoreBluetooth peripheral UUID to match (default: match by name)")
	fs.StringVar(&o.text, "text", "", "text to print (\\n for line breaks); word-wrapped to width")
	fs.StringVar(&o.imagePath, "image", "", "PNG/JPEG file to print (scaled to width, dithered)")
	fs.Float64Var(&o.fontSize, "font-size", 24, "text point size")
	fs.IntVar(&o.density, "density", 39, "0x02 header density (~19..39)")
	fs.IntVar(&o.height, "height", defaultHeight, "box self-test height in dots (ignored for --text/--image)")
	fs.Float64Var(&o.feedMM, "feed", 0, "trailing blank advance in mm to eject the label")
	fs.IntVar(&o.labelType, "label-type", 2, "0x02 label type: 1=continuous, 2=gap")
	fs.IntVar(&o.labelLenMM, "label-len", 40, "gap label length in mm (header K)")
	fs.Float64Var(&o.gapMM, "gap", 2.0, "gap between labels in mm (header L*10)")
	fs.DurationVar(&o.headerWait, "header-wait", 1500*time.Millisecond, "wait after 0x02 header for gap homing")
	fs.DurationVar(&o.printWait, "print-wait", 3*time.Second, "wait for the label to print before disconnect")
	fs.DurationVar(&o.scanTimeout, "scan-timeout", 20*time.Second, "give up scanning after this long")
	fs.BoolVar(&o.dryRun, "dry-run", false, "build and dump bytes; send nothing")
	fs.BoolVar(&o.list, "list", false, "scan and list all BLE devices, then exit")
	_ = fs.Parse(argv)
	return o
}

// contentBuilder picks the content source: --text, then --image, else the box
// self-test. The returned Build renders at the printer's detected width.
func contentBuilder(o opts) protocol.Build {
	return func(width int) (*raster.Image, error) {
		switch {
		case o.text != "":
			return raster.RenderText(unescapeNewlines(o.text), width, o.fontSize)
		case o.imagePath != "":
			return raster.LoadImage(o.imagePath, width)
		default:
			return raster.BuildBox(width, o.height), nil
		}
	}
}

// unescapeNewlines turns the literal two-character sequence "\n" (as typed on a
// shell) into real newlines for multi-line text.
func unescapeNewlines(s string) string {
	out := make([]rune, 0, len(s))
	rs := []rune(s)
	for i := 0; i < len(rs); i++ {
		if rs[i] == '\\' && i+1 < len(rs) && rs[i+1] == 'n' {
			out = append(out, '\n')
			i++
			continue
		}
		out = append(out, rs[i])
	}
	return string(out)
}

func (o opts) job() protocol.Job {
	return protocol.Job{
		Density:      o.density,
		LabelType:    o.labelType,
		LabelLenMM:   o.labelLenMM,
		GapMM:        o.gapMM,
		FeedMM:       o.feedMM,
		DefaultWidth: fallbackWidth,
		HeaderWait:   o.headerWait,
		PrintWait:    o.printWait,
	}
}

func run(o opts) error {
	if o.dryRun {
		return dryRun(o)
	}
	if o.list {
		fmt.Printf("listing BLE devices for %s (printer should be ON)...\n", o.scanTimeout)
		return transport.List(o.scanTimeout)
	}

	fmt.Printf("scanning for the printer (timeout %s) ...\n", o.scanTimeout)
	ble, err := transport.Connect(o.addr, o.scanTimeout)
	if err != nil {
		return err
	}
	defer ble.Disconnect()
	fmt.Println("connected; printing ...")

	if err := protocol.New(ble, o.job()).Print(contentBuilder(o)); err != nil {
		return err
	}
	fmt.Println("done.")
	return nil
}

// dryRun builds the content at the fallback width and dumps the bytes without
// touching hardware.
func dryRun(o opts) error {
	img, err := contentBuilder(o)(fallbackWidth)
	if err != nil {
		return err
	}
	feedDots := int(o.feedMM*8 + 0.5)
	totalH := img.H + feedDots
	header := raster.Header(totalH, o.labelType, o.density, o.labelLenMM, o.gapMM)
	allPkts := packWithFeed(img, feedDots)
	fmt.Printf("[dry-run] %dx%d(+%d feed)  %d packets (%d lines each, %dB/line)\n",
		img.W, img.H, feedDots, len(allPkts), raster.LinesPerPacket, img.W/8)
	fmt.Println("  TX 01 / 04")
	fmt.Printf("  TX header (02): % x   (H=%d, type=%d, density=%d)\n", header, totalH, o.labelType, o.density)
	for i := 0; i < len(allPkts) && i < 3; i++ {
		p := allPkts[i]
		fmt.Printf("  TX pkt%d (y=%d, n=%d): % x\n", i, int(p[1])|int(p[2])<<8, p[3], p)
	}
	if len(allPkts) > 3 {
		fmt.Printf("  ... %d more ...\n", len(allPkts)-3)
	}
	return nil
}

// packWithFeed mirrors protocol's feed handling for the dry-run dump.
func packWithFeed(img *raster.Image, feedDots int) [][]byte {
	if feedDots == 0 {
		return raster.Pack(img)
	}
	canvas := raster.New(img.W, img.H+feedDots)
	copy(canvas.Px, img.Px)
	return raster.Pack(canvas)
}
