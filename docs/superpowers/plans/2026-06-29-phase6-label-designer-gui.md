# Phase 6 — Label Designer GUI Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A local web app (`labelgui`) that gives a drag-and-drop WYSIWYG label designer for the Vson WP9523A and prints the result over BLE.

**Architecture:** The browser is the renderer; Go is the printer. The browser composites text/image/box elements onto an offscreen canvas at the printer's exact resolution, converts to 1-bpp, rotates 90°, and POSTs the finished bitmap. A Go HTTP server (new `internal/server` + `cmd/labelgui`) decodes the bitmap and drives the existing `protocol.Print` over a persistent BLE connection. transport/protocol/raster are reused; only `transport` gains a structured device-scan helper and `protocol` gains a sleep-injecting constructor.

**Tech Stack:** Go 1.26 stdlib (`net/http`, `embed`, `encoding/base64`, `encoding/json`); `tinygo.org/x/bluetooth` (existing); vanilla JavaScript ES modules + HTML Canvas (no build step, no external JS libraries).

## Global Constraints

- Module is `wp9523a`, Go 1.26; work happens inside the existing `wp9523a/` git repo. Reuse `internal/{raster,transport,protocol}` — do not fork them.
- **No new Go dependencies** — server is stdlib only.
- **No frontend build step and no external/CDN assets** — vanilla ES modules served as static files, embedded via `go:embed`. The app must work fully offline.
- Printer raster is **96 dots wide**, **1-bpp, MSB-first, bit 1 = burn (black)**, packed as `height` rows × `width/8` bytes — identical to `raster.Pack`.
- The designer canvas is **landscape**: model width = label length (dots), model height = 96 (the 12 mm printer width). On export the composite is rotated 90° to the printer's 96-wide × length-tall raster.
- Default label length = **278 dots** (≈40 mm), adjustable in mm (8 dots = 1 mm).
- Server binds localhost only; single local user (one live connection guarded by a mutex). No auth.
- Run path: launched from Terminal.app so it inherits the macOS Bluetooth permission.
- Go code is TDD with a fake transport (mirror `internal/protocol/protocol_test.go`). Per the approved spec, browser code adds **no JS test toolchain**; `raster.js` and `state.js` get browser-run assertion harnesses, and the rest is verified manually (the preview==print invariant plus a hardware check).

---

### Task 1: Structured device scan in transport

**Files:**
- Modify: `wp9523a/internal/transport/transport.go`

**Interfaces:**
- Consumes: existing `MatchesPrinter`, `bluetooth.DefaultAdapter`.
- Produces: `type Device struct { Name string `json:"name"`; Address string `json:"address"` }` and `func ListDevices(scanTimeout time.Duration) ([]Device, error)`.

This task touches BLE hardware (the scan itself), so it has no unit test — exactly like the existing `Connect`/`List`. It is verified by `go build`/`go vet` and reasoning; the device-list output is exercised end-to-end during the hardware check in Task 10. The deliverable is a structured (data-returning) scan that both the CLI `List` and the server reuse.

- [ ] **Step 1: Add the `Device` type and `ListDevices`, and refactor `List` to use it**

Replace the existing `List` function (currently the last function in the file) with the following `Device` type, `ListDevices`, and a thinner `List`:

```go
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
```

- [ ] **Step 2: Verify it builds and vets clean**

Run: `cd wp9523a && GOWORK=off go build ./... && GOWORK=off go vet ./...`
Expected: no output (success). `strings` and `fmt` are already imported in this file.

- [ ] **Step 3: Verify existing transport/protocol tests still pass**

Run: `cd wp9523a && GOWORK=off go test ./internal/...`
Expected: PASS (no behavior used by tests changed).

- [ ] **Step 4: Commit**

```bash
cd wp9523a && git add internal/transport/transport.go && \
  git commit -m "feat(transport): add Device + ListDevices for structured scans"
```

---

### Task 2: Bitmap decoder

**Files:**
- Create: `wp9523a/internal/server/bitmap.go`
- Test: `wp9523a/internal/server/bitmap_test.go`

**Interfaces:**
- Consumes: `raster.New`, `raster.Image` from `wp9523a/internal/raster`.
- Produces: `func decodeBitmap(width, height int, b64 string) (*raster.Image, error)` (package `server`, unexported).

This is the pure, hardware-free core of the print path: turn the browser's packed 1-bpp payload back into a `raster.Image`. Full TDD.

- [ ] **Step 1: Write the failing tests**

```go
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
```

- [ ] **Step 2: Run the tests to verify they fail**

Run: `cd wp9523a && GOWORK=off go test ./internal/server/ -run TestDecodeBitmap -v`
Expected: FAIL — `undefined: decodeBitmap`.

- [ ] **Step 3: Implement `decodeBitmap`**

```go
// Package server hosts the labelgui HTTP app: it serves the designer SPA and
// turns posted 1-bpp bitmaps into prints over a persistent BLE connection.
package server

import (
	"encoding/base64"
	"fmt"

	"wp9523a/internal/raster"
)

// decodeBitmap rebuilds a raster.Image from a packed 1-bpp payload (base64 of
// height rows x width/8 bytes, MSB-first, bit 1 = burn) — the inverse of
// raster.Pack's row encoding.
func decodeBitmap(width, height int, b64 string) (*raster.Image, error) {
	if width <= 0 || width%8 != 0 {
		return nil, fmt.Errorf("width must be a positive multiple of 8, got %d", width)
	}
	if height <= 0 {
		return nil, fmt.Errorf("height must be positive, got %d", height)
	}
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return nil, fmt.Errorf("decode pixels: %w", err)
	}
	bpl := width / 8
	if len(raw) != bpl*height {
		return nil, fmt.Errorf("pixel data is %d bytes, want %d (%dx%d)", len(raw), bpl*height, width, height)
	}
	img := raster.New(width, height)
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			if raw[y*bpl+x/8]&(0x80>>(x%8)) != 0 {
				img.Px[y*width+x] = true
			}
		}
	}
	return img, nil
}
```

- [ ] **Step 4: Run the tests to verify they pass**

Run: `cd wp9523a && GOWORK=off go test ./internal/server/ -run TestDecodeBitmap -v`
Expected: PASS (all four).

- [ ] **Step 5: Commit**

```bash
cd wp9523a && git add internal/server/bitmap.go internal/server/bitmap_test.go && \
  git commit -m "feat(server): decode posted 1-bpp bitmaps into raster.Image"
```

---

### Task 3: Server core + connection lifecycle

**Files:**
- Create: `wp9523a/internal/server/server.go`
- Test: `wp9523a/internal/server/server_test.go`

**Interfaces:**
- Consumes: `decodeBitmap` (Task 2), `transport.Device` (Task 1), `protocol.Transport`.
- Produces (package `server`):
  - `type Conn interface { Subscribe(func([]byte)) error; Write([]byte) error; Disconnect() error }`
  - `type Connector interface { Connect(addr string, timeout time.Duration) (Conn, error); List(timeout time.Duration) ([]transport.Device, error) }`
  - `type Server struct { ... }` with unexported fields including `sleep func(time.Duration)`.
  - `func NewServer(conn Connector, scanTimeout time.Duration, static fs.FS) *Server`
  - `func (s *Server) Handler() http.Handler`
  - handlers: `handleDevices`, `handleConnect`, `handleDisconnect`, `handleStatus` (the print handler is added in Task 4).

`*transport.BLE` satisfies `Conn` (it has `Subscribe`, `Write`, `Disconnect`). The print path uses real time delays in production via `sleep`; tests set it to a no-op.

- [ ] **Step 1: Write the failing tests**

```go
package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"wp9523a/internal/transport"
)

// fakeConn records writes and replays a canned status after the 01 init write
// (so protocol width auto-detect has something to read).
type fakeConn struct {
	mu       sync.Mutex
	writes   [][]byte
	onNotify func([]byte)
	status   []byte
	closed   bool
}

func (f *fakeConn) Subscribe(cb func([]byte)) error { f.onNotify = cb; return nil }
func (f *fakeConn) Write(b []byte) error {
	f.mu.Lock()
	f.writes = append(f.writes, append([]byte(nil), b...))
	f.mu.Unlock()
	if len(b) == 1 && b[0] == 0x01 && f.status != nil {
		f.onNotify(f.status)
	}
	return nil
}
func (f *fakeConn) Disconnect() error { f.closed = true; return nil }

type fakeConnector struct {
	conn       *fakeConn
	devices    []transport.Device
	connectErr error
	gotAddr    string
}

func (c *fakeConnector) Connect(addr string, _ time.Duration) (Conn, error) {
	c.gotAddr = addr
	if c.connectErr != nil {
		return nil, c.connectErr
	}
	return c.conn, nil
}
func (c *fakeConnector) List(_ time.Duration) ([]transport.Device, error) {
	return c.devices, nil
}

func newTestServer(c *fakeConnector) *Server {
	s := NewServer(c, time.Second, nil)
	s.sleep = func(time.Duration) {} // skip protocol settle delays in tests
	return s
}

func do(t *testing.T, h http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

func TestDevicesEndpoint(t *testing.T) {
	c := &fakeConnector{devices: []transport.Device{{Name: "9523A_1AE5", Address: "UUID-1"}}}
	rr := do(t, newTestServer(c).Handler(), "GET", "/api/devices", "")
	if rr.Code != 200 {
		t.Fatalf("code = %d, want 200", rr.Code)
	}
	var got []transport.Device
	if err := json.Unmarshal(rr.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Address != "UUID-1" {
		t.Fatalf("devices = %+v", got)
	}
}

func TestConnectThenStatus(t *testing.T) {
	c := &fakeConnector{conn: &fakeConn{}}
	s := newTestServer(c)
	h := s.Handler()

	rr := do(t, h, "POST", "/api/connect", `{"addr":"UUID-1","name":"9523A_1AE5"}`)
	if rr.Code != 200 {
		t.Fatalf("connect code = %d, want 200", rr.Code)
	}
	if c.gotAddr != "UUID-1" {
		t.Fatalf("connector got addr %q", c.gotAddr)
	}

	rr = do(t, h, "GET", "/api/status", "")
	var st struct {
		State      string `json:"state"`
		DeviceName string `json:"deviceName"`
	}
	json.Unmarshal(rr.Body.Bytes(), &st)
	if st.State != "connected" || st.DeviceName != "9523A_1AE5" {
		t.Fatalf("status = %+v, want connected/9523A_1AE5", st)
	}
}

func TestConnectErrorSurfaced(t *testing.T) {
	c := &fakeConnector{connectErr: errString("no device")}
	rr := do(t, newTestServer(c).Handler(), "POST", "/api/connect", `{"addr":"x"}`)
	if rr.Code != http.StatusBadGateway {
		t.Fatalf("code = %d, want 502", rr.Code)
	}
}

func TestDisconnect(t *testing.T) {
	conn := &fakeConn{}
	c := &fakeConnector{conn: conn}
	s := newTestServer(c)
	h := s.Handler()
	do(t, h, "POST", "/api/connect", `{"addr":"UUID-1","name":"p"}`)
	rr := do(t, h, "POST", "/api/disconnect", "")
	if rr.Code != 200 {
		t.Fatalf("disconnect code = %d", rr.Code)
	}
	if !conn.closed {
		t.Fatal("connection was not closed")
	}
	rr = do(t, h, "GET", "/api/status", "")
	var st struct {
		State string `json:"state"`
	}
	json.Unmarshal(rr.Body.Bytes(), &st)
	if st.State != "disconnected" {
		t.Fatalf("state = %q, want disconnected", st.State)
	}
}

type errString string

func (e errString) Error() string { return string(e) }
```

- [ ] **Step 2: Run the tests to verify they fail**

Run: `cd wp9523a && GOWORK=off go test ./internal/server/ -run 'TestDevices|TestConnect|TestDisconnect' -v`
Expected: FAIL — `undefined: NewServer` / `undefined: Server` / `undefined: Conn`.

- [ ] **Step 3: Implement the server core and lifecycle handlers**

```go
package server

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"sync"
	"time"

	"wp9523a/internal/transport"
)

// Conn is a live printer connection: the protocol surface plus Disconnect.
// *transport.BLE satisfies it.
type Conn interface {
	Subscribe(func([]byte)) error
	Write([]byte) error
	Disconnect() error
}

// Connector opens connections and lists devices. The real implementation wraps
// the transport package; tests inject a fake.
type Connector interface {
	Connect(addr string, timeout time.Duration) (Conn, error)
	List(timeout time.Duration) ([]transport.Device, error)
}

// Server serves the designer SPA and drives one BLE connection at a time.
type Server struct {
	conn    Connector
	scanTO  time.Duration
	static  fs.FS
	sleep   func(time.Duration) // indirected so print tests skip settle delays

	mu        sync.Mutex
	live      Conn
	devName   string
	lastWidth int
}

// NewServer builds a Server. static may be nil (API-only, used by tests).
func NewServer(conn Connector, scanTimeout time.Duration, static fs.FS) *Server {
	return &Server{conn: conn, scanTO: scanTimeout, static: static, sleep: time.Sleep}
}

// Handler returns the routed HTTP handler.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/devices", s.handleDevices)
	mux.HandleFunc("POST /api/connect", s.handleConnect)
	mux.HandleFunc("POST /api/disconnect", s.handleDisconnect)
	mux.HandleFunc("GET /api/status", s.handleStatus)
	mux.HandleFunc("POST /api/print", s.handlePrint)
	if s.static != nil {
		mux.Handle("/", http.FileServerFS(s.static))
	}
	return mux
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func (s *Server) handleDevices(w http.ResponseWriter, r *http.Request) {
	devices, err := s.conn.List(s.scanTO)
	if err != nil {
		writeErr(w, http.StatusBadGateway, err.Error())
		return
	}
	if devices == nil {
		devices = []transport.Device{}
	}
	writeJSON(w, 200, devices)
}

func (s *Server) handleConnect(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Addr string `json:"addr"`
		Name string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "bad request body: "+err.Error())
		return
	}
	conn, err := s.conn.Connect(req.Addr, s.scanTO)
	if err != nil {
		writeErr(w, http.StatusBadGateway, "connect: "+err.Error())
		return
	}
	s.mu.Lock()
	if s.live != nil {
		_ = s.live.Disconnect()
	}
	s.live, s.devName = conn, req.Name
	s.mu.Unlock()
	writeJSON(w, 200, map[string]string{"status": "ok"})
}

func (s *Server) handleDisconnect(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	live := s.live
	s.live, s.devName = nil, ""
	s.mu.Unlock()
	if live != nil {
		_ = live.Disconnect()
	}
	writeJSON(w, 200, map[string]string{"status": "ok"})
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	state := "disconnected"
	if s.live != nil {
		state = "connected"
	}
	resp := map[string]any{"state": state, "deviceName": s.devName, "width": s.lastWidth}
	s.mu.Unlock()
	writeJSON(w, 200, resp)
}
```

Note: `handlePrint` is referenced here but implemented in Task 4. To keep this task compiling and green on its own, add a temporary stub at the end of `server.go`; Task 4 replaces it:

```go
func (s *Server) handlePrint(w http.ResponseWriter, r *http.Request) {
	writeErr(w, http.StatusNotImplemented, "print not implemented yet")
}
```

- [ ] **Step 4: Run the tests to verify they pass**

Run: `cd wp9523a && GOWORK=off go test ./internal/server/ -v`
Expected: PASS (Task 2 + Task 3 tests).

- [ ] **Step 5: Commit**

```bash
cd wp9523a && git add internal/server/server.go internal/server/server_test.go && \
  git commit -m "feat(server): connection lifecycle + device/status endpoints"
```

---

### Task 4: Print endpoint

**Files:**
- Modify: `wp9523a/internal/protocol/protocol.go` (add `NewWithSleep`)
- Modify: `wp9523a/internal/protocol/protocol_test.go` (test `NewWithSleep`)
- Modify: `wp9523a/internal/server/server.go` (replace the `handlePrint` stub)
- Modify: `wp9523a/internal/server/server_test.go` (add print tests)

**Interfaces:**
- Consumes: `decodeBitmap` (Task 2), `protocol.Job`, `protocol.Build`.
- Produces: `func protocol.NewWithSleep(t Transport, job Job, sleep func(time.Duration)) *Printer`; the real `handlePrint`.

`protocol.New` keeps real `time.Sleep`; `NewWithSleep` lets the server inject its `sleep` so tests skip the fixed settle delays. The print handler validates the posted width against the printer's detected width inside the `Build` closure, so a mismatch fails the print rather than streaming garbage.

- [ ] **Step 1: Write the failing test for `NewWithSleep`**

Add to `wp9523a/internal/protocol/protocol_test.go`:

```go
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
```

- [ ] **Step 2: Run it to verify it fails**

Run: `cd wp9523a && GOWORK=off go test ./internal/protocol/ -run TestNewWithSleep -v`
Expected: FAIL — `undefined: NewWithSleep`.

- [ ] **Step 3: Add `NewWithSleep`**

In `wp9523a/internal/protocol/protocol.go`, immediately after the existing `New` function, add:

```go
// NewWithSleep is New with an injectable sleep, so callers (and tests) can skip
// or shorten the real-time settle delays.
func NewWithSleep(t Transport, job Job, sleep func(time.Duration)) *Printer {
	return &Printer{t: t, job: job, sleep: sleep}
}
```

- [ ] **Step 4: Run protocol tests to verify they pass**

Run: `cd wp9523a && GOWORK=off go test ./internal/protocol/ -v`
Expected: PASS (existing tests + `TestNewWithSleepUsesInjectedSleep`).

- [ ] **Step 5: Write the failing print-handler tests**

Add to `wp9523a/internal/server/server_test.go`:

```go
func widthStatus(dots int) []byte {
	return []byte{0x01, 0x0c, 0x00, byte(dots), byte(dots >> 8)}
}

// printBody builds a valid /api/print body for an all-white width x height label.
func printBody(width, height int) string {
	bpl := width / 8
	packed := make([]byte, bpl*height)
	return `{"width":` + itoa(width) + `,"height":` + itoa(height) +
		`,"pixels":"` + base64.StdEncoding.EncodeToString(packed) +
		`","density":39,"feedMM":0,"labelType":2,"labelLenMM":40,"gapMM":2.0,"headerWaitMs":0,"printWaitMs":0}`
}

func itoa(n int) string { return strconv.Itoa(n) }

func TestPrintNotConnected(t *testing.T) {
	rr := do(t, newTestServer(&fakeConnector{}).Handler(), "POST", "/api/print", printBody(96, 16))
	if rr.Code != http.StatusConflict {
		t.Fatalf("code = %d, want 409", rr.Code)
	}
}

func TestPrintDrivesSequence(t *testing.T) {
	conn := &fakeConn{status: widthStatus(96)}
	s := newTestServer(&fakeConnector{conn: conn})
	h := s.Handler()
	do(t, h, "POST", "/api/connect", `{"addr":"u","name":"p"}`)

	rr := do(t, h, "POST", "/api/print", printBody(96, 16))
	if rr.Code != 200 {
		t.Fatalf("print code = %d, body=%s", rr.Code, rr.Body.String())
	}
	conn.mu.Lock()
	defer conn.mu.Unlock()
	if len(conn.writes) < 4 {
		t.Fatalf("writes = %d, want >=4", len(conn.writes))
	}
	if !bytes.Equal(conn.writes[0], []byte{0x01}) || !bytes.Equal(conn.writes[1], []byte{0x04}) {
		t.Fatalf("first writes = %x %x, want 01 04", conn.writes[0], conn.writes[1])
	}
	if conn.writes[2][0] != 0x02 {
		t.Fatalf("third write opcode = %#x, want 0x02 header", conn.writes[2][0])
	}
	for _, p := range conn.writes[3:] {
		if p[0] != 0x03 {
			t.Fatalf("row opcode = %#x, want 0x03", p[0])
		}
	}
}

func TestPrintWidthMismatch(t *testing.T) {
	conn := &fakeConn{status: widthStatus(80)} // printer says 80, design is 96
	s := newTestServer(&fakeConnector{conn: conn})
	h := s.Handler()
	do(t, h, "POST", "/api/connect", `{"addr":"u","name":"p"}`)
	rr := do(t, h, "POST", "/api/print", printBody(96, 16))
	if rr.Code != http.StatusInternalServerError {
		t.Fatalf("code = %d, want 500", rr.Code)
	}
}
```

Add `"strconv"` to the `server_test.go` import block (alongside the existing imports).

- [ ] **Step 6: Run them to verify they fail**

Run: `cd wp9523a && GOWORK=off go test ./internal/server/ -run TestPrint -v`
Expected: FAIL — the stub returns 501, not the expected codes.

- [ ] **Step 7: Replace the `handlePrint` stub with the real implementation**

In `wp9523a/internal/server/server.go`, replace the stub `handlePrint` with:

```go
type printRequest struct {
	Width        int     `json:"width"`
	Height       int     `json:"height"`
	Pixels       string  `json:"pixels"`
	Density      int     `json:"density"`
	FeedMM       float64 `json:"feedMM"`
	LabelType    int     `json:"labelType"`
	LabelLenMM   int     `json:"labelLenMM"`
	GapMM        float64 `json:"gapMM"`
	HeaderWaitMs int     `json:"headerWaitMs"`
	PrintWaitMs  int     `json:"printWaitMs"`
}

func (s *Server) handlePrint(w http.ResponseWriter, r *http.Request) {
	var req printRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeErr(w, http.StatusBadRequest, "bad request body: "+err.Error())
		return
	}
	s.mu.Lock()
	live := s.live
	s.mu.Unlock()
	if live == nil {
		writeErr(w, http.StatusConflict, "not connected")
		return
	}
	img, err := decodeBitmap(req.Width, req.Height, req.Pixels)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	job := protocol.Job{
		Density:      req.Density,
		LabelType:    req.LabelType,
		LabelLenMM:   req.LabelLenMM,
		GapMM:        req.GapMM,
		FeedMM:       req.FeedMM,
		DefaultWidth: req.Width,
		HeaderWait:   time.Duration(req.HeaderWaitMs) * time.Millisecond,
		PrintWait:    time.Duration(req.PrintWaitMs) * time.Millisecond,
	}
	build := func(width int) (*raster.Image, error) {
		if width != req.Width {
			return nil, fmt.Errorf("printer width %d != design width %d", width, req.Width)
		}
		return img, nil
	}
	if err := protocol.NewWithSleep(live, job, s.sleep).Print(build); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.mu.Lock()
	s.lastWidth = req.Width
	s.mu.Unlock()
	writeJSON(w, 200, map[string]string{"status": "ok"})
}
```

Add `"fmt"`, `"wp9523a/internal/protocol"`, and `"wp9523a/internal/raster"` to the imports in `server.go` (keep them sorted with the existing ones).

- [ ] **Step 8: Run the full server + protocol suite**

Run: `cd wp9523a && GOWORK=off go test ./internal/... -v`
Expected: PASS (decode, lifecycle, print sequence, width mismatch, NewWithSleep).

- [ ] **Step 9: Commit**

```bash
cd wp9523a && git add internal/protocol/protocol.go internal/protocol/protocol_test.go \
  internal/server/server.go internal/server/server_test.go && \
  git commit -m "feat(server): print endpoint driving protocol over the live connection"
```

---

### Task 5: CLI entry point + static embed

**Files:**
- Create: `wp9523a/cmd/labelgui/main.go`
- Create: `wp9523a/internal/server/static/index.html` (placeholder; fleshed out in Tasks 8–10)

**Interfaces:**
- Consumes: `server.NewServer`, `server.Conn`, `server.Connector`, `transport.Connect`, `transport.ListDevices`, `transport.Device`.
- Produces: the `labelgui` binary; a real `Connector` (`bleConnector`) backed by transport; an embedded static FS.

`//go:embed` requires the embedded directory to contain at least one file at compile time, so this task creates a placeholder `index.html`. The browser app replaces it in later tasks.

- [ ] **Step 1: Create the placeholder static page**

Create `wp9523a/internal/server/static/index.html`:

```html
<!doctype html>
<meta charset="utf-8">
<title>labelgui</title>
<p>labelgui is running. The designer UI is added in later tasks.</p>
```

- [ ] **Step 2: Create the CLI entry point**

Create `wp9523a/cmd/labelgui/main.go`:

```go
// Command labelgui serves the WP9523A label-designer web app on localhost and
// drives the printer over BLE. Run it from Terminal.app so it inherits the
// macOS Bluetooth permission:
//
//	go run ./cmd/labelgui          # opens http://localhost:8080
package main

import (
	"embed"
	"flag"
	"fmt"
	"io/fs"
	"net/http"
	"os/exec"
	"time"

	"wp9523a/internal/server"
	"wp9523a/internal/transport"
)

//go:embed static
var staticFS embed.FS

// bleConnector is the real Connector: it scans/connects over BLE.
type bleConnector struct{}

func (bleConnector) Connect(addr string, timeout time.Duration) (server.Conn, error) {
	return transport.Connect(addr, timeout)
}

func (bleConnector) List(timeout time.Duration) ([]transport.Device, error) {
	return transport.ListDevices(timeout)
}

func main() {
	port := flag.Int("port", 8080, "localhost port to serve on")
	scanTimeout := flag.Duration("scan-timeout", 20*time.Second, "BLE scan timeout for /api/devices and /api/connect")
	noOpen := flag.Bool("no-open", false, "do not auto-open the browser")
	flag.Parse()

	sub, err := fs.Sub(staticFS, "static")
	if err != nil {
		panic(err)
	}
	srv := server.NewServer(bleConnector{}, *scanTimeout, sub)
	url := fmt.Sprintf("http://localhost:%d", *port)
	fmt.Printf("labelgui serving on %s (printer should be ON)\n", url)
	if !*noOpen {
		_ = exec.Command("open", url).Start() // macOS; best-effort
	}
	if err := http.ListenAndServe(fmt.Sprintf("localhost:%d", *port), srv.Handler()); err != nil {
		fmt.Println("error:", err)
	}
}
```

- [ ] **Step 3: Verify the module builds and vets**

Run: `cd wp9523a && GOWORK=off go build ./... && GOWORK=off go vet ./... && GOWORK=off go test ./...`
Expected: no output from build/vet; tests PASS.

- [ ] **Step 4: Manual smoke test (no hardware needed)**

Run from Terminal.app: `cd wp9523a && go run ./cmd/labelgui --no-open`
In another shell:
```bash
curl -s localhost:8080/ | head -1          # -> <!doctype html>
curl -s localhost:8080/api/status          # -> {"deviceName":"","state":"disconnected","width":0}
```
Stop the server with Ctrl-C.
Expected: the placeholder HTML and a `disconnected` status JSON.

- [ ] **Step 5: Commit**

```bash
cd wp9523a && git add cmd/labelgui/main.go internal/server/static/index.html && \
  git commit -m "feat(labelgui): CLI entry point serving the embedded SPA over BLE"
```

---

### Task 6: Browser rasterizer (`raster.js`)

**Files:**
- Create: `wp9523a/internal/server/static/raster.js`
- Test: `wp9523a/internal/server/static/raster.test.html`

**Interfaces:**
- Consumes: a document model `{ widthDots:96, lengthDots, elements:[...] }` (defined fully in Task 7) where each element is `{ type, x, y, w, h, rot, ... }`.
- Produces (ES module exports): `compositeGray(doc) -> ImageData`, `floydSteinberg(imageData) -> Uint8Array` (length W·H, 1 = burn), `rotate90CW(bits, W, H) -> {bits, w, h}`, `packBits(bits, w, h) -> Uint8Array`, `toBase64(u8) -> string`, `rasterize(doc) -> { width, height, pixelsBase64 }`.

Pipeline: composite all elements onto a white landscape canvas (`lengthDots` × 96) in z-order → one Floyd–Steinberg pass (flat black text/white background stay crisp; only image midtones dither) → rotate 90° CW to the printer's 96-wide × `lengthDots`-tall grid → pack MSB-first → base64. The packed output is exactly what `decodeBitmap` (Task 2) expects.

- [ ] **Step 1: Write the failing browser test harness**

Create `wp9523a/internal/server/static/raster.test.html`:

```html
<!doctype html>
<meta charset="utf-8">
<title>raster.js tests</title>
<pre id="out"></pre>
<script type="module">
import { rasterize, packBits, rotate90CW } from './raster.js';

const out = document.getElementById('out');
let fails = 0;
function check(name, cond) {
  out.textContent += (cond ? 'PASS ' : 'FAIL ') + name + '\n';
  if (!cond) fails++;
}

// Empty doc -> all-white -> all packed bytes zero.
const empty = { widthDots: 96, lengthDots: 16, elements: [] };
const r1 = rasterize(empty);
check('empty width=96', r1.width === 96);
check('empty height=16', r1.height === 16);
check('empty all zero', atob(r1.pixelsBase64).split('').every(c => c.charCodeAt(0) === 0));

// Full filled rect -> all burn -> all packed bytes 0xFF.
const full = { widthDots: 96, lengthDots: 16,
  elements: [{ type: 'rect', x: 0, y: 0, w: 16, h: 96, rot: 0, stroke: false }] };
const r2 = rasterize(full);
check('full all 0xFF', atob(r2.pixelsBase64).split('').every(c => c.charCodeAt(0) === 0xff));

// rotate90CW maps landscape (x,y) -> printer (H-1-y, x).
const W = 4, H = 2;
const bits = new Uint8Array(W * H); // set landscape (0,0)
bits[0] = 1;
const rot = rotate90CW(bits, W, H);
check('rot dims', rot.w === 2 && rot.h === 4);
check('rot maps (0,0)->(1,0)', rot.bits[0 * 2 + 1] === 1);

// packBits MSB-first.
const pb = packBits(Uint8Array.from([1,0,0,0,0,0,0,1]), 8, 1);
check('packBits MSB', pb.length === 1 && pb[0] === 0x81);

out.textContent += fails === 0 ? '\nALL PASS\n' : `\n${fails} FAILED\n`;
</script>
```

- [ ] **Step 2: Run it to verify it fails**

Start the server (`cd wp9523a && go run ./cmd/labelgui --no-open`) and open `http://localhost:8080/raster.test.html`.
Expected: the page errors / shows failures because `raster.js` does not exist yet (browser console: module not found).

- [ ] **Step 3: Implement `raster.js`**

Create `wp9523a/internal/server/static/raster.js`:

```js
// raster.js — turn a landscape document model into the printer's 1-bpp raster.
// The on-screen canvas and this module share the same compositing, so what you
// see is exactly what prints (preview == print).

// drawElement paints one element (with 90-degree rotation) onto a 2D context
// whose coordinate space is the landscape model grid (lengthDots x 96).
export function drawElement(ctx, e) {
  ctx.save();
  const cx = e.x + e.w / 2, cy = e.y + e.h / 2;
  ctx.translate(cx, cy);
  ctx.rotate((e.rot || 0) * Math.PI / 180);
  ctx.translate(-e.w / 2, -e.h / 2);
  if (e.type === 'text') {
    ctx.fillStyle = '#000';
    ctx.textBaseline = 'top';
    ctx.font = `${e.fontPx}px sans-serif`;
    const lineH = e.fontPx * 1.2;
    e.text.split('\n').forEach((line, i) => {
      let x = 0;
      if (e.align === 'center') x = (e.w - ctx.measureText(line).width) / 2;
      else if (e.align === 'right') x = e.w - ctx.measureText(line).width;
      ctx.fillText(line, x, i * lineH);
    });
  } else if (e.type === 'image' && e._img) {
    ctx.drawImage(e._img, 0, 0, e.w, e.h);
  } else if (e.type === 'rect') {
    if (e.stroke) {
      ctx.strokeStyle = '#000';
      ctx.lineWidth = e.lineW || 2;
      ctx.strokeRect(0, 0, e.w, e.h);
    } else {
      ctx.fillStyle = '#000';
      ctx.fillRect(0, 0, e.w, e.h);
    }
  }
  ctx.restore();
}

// compositeGray renders the whole document onto a white landscape canvas and
// returns its pixels.
export function compositeGray(doc) {
  const W = doc.lengthDots, H = doc.widthDots;
  const cv = document.createElement('canvas');
  cv.width = W;
  cv.height = H;
  const ctx = cv.getContext('2d');
  ctx.fillStyle = '#fff';
  ctx.fillRect(0, 0, W, H);
  for (const e of doc.elements) drawElement(ctx, e);
  return ctx.getImageData(0, 0, W, H);
}

// floydSteinberg converts RGBA ImageData to a 1-bpp grid (1 = burn). Flat black
// or white regions stay crisp; only midtones (images) dither.
export function floydSteinberg(imgData) {
  const { width: W, height: H, data } = imgData;
  const g = new Float32Array(W * H);
  for (let i = 0; i < W * H; i++) {
    const r = data[i * 4], gg = data[i * 4 + 1], b = data[i * 4 + 2], a = data[i * 4 + 3];
    const lum = 0.299 * r + 0.587 * gg + 0.114 * b;
    g[i] = a < 255 ? lum * (a / 255) + 255 * (1 - a / 255) : lum; // composite over white
  }
  const out = new Uint8Array(W * H);
  for (let y = 0; y < H; y++) {
    for (let x = 0; x < W; x++) {
      const i = y * W + x;
      const old = g[i];
      const nw = old < 128 ? 0 : 255;
      out[i] = nw === 0 ? 1 : 0;
      const err = old - nw;
      if (x + 1 < W) g[i + 1] += err * 7 / 16;
      if (y + 1 < H) {
        if (x > 0) g[i + W - 1] += err * 3 / 16;
        g[i + W] += err * 5 / 16;
        if (x + 1 < W) g[i + W + 1] += err * 1 / 16;
      }
    }
  }
  return out;
}

// rotate90CW rotates a bit grid 90 degrees clockwise: landscape (x,y) maps to
// printer (H-1-y, x). Flip to rotate90CCW here if a hardware test prints upside
// down (use nx = y, ny = W-1-x).
export function rotate90CW(bits, W, H) {
  const nw = H, nh = W;
  const out = new Uint8Array(nw * nh);
  for (let y = 0; y < H; y++) {
    for (let x = 0; x < W; x++) {
      const nx = H - 1 - y, ny = x;
      out[ny * nw + nx] = bits[y * W + x];
    }
  }
  return { bits: out, w: nw, h: nh };
}

// packBits packs a bit grid MSB-first, width must be a multiple of 8.
export function packBits(bits, w, h) {
  const bpl = w >> 3;
  const out = new Uint8Array(bpl * h);
  for (let y = 0; y < h; y++) {
    for (let x = 0; x < w; x++) {
      if (bits[y * w + x]) out[y * bpl + (x >> 3)] |= 0x80 >> (x & 7);
    }
  }
  return out;
}

export function toBase64(u8) {
  let s = '';
  for (let i = 0; i < u8.length; i++) s += String.fromCharCode(u8[i]);
  return btoa(s);
}

// rasterize runs the full pipeline and returns the print payload.
export function rasterize(doc) {
  const gray = compositeGray(doc);
  const bits = floydSteinberg(gray);
  const rot = rotate90CW(bits, doc.lengthDots, doc.widthDots);
  return { width: rot.w, height: rot.h, pixelsBase64: toBase64(packBits(rot.bits, rot.w, rot.h)) };
}
```

- [ ] **Step 4: Reload the test page to verify it passes**

Reload `http://localhost:8080/raster.test.html`.
Expected: every line shows `PASS` and the page ends with `ALL PASS`.

- [ ] **Step 5: Commit**

```bash
cd wp9523a && git add internal/server/static/raster.js internal/server/static/raster.test.html && \
  git commit -m "feat(labelgui): browser rasterizer (composite -> dither -> rotate -> pack)"
```

---

### Task 7: Document model (`state.js`)

**Files:**
- Create: `wp9523a/internal/server/static/state.js`
- Test: `wp9523a/internal/server/static/state.test.html`

**Interfaces:**
- Produces (ES module exports): `newDoc(lengthDots=278)`, `addText(doc, text)`, `addImage(doc, src, img)`, `addBox(doc)`, `removeElement(doc, id)`, `bringForward(doc, id)`, `sendBack(doc, id)`, `setLengthMM(doc, mm)`, `find(doc, id)`.
- Document shape consumed by `raster.js` (Task 6) and the canvas/interactions (Tasks 8, 10): `{ widthDots:96, lengthDots, elements:[], seq }`; element `{ id, type:'text'|'image'|'rect', x, y, w, h, rot, ...typeFields }`.

Pure data model, no DOM — fully assertable in the browser harness.

- [ ] **Step 1: Write the failing browser test harness**

Create `wp9523a/internal/server/static/state.test.html`:

```html
<!doctype html>
<meta charset="utf-8">
<title>state.js tests</title>
<pre id="out"></pre>
<script type="module">
import { newDoc, addText, addBox, removeElement, bringForward, setLengthMM, find } from './state.js';

const out = document.getElementById('out');
let fails = 0;
function check(name, cond) {
  out.textContent += (cond ? 'PASS ' : 'FAIL ') + name + '\n';
  if (!cond) fails++;
}

const doc = newDoc();
check('default length 278', doc.lengthDots === 278);
check('width 96', doc.widthDots === 96);

const t1 = addText(doc, 'Hello');
const t2 = addText(doc, 'World');
check('two elements', doc.elements.length === 2);
check('unique ids', t1.id !== t2.id);
check('find returns element', find(doc, t1.id) === t1);

bringForward(doc, t1.id); // t1 was first -> should now be after t2
check('bringForward reorders', doc.elements[1].id === t1.id);

removeElement(doc, t1.id);
check('remove drops element', doc.elements.length === 1 && !find(doc, t1.id));

const b = addBox(doc);
check('box spans label', b.w === doc.lengthDots && b.h === doc.widthDots);

setLengthMM(doc, 40);
check('40mm -> 320 dots', doc.lengthDots === 320);

out.textContent += fails === 0 ? '\nALL PASS\n' : `\n${fails} FAILED\n`;
</script>
```

- [ ] **Step 2: Run it to verify it fails**

With the server running, open `http://localhost:8080/state.test.html`.
Expected: failures / module-not-found because `state.js` does not exist.

- [ ] **Step 3: Implement `state.js`**

Create `wp9523a/internal/server/static/state.js`:

```js
// state.js — the label document model: a landscape grid (lengthDots x 96) plus
// an ordered list of elements. Pure data; no DOM.

export function newDoc(lengthDots = 278) {
  return { widthDots: 96, lengthDots, elements: [], seq: 0 };
}

export function find(doc, id) {
  return doc.elements.find((e) => e.id === id) || null;
}

export function addText(doc, text = 'Text') {
  const e = { id: ++doc.seq, type: 'text', x: 8, y: 8, w: 140, h: 40, rot: 0, text, fontPx: 28, align: 'left' };
  doc.elements.push(e);
  return e;
}

export function addImage(doc, src, img) {
  const w = img ? Math.min(img.width, doc.lengthDots) : 80;
  const h = img ? Math.round(w * (img.height / img.width)) : 80;
  const e = { id: ++doc.seq, type: 'image', x: 8, y: 8, w, h, rot: 0, src, _img: img };
  doc.elements.push(e);
  return e;
}

export function addBox(doc) {
  const e = { id: ++doc.seq, type: 'rect', x: 0, y: 0, w: doc.lengthDots, h: doc.widthDots, rot: 0, stroke: true, lineW: 2 };
  doc.elements.push(e);
  return e;
}

export function removeElement(doc, id) {
  doc.elements = doc.elements.filter((e) => e.id !== id);
}

function indexOf(doc, id) {
  return doc.elements.findIndex((e) => e.id === id);
}

export function bringForward(doc, id) {
  const i = indexOf(doc, id);
  if (i >= 0 && i < doc.elements.length - 1) {
    [doc.elements[i], doc.elements[i + 1]] = [doc.elements[i + 1], doc.elements[i]];
  }
}

export function sendBack(doc, id) {
  const i = indexOf(doc, id);
  if (i > 0) {
    [doc.elements[i], doc.elements[i - 1]] = [doc.elements[i - 1], doc.elements[i]];
  }
}

export function setLengthMM(doc, mm) {
  doc.lengthDots = Math.max(8, Math.round(mm * 8)); // 8 dots = 1 mm
}
```

- [ ] **Step 4: Reload the test page to verify it passes**

Reload `http://localhost:8080/state.test.html`.
Expected: every check `PASS`, ending with `ALL PASS`.

- [ ] **Step 5: Commit**

```bash
cd wp9523a && git add internal/server/static/state.js internal/server/static/state.test.html && \
  git commit -m "feat(labelgui): label document model (elements, ordering, length)"
```

---

### Task 8: Editor canvas rendering (`canvas.js`)

**Files:**
- Create: `wp9523a/internal/server/static/canvas.js`

**Interfaces:**
- Consumes: `drawElement`, `compositeGray`, `floydSteinberg` from `raster.js` (Task 6); the document model from `state.js` (Task 7).
- Produces (ES module exports): `drawEditor(canvas, doc, scale, selectedId, showBitmap)`, `HANDLE` (handle size in screen px, const `8`).

Renders the landscape design at an editing scale (the dot grid scaled up), with a selection outline + a resize handle on the selected element. `showBitmap=true` renders the dithered 1-bpp result (the exact burn pixels, pre-rotation) instead of the editable view. No automated test — verified visually in Task 10; this task is verified by a temporary manual harness.

- [ ] **Step 1: Implement `canvas.js`**

Create `wp9523a/internal/server/static/canvas.js`:

```js
// canvas.js — draw the landscape editor (scaled-up dot grid) and the optional
// 1-bpp burn preview. Shares compositing with raster.js so the preview matches.
import { drawElement, compositeGray, floydSteinberg } from './raster.js';

export const HANDLE = 8; // resize-handle square size, screen px

// drawEditor renders doc into canvas. scale = screen px per printer dot.
export function drawEditor(canvas, doc, scale, selectedId, showBitmap) {
  const W = doc.lengthDots, H = doc.widthDots;
  canvas.width = W * scale;
  canvas.height = H * scale;
  const ctx = canvas.getContext('2d');
  ctx.imageSmoothingEnabled = false;
  ctx.fillStyle = '#fff';
  ctx.fillRect(0, 0, canvas.width, canvas.height);

  if (showBitmap) {
    drawBitmapPreview(ctx, doc, scale, W, H);
  } else {
    ctx.save();
    ctx.scale(scale, scale);
    for (const e of doc.elements) drawElement(ctx, e);
    ctx.restore();
  }

  // 1-dot label border for orientation.
  ctx.strokeStyle = '#bbb';
  ctx.lineWidth = 1;
  ctx.strokeRect(0.5, 0.5, canvas.width - 1, canvas.height - 1);

  const sel = doc.elements.find((e) => e.id === selectedId);
  if (sel) drawSelection(ctx, sel, scale);
}

function drawBitmapPreview(ctx, doc, scale, W, H) {
  const bits = floydSteinberg(compositeGray(doc));
  ctx.fillStyle = '#000';
  for (let y = 0; y < H; y++) {
    for (let x = 0; x < W; x++) {
      if (bits[y * W + x]) ctx.fillRect(x * scale, y * scale, scale, scale);
    }
  }
}

function drawSelection(ctx, e, scale) {
  const x = e.x * scale, y = e.y * scale, w = e.w * scale, h = e.h * scale;
  ctx.strokeStyle = '#1a73e8';
  ctx.lineWidth = 1.5;
  ctx.strokeRect(x, y, w, h);
  ctx.fillStyle = '#1a73e8';
  ctx.fillRect(x + w - HANDLE, y + h - HANDLE, HANDLE, HANDLE); // bottom-right resize handle
}
```

- [ ] **Step 2: Manually verify rendering with a temporary harness**

Create a throwaway file `wp9523a/internal/server/static/canvas.check.html`:

```html
<!doctype html>
<meta charset="utf-8">
<title>canvas check</title>
<canvas id="c" style="border:1px solid #000"></canvas>
<button id="t">toggle 1-bpp</button>
<script type="module">
import { newDoc, addText, addBox } from './state.js';
import { drawEditor } from './canvas.js';
const doc = newDoc(120);
addBox(doc);
const t = addText(doc, 'Hi\nthere');
let bmp = false;
const c = document.getElementById('c');
function render() { drawEditor(c, doc, 4, t.id, bmp); }
document.getElementById('t').onclick = () => { bmp = !bmp; render(); };
render();
</script>
```

With the server running, open `http://localhost:8080/canvas.check.html`.
Expected: a landscape canvas showing a border box and the two-line text "Hi / there" with a blue selection outline + corner handle on the text; clicking the button toggles to a black-and-white dithered burn preview of the same layout.

- [ ] **Step 3: Delete the throwaway harness**

```bash
rm wp9523a/internal/server/static/canvas.check.html
```

- [ ] **Step 4: Verify the module still builds into the binary**

Run: `cd wp9523a && GOWORK=off go build ./...`
Expected: success (embed still valid).

- [ ] **Step 5: Commit**

```bash
cd wp9523a && git add internal/server/static/canvas.js && \
  git commit -m "feat(labelgui): editor canvas with selection + 1-bpp preview"
```

---

### Task 9: App shell + API client (`index.html`, `style.css`, `api.js`)

**Files:**
- Modify: `wp9523a/internal/server/static/index.html` (replace the placeholder)
- Create: `wp9523a/internal/server/static/style.css`
- Create: `wp9523a/internal/server/static/api.js`

**Interfaces:**
- Produces: the page markup (canvas + toolbar + properties + label settings/advanced + device bar + status line), the stylesheet, and the API client.
- `api.js` exports: `getDevices()`, `connect(addr, name)`, `disconnect()`, `getStatus()`, `print(payload)` — each returning a parsed JSON promise and throwing on `{error}` responses.

The wiring that brings these to life is Task 10. This task delivers a loading, styled shell whose Scan button can populate the device dropdown.

- [ ] **Step 1: Create the API client**

Create `wp9523a/internal/server/static/api.js`:

```js
// api.js — thin fetch wrappers over the labelgui server. Each throws Error(msg)
// when the server returns an {error} body.

async function req(method, path, body) {
  const opts = { method };
  if (body !== undefined) {
    opts.headers = { 'Content-Type': 'application/json' };
    opts.body = JSON.stringify(body);
  }
  const res = await fetch(path, opts);
  const text = await res.text();
  const data = text ? JSON.parse(text) : {};
  if (!res.ok || data.error) throw new Error(data.error || `HTTP ${res.status}`);
  return data;
}

export const getDevices = () => req('GET', '/api/devices');
export const connect = (addr, name) => req('POST', '/api/connect', { addr, name });
export const disconnect = () => req('POST', '/api/disconnect');
export const getStatus = () => req('GET', '/api/status');
export const print = (payload) => req('POST', '/api/print', payload);
```

- [ ] **Step 2: Create the stylesheet**

Create `wp9523a/internal/server/static/style.css`:

```css
* { box-sizing: border-box; }
body { margin: 0; font: 14px system-ui, sans-serif; color: #222; }
header { background: #1a73e8; color: #fff; padding: 8px 12px; font-weight: 600; }
#app { display: grid; grid-template-columns: 1fr 280px; gap: 12px; padding: 12px; }
#stage { overflow: auto; background: #f3f3f3; padding: 16px; border-radius: 6px; }
#editor { background: #fff; box-shadow: 0 1px 4px rgba(0,0,0,.2); }
#side { display: flex; flex-direction: column; gap: 12px; }
.panel { border: 1px solid #ddd; border-radius: 6px; padding: 10px; }
.panel h2 { margin: 0 0 8px; font-size: 12px; text-transform: uppercase; color: #666; }
button { font: inherit; padding: 6px 10px; border: 1px solid #bbb; border-radius: 4px; background: #fff; cursor: pointer; }
button.primary { background: #1a73e8; color: #fff; border-color: #1a73e8; }
button:disabled { opacity: .5; cursor: default; }
.row { display: flex; gap: 6px; flex-wrap: wrap; align-items: center; margin-bottom: 6px; }
label { display: flex; flex-direction: column; font-size: 12px; gap: 2px; }
input, select, textarea { font: inherit; padding: 4px; border: 1px solid #bbb; border-radius: 4px; }
input[type=number] { width: 70px; }
#status { font-size: 12px; }
.dot { display: inline-block; width: 8px; height: 8px; border-radius: 50%; background: #c00; margin-right: 4px; }
.dot.on { background: #0a0; }
#toast { position: fixed; bottom: 12px; left: 50%; transform: translateX(-50%); background: #333; color: #fff; padding: 8px 14px; border-radius: 4px; display: none; }
details summary { cursor: pointer; font-size: 12px; color: #666; }
```

- [ ] **Step 3: Replace the placeholder page**

Replace the contents of `wp9523a/internal/server/static/index.html`:

```html
<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>WP9523A Label Designer</title>
<link rel="stylesheet" href="./style.css">
</head>
<body>
<header>WP9523A Label Designer</header>
<div id="app">
  <div id="stage"><canvas id="editor"></canvas></div>
  <div id="side">
    <div class="panel">
      <h2>Add</h2>
      <div class="row">
        <button id="addText">Text</button>
        <button id="addImage">Image</button>
        <button id="addBox">Box self-test</button>
        <input type="file" id="imageFile" accept="image/png,image/jpeg" hidden>
      </div>
      <div class="row">
        <button id="rotate">Rotate 90°</button>
        <button id="forward">Forward</button>
        <button id="back">Back</button>
        <button id="delete">Delete</button>
      </div>
      <div class="row"><label>Preview <input type="checkbox" id="showBitmap"></label></div>
    </div>

    <div class="panel" id="propsPanel">
      <h2>Selected element</h2>
      <div id="props"><em>nothing selected</em></div>
    </div>

    <div class="panel">
      <h2>Label</h2>
      <div class="row"><label>Length (mm)<input type="number" id="lengthMM" value="40" min="1" step="1"></label></div>
      <details>
        <summary>Advanced print settings</summary>
        <div class="row"><label>Density<input type="number" id="density" value="39"></label>
          <label>Feed (mm)<input type="number" id="feedMM" value="0" step="0.5"></label></div>
        <div class="row"><label>Label type<select id="labelType"><option value="2">gap</option><option value="1">continuous</option></select></label>
          <label>Label len (mm)<input type="number" id="labelLenMM" value="40"></label></div>
        <div class="row"><label>Gap (mm)<input type="number" id="gapMM" value="2" step="0.5"></label></div>
        <div class="row"><label>Header wait (ms)<input type="number" id="headerWaitMs" value="1500"></label>
          <label>Print wait (ms)<input type="number" id="printWaitMs" value="3000"></label></div>
      </details>
    </div>

    <div class="panel">
      <h2>Printer</h2>
      <div class="row">
        <button id="scan">Scan</button>
        <select id="devices"><option value="">— scan first —</option></select>
      </div>
      <div class="row">
        <button id="connect">Connect</button>
        <button id="disconnect" disabled>Disconnect</button>
      </div>
      <div id="status"><span class="dot"></span><span id="statusText">disconnected</span></div>
      <div class="row"><button id="print" class="primary" disabled>Print</button></div>
    </div>
  </div>
</div>
<div id="toast"></div>
<script type="module" src="./main.js"></script>
</body>
</html>
```

Note: `main.js` is created in Task 10. Until then the page loads and styles correctly but the buttons are inert (the module 404s in the console) — that is expected and resolved by Task 10.

- [ ] **Step 4: Manually verify the shell loads and the API client works**

With the server running (`go run ./cmd/labelgui --no-open`), open `http://localhost:8080/`.
Expected: the styled two-column layout renders (toolbar, properties, label settings with an Advanced disclosure, printer panel, a red "disconnected" dot). In the browser console run:
```js
const api = await import('./api.js'); await api.getStatus();
```
Expected: `{state: 'disconnected', deviceName: '', width: 0}`.

- [ ] **Step 5: Commit**

```bash
cd wp9523a && git add internal/server/static/index.html internal/server/static/style.css internal/server/static/api.js && \
  git commit -m "feat(labelgui): app shell, stylesheet, and API client"
```

---

### Task 10: Wire the designer (`interactions.js`, `main.js`) + hardware validation

**Files:**
- Create: `wp9523a/internal/server/static/interactions.js`
- Create: `wp9523a/internal/server/static/main.js`

**Interfaces:**
- Consumes: everything from Tasks 6–9 (`state.js`, `raster.js`, `canvas.js`, `api.js`).
- Produces: `interactions.js` exports `attachCanvas(canvas, ctxObj)` (mouse drag/resize + hit-testing, calling back into a shared app context); `main.js` is the entry module that builds the app context, wires every control, runs the render loop, and drives connect/print.

This is the integration task: it makes the page usable and ends with a real print on hardware. Per the spec there is no JS unit harness here; verification is manual end-to-end plus a hardware check.

- [ ] **Step 1: Implement canvas interactions**

Create `wp9523a/internal/server/static/interactions.js`:

```js
// interactions.js — mouse hit-testing, dragging, and corner-resize on the
// editor canvas. Hit-testing uses each element's axis-aligned box (rotation is
// ignored for picking, which is good enough for v1).
import { HANDLE } from './canvas.js';

// attachCanvas wires pointer events. app must provide:
//   app.doc, app.scale, app.selectedId, app.select(id), app.render()
export function attachCanvas(canvas, app) {
  let mode = null; // 'move' | 'resize'
  let startX = 0, startY = 0, orig = null;

  const toDots = (ev) => {
    const r = canvas.getBoundingClientRect();
    return { x: (ev.clientX - r.left) / app.scale, y: (ev.clientY - r.top) / app.scale };
  };

  const topHit = (p) => {
    for (let i = app.doc.elements.length - 1; i >= 0; i--) {
      const e = app.doc.elements[i];
      if (p.x >= e.x && p.x <= e.x + e.w && p.y >= e.y && p.y <= e.y + e.h) return e;
    }
    return null;
  };

  const onHandle = (e, p) => {
    const hx = e.x + e.w, hy = e.y + e.h, m = HANDLE / app.scale;
    return p.x >= hx - m && p.x <= hx + m && p.y >= hy - m && p.y <= hy + m;
  };

  canvas.addEventListener('pointerdown', (ev) => {
    const p = toDots(ev);
    const sel = app.doc.elements.find((e) => e.id === app.selectedId);
    if (sel && onHandle(sel, p)) {
      mode = 'resize';
    } else {
      const hit = topHit(p);
      app.select(hit ? hit.id : null);
      mode = hit ? 'move' : null;
    }
    if (mode) {
      const e = app.doc.elements.find((x) => x.id === app.selectedId);
      orig = { x: e.x, y: e.y, w: e.w, h: e.h };
      startX = p.x;
      startY = p.y;
      canvas.setPointerCapture(ev.pointerId);
    }
    app.render();
  });

  canvas.addEventListener('pointermove', (ev) => {
    if (!mode) return;
    const p = toDots(ev);
    const e = app.doc.elements.find((x) => x.id === app.selectedId);
    if (!e) return;
    const dx = p.x - startX, dy = p.y - startY;
    if (mode === 'move') {
      e.x = Math.round(orig.x + dx);
      e.y = Math.round(orig.y + dy);
    } else {
      e.w = Math.max(4, Math.round(orig.w + dx));
      e.h = Math.max(4, Math.round(orig.h + dy));
    }
    app.render();
  });

  const end = (ev) => {
    if (mode) {
      mode = null;
      orig = null;
      try { canvas.releasePointerCapture(ev.pointerId); } catch {}
    }
  };
  canvas.addEventListener('pointerup', end);
  canvas.addEventListener('pointercancel', end);
}
```

- [ ] **Step 2: Implement the entry module**

Create `wp9523a/internal/server/static/main.js`:

```js
// main.js — entry point: builds the app context, wires controls, renders, and
// drives connect/print.
import * as state from './state.js';
import { drawEditor } from './canvas.js';
import { rasterize } from './raster.js';
import { attachCanvas } from './interactions.js';
import * as api from './api.js';

const canvas = document.getElementById('editor');
const $ = (id) => document.getElementById(id);

const app = {
  doc: state.newDoc(),
  scale: 4,
  selectedId: null,
  showBitmap: false,
  connected: false,
  select(id) { app.selectedId = id; renderProps(); },
  render() { drawEditor(canvas, app.doc, app.scale, app.selectedId, app.showBitmap); },
};

function toast(msg) {
  const t = $('toast');
  t.textContent = msg;
  t.style.display = 'block';
  setTimeout(() => { t.style.display = 'none'; }, 3000);
}

function selected() { return state.find(app.doc, app.selectedId); }

function renderProps() {
  const e = selected();
  const box = $('props');
  if (!e) { box.innerHTML = '<em>nothing selected</em>'; return; }
  if (e.type === 'text') {
    box.innerHTML = `
      <label>Text<textarea id="pText" rows="2">${e.text.replace(/</g, '&lt;')}</textarea></label>
      <div class="row"><label>Font px<input type="number" id="pFont" value="${e.fontPx}"></label>
        <label>Align<select id="pAlign">
          <option ${e.align==='left'?'selected':''}>left</option>
          <option ${e.align==='center'?'selected':''}>center</option>
          <option ${e.align==='right'?'selected':''}>right</option></select></label></div>`;
    $('pText').oninput = (ev) => { e.text = ev.target.value; app.render(); };
    $('pFont').oninput = (ev) => { e.fontPx = +ev.target.value || 8; app.render(); };
    $('pAlign').onchange = (ev) => { e.align = ev.target.value; app.render(); };
  } else {
    box.innerHTML = `<div class="row">type: ${e.type} · ${e.w}×${e.h} dots · rot ${e.rot}°</div>`;
  }
}

// Toolbar.
$('addText').onclick = () => { app.select(state.addText(app.doc).id); app.render(); };
$('addBox').onclick = () => { app.select(state.addBox(app.doc).id); app.render(); };
$('addImage').onclick = () => $('imageFile').click();
$('imageFile').onchange = (ev) => {
  const file = ev.target.files[0];
  if (!file) return;
  const reader = new FileReader();
  reader.onload = () => {
    const img = new Image();
    img.onload = () => { app.select(state.addImage(app.doc, reader.result, img).id); app.render(); };
    img.src = reader.result;
  };
  reader.readAsDataURL(file);
  ev.target.value = '';
};
$('rotate').onclick = () => { const e = selected(); if (e) { e.rot = (e.rot + 90) % 360; app.render(); renderProps(); } };
$('forward').onclick = () => { if (app.selectedId) { state.bringForward(app.doc, app.selectedId); app.render(); } };
$('back').onclick = () => { if (app.selectedId) { state.sendBack(app.doc, app.selectedId); app.render(); } };
$('delete').onclick = () => { if (app.selectedId) { state.removeElement(app.doc, app.selectedId); app.select(null); app.render(); } };
$('showBitmap').onchange = (ev) => { app.showBitmap = ev.target.checked; app.render(); };
$('lengthMM').oninput = (ev) => { state.setLengthMM(app.doc, +ev.target.value || 1); app.render(); };

// Printer controls.
$('scan').onclick = async () => {
  $('scan').disabled = true;
  $('scan').textContent = 'Scanning…';
  try {
    const devs = await api.getDevices();
    const sel = $('devices');
    sel.innerHTML = devs.length ? '' : '<option value="">none found</option>';
    for (const d of devs) {
      const o = document.createElement('option');
      o.value = d.address;
      o.dataset.name = d.name;
      o.textContent = `${d.name || '(no name)'} — ${d.address}`;
      sel.appendChild(o);
    }
  } catch (err) { toast(err.message); }
  $('scan').disabled = false;
  $('scan').textContent = 'Scan';
};

function setConnected(on, name) {
  app.connected = on;
  $('statusText').textContent = on ? `connected: ${name}` : 'disconnected';
  $('status').querySelector('.dot').classList.toggle('on', on);
  $('connect').disabled = on;
  $('disconnect').disabled = !on;
  $('print').disabled = !on;
}

$('connect').onclick = async () => {
  const sel = $('devices');
  const addr = sel.value;
  const name = sel.selectedOptions[0]?.dataset.name || '';
  $('connect').disabled = true;
  $('statusText').textContent = 'connecting…';
  try {
    await api.connect(addr, name);
    setConnected(true, name || addr);
  } catch (err) { toast(err.message); setConnected(false); }
};

$('disconnect').onclick = async () => {
  try { await api.disconnect(); } catch (err) { toast(err.message); }
  setConnected(false);
};

$('print').onclick = async () => {
  const r = rasterize(app.doc);
  const payload = {
    width: r.width, height: r.height, pixels: r.pixelsBase64,
    density: +$('density').value, feedMM: +$('feedMM').value,
    labelType: +$('labelType').value, labelLenMM: +$('labelLenMM').value,
    gapMM: +$('gapMM').value, headerWaitMs: +$('headerWaitMs').value, printWaitMs: +$('printWaitMs').value,
  };
  $('print').disabled = true;
  $('statusText').textContent = 'printing…';
  try {
    await api.print(payload);
    toast('printed ✓');
    $('statusText').textContent = `connected (done)`;
  } catch (err) { toast('print failed: ' + err.message); $('statusText').textContent = 'connected'; }
  $('print').disabled = !app.connected;
};

attachCanvas(canvas, app);
app.render();
renderProps();
```

- [ ] **Step 3: Manually verify the designer end-to-end (no hardware)**

With the server running, open `http://localhost:8080/`:
- Click **Text** → a text element appears and is selected; edit its text/font/align in the properties panel and watch the canvas update.
- Drag the text to reposition; drag its bottom-right handle to resize.
- Click **Rotate 90°** repeatedly → the element rotates.
- Click **Image**, choose a PNG → it appears; toggle **Preview** → the canvas shows the dithered 1-bpp burn pixels.
- Click **Box self-test** → a full-label border appears.
- Change **Length (mm)** → the canvas grows/shrinks.

Expected: all interactions work and the preview toggle shows a faithful black-and-white render.

- [ ] **Step 4: Verify the full Go suite and build still pass**

Run: `cd wp9523a && GOWORK=off go test ./... && GOWORK=off go build ./...`
Expected: tests PASS, build succeeds (all static assets embed).

- [ ] **Step 5: Hardware validation (printer ON, label loaded, roll seated)**

From Terminal.app: `cd wp9523a && go run ./cmd/labelgui` (opens the browser).
- Click **Scan**, select `9523A_1AE5`, click **Connect** → status turns green.
- Design a label with text + the box, click **Print**.
- Design a label with an image, click **Print**.

Expected: both labels print on the WP9523A. If a print comes out rotated 180°/upside-down relative to the on-screen landscape design, flip the rotation in `raster.js` `rotate90CW` per its comment (`nx = y, ny = W-1-x`), rebuild, and reprint to confirm.

- [ ] **Step 6: Commit**

```bash
cd wp9523a && git add internal/server/static/interactions.js internal/server/static/main.js && \
  git commit -m "feat(labelgui): wire the designer (drag/resize, controls, connect, print)"
```

---

### Task 11: Documentation

**Files:**
- Modify: `wp9523a/README.md`
- Modify: `/Users/junaid/Documents/code/bluetooth/README.md` (root master progress — on disk; not under git by design)

**Interfaces:** none (docs only).

- [ ] **Step 1: Add a GUI section to the module README**

In `wp9523a/README.md`, after the "Run" section, add:

```markdown
## Label designer GUI (`labelgui`)

A local web app: drag text/image/box elements onto a horizontal label, rotate
in 90° steps, preview the exact 1-bpp output, and print over BLE.

```bash
cd wp9523a
go run ./cmd/labelgui            # serve on localhost:8080 and open the browser
go run ./cmd/labelgui --no-open  # serve without opening a browser
```

Run it from **Terminal.app** so it inherits the Bluetooth permission. The
browser renders the label at the printer's exact 96-dot resolution and posts the
finished bitmap; the Go server (`internal/server`) drives the existing print
sequence over a persistent connection. Validated on hardware (text + image).
```

- [ ] **Step 2: Update the module README test note**

In `wp9523a/README.md`, in the "Tests" section, append:

```markdown

The `labelgui` server (bitmap decode, connection lifecycle, print sequence,
width-mismatch) is unit-tested against a fake transport. The browser modules
`raster.js` and `state.js` have in-browser assertion harnesses
(`/raster.test.html`, `/state.test.html`); the rest of the UI is verified by the
preview==print invariant and a hardware check.
```

- [ ] **Step 3: Add the Phase 6 row to the root progress table**

In `/Users/junaid/Documents/code/bluetooth/README.md`, add a row to the Phase status table after the Phase 5 row (line 22):

```markdown
| 6 — Label designer GUI | ✅ working | `labelgui` web app: drag-and-drop text/image/box designer (horizontal canvas, 90° rotation), browser renders the 1-bpp raster, Go server drives the print over BLE ([wp9523a/cmd/labelgui](wp9523a/cmd/labelgui/)). Validated on hardware. |
```

- [ ] **Step 4: Verify the docs render and commit the module README**

Run: `cd wp9523a && git add README.md && git commit -m "docs: document the labelgui designer"`
Expected: commit succeeds. (The root `README.md` is intentionally not under git; leave the edit on disk.)

---

## Self-Review

**1. Spec coverage:**
- Local web UI (Go server + browser) → Tasks 3–5, 9–10. ✓
- Browser-renders / Go-prints architecture, preview==print → Tasks 6, 8, 10. ✓
- Free drag-and-drop canvas → Task 10 (`interactions.js`). ✓
- Text + image + box content → Tasks 7, 10. ✓
- 90° rotation → Task 10 (`rotate` button) + element `rot` rendering (Task 6). ✓
- Horizontal/landscape canvas + 90° export rotation → Tasks 6 (`rotate90CW`), 8. ✓
- Canvas length preset (278) + adjustable mm → Tasks 7 (`setLengthMM`), 9, 10. ✓
- Device list + connect status → Tasks 1, 3, 9, 10. ✓
- Advanced print knobs → Task 9 (markup) + Task 10 (payload). ✓
- Persistent connection, connect-once/print-many → Task 3. ✓
- Endpoints `/`, `/api/devices|connect|disconnect|status|print` → Tasks 3, 4. ✓
- Print contract (width/height/pixels/params, base64 packed 1-bpp) → Tasks 2, 4, 10. ✓
- Width-mismatch rejection → Task 4. ✓
- `go:embed` self-contained binary, no new Go deps, no JS build/CDN → Tasks 5–10. ✓
- Testing seam (fake transport), all non-BLE Go logic tested → Tasks 2–4. ✓
- Error handling (no device, connect fail, bad image, mismatch, mid-print) → Tasks 3, 4, 9, 10. ✓
- Out-of-scope items (save/load, free rotation, multi-client, auth) correctly omitted. ✓

**2. Placeholder scan:** No TBD/TODO/"handle edge cases"/"similar to Task N". Every code step shows complete code; every command shows expected output. ✓

**3. Type consistency:**
- `Conn`/`Connector` signatures identical across Tasks 3, 4 (server), 5 (cmd `bleConnector`). ✓
- `transport.Device{Name,Address}` (Task 1) used by `Connector.List`, `handleDevices`, `bleConnector.List`, and `api.js`/`main.js` (`d.address`, `d.name`). ✓
- `decodeBitmap(width,height,b64)` (Task 2) called in Task 4 with matching args. ✓
- `protocol.NewWithSleep(t,job,sleep)` (Task 4) matches the call in `handlePrint` and the protocol test. ✓
- Document model `{widthDots,lengthDots,elements,seq}` + element fields consistent across `state.js` (Task 7), `raster.js` (Task 6), `canvas.js` (Task 8), `interactions.js`/`main.js` (Task 10). ✓
- `rasterize(doc)` returns `{width,height,pixelsBase64}`; `main.js` maps `pixelsBase64`→`pixels` in the print payload, matching the server's `Pixels` JSON field. ✓
- `drawEditor(canvas,doc,scale,selectedId,showBitmap)` and `attachCanvas(canvas,app)` signatures match their callers in `main.js`. ✓
- API client method names (`getDevices`/`connect`/`disconnect`/`getStatus`/`print`) match `main.js` usage. ✓

No inconsistencies found.
