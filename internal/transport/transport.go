// Package transport drives the WP9523A over BLE GATT (service FFF0, write FFF1,
// notify FFF4) using tinygo.org/x/bluetooth. It exposes a small Write/Subscribe
// surface so internal/protocol can be tested against a fake.
package transport

import (
	"fmt"
	"strings"
	"time"

	"tinygo.org/x/bluetooth"
)

// DeviceName is the printer's (trimmed) advertised BLE LocalName.
const DeviceName = "9523A_1AE5"

var (
	svcUUID    = bluetooth.New16BitUUID(0xFFF0)
	writeUUID  = bluetooth.New16BitUUID(0xFFF1)
	notifyUUID = bluetooth.New16BitUUID(0xFFF4)
)

// MatchesPrinter reports whether an advertisement is our printer. When wantAddr
// is set it matches the CoreBluetooth peripheral UUID case-insensitively;
// otherwise it matches the advertised LocalName, which the printer space-pads
// ("9523A_1AE5        "), so it must be trimmed before comparing.
func MatchesPrinter(localName, address, wantAddr string) bool {
	if wantAddr != "" {
		return strings.EqualFold(address, wantAddr)
	}
	return strings.TrimSpace(localName) == DeviceName
}

// BLE is a connected printer transport. It satisfies protocol.Transport.
type BLE struct {
	device     bluetooth.Device
	writeChar  bluetooth.DeviceCharacteristic
	notifyChar bluetooth.DeviceCharacteristic
}

// Write sends data to FFF1 write-with-response (self-throttling flow control).
func (b *BLE) Write(data []byte) error { _, err := b.writeChar.Write(data); return err }

// Subscribe enables notifications on FFF4.
func (b *BLE) Subscribe(cb func([]byte)) error { return b.notifyChar.EnableNotifications(cb) }

// Disconnect drops the BLE link.
func (b *BLE) Disconnect() error { return b.device.Disconnect() }

// Connect scans for the printer (by addr or name), connects, discovers FFF0 and
// caches FFF1/FFF4.
func Connect(addr string, scanTimeout time.Duration) (*BLE, error) {
	adapter := bluetooth.DefaultAdapter
	if err := adapter.Enable(); err != nil {
		return nil, fmt.Errorf("enable BLE adapter: %w", err)
	}
	result, err := scan(adapter, addr, scanTimeout)
	if err != nil {
		return nil, err
	}
	device, err := adapter.Connect(result.Address, bluetooth.ConnectionParams{})
	if err != nil {
		return nil, fmt.Errorf("connect: %w", err)
	}
	b := &BLE{device: device}
	if err := b.discover(); err != nil {
		_ = device.Disconnect()
		return nil, err
	}
	return b, nil
}

// scan returns the first advertisement matching addr (CoreBluetooth UUID) when
// given, else the first whose trimmed LocalName == DeviceName.
func scan(adapter *bluetooth.Adapter, addr string, timeout time.Duration) (bluetooth.ScanResult, error) {
	var found bluetooth.ScanResult
	var hit bool
	// found/hit are written only by the Scan callback (which the library invokes
	// serially) and read only here after Scan returns — and Scan does not return
	// until StopScan, so the reads happen-after the last callback. No lock needed.
	timer := time.AfterFunc(timeout, func() { _ = adapter.StopScan() })
	err := adapter.Scan(func(a *bluetooth.Adapter, r bluetooth.ScanResult) {
		if !hit && MatchesPrinter(r.LocalName(), r.Address.String(), addr) {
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
		return found, fmt.Errorf("device not found within %s (name %q / addr %q)", timeout, DeviceName, addr)
	}
	return found, nil
}

func (b *BLE) discover() error {
	svcs, err := b.device.DiscoverServices([]bluetooth.UUID{svcUUID})
	if err != nil {
		return fmt.Errorf("discover FFF0: %w", err)
	}
	if len(svcs) == 0 {
		return fmt.Errorf("service FFF0 not found")
	}
	chars, err := svcs[0].DiscoverCharacteristics([]bluetooth.UUID{writeUUID, notifyUUID})
	if err != nil {
		return fmt.Errorf("discover characteristics: %w", err)
	}
	var gotW, gotN bool
	for _, c := range chars {
		switch c.UUID() {
		case writeUUID:
			b.writeChar, gotW = c, true
		case notifyUUID:
			b.notifyChar, gotN = c, true
		}
	}
	if !gotW || !gotN {
		return fmt.Errorf("missing FFF1(%v) or FFF4(%v)", gotW, gotN)
	}
	return nil
}

// Device is one advertised BLE peripheral seen during a scan.
type Device struct {
	Name    string `json:"name"`
	Address string `json:"address"`
}

// ListDevices scans for scanTimeout and returns every unique advertisement
// (deduplicated by address). Diagnostic/selection helper — it does not connect.
func ListDevices(scanTimeout time.Duration) ([]Device, error) {
	adapter := bluetooth.DefaultAdapter
	if err := adapter.Enable(); err != nil {
		return nil, fmt.Errorf("enable BLE adapter: %w", err)
	}
	seen := map[string]bool{}
	var devices []Device
	timer := time.AfterFunc(scanTimeout, func() { _ = adapter.StopScan() })
	err := adapter.Scan(func(a *bluetooth.Adapter, r bluetooth.ScanResult) {
		key := r.Address.String()
		if seen[key] {
			return
		}
		seen[key] = true
		devices = append(devices, Device{Name: strings.TrimSpace(r.LocalName()), Address: key})
	})
	timer.Stop()
	if err != nil {
		return nil, fmt.Errorf("scan: %w", err)
	}
	return devices, nil
}

// List scans and prints every unique advertisement, then returns. Diagnostic
// only — no connect.
func List(scanTimeout time.Duration) error {
	devices, err := ListDevices(scanTimeout)
	if err != nil {
		return err
	}
	for i, d := range devices {
		fmt.Printf("  [%2d] %s  name=%q\n", i+1, d.Address, d.Name)
	}
	fmt.Printf("%d device(s) seen.\n", len(devices))
	return nil
}
