package server

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/junaidk/thermalabel/internal/transport"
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

func configMode(t *testing.T, s *Server) string {
	t.Helper()
	rr := do(t, s.Handler(), "GET", "/api/config", "")
	if rr.Code != 200 {
		t.Fatalf("config code = %d, want 200", rr.Code)
	}
	var cfg struct {
		Bluetooth string `json:"bluetooth"`
	}
	if err := json.Unmarshal(rr.Body.Bytes(), &cfg); err != nil {
		t.Fatal(err)
	}
	return cfg.Bluetooth
}

func TestConfigHostMode(t *testing.T) {
	if got := configMode(t, newTestServer(&fakeConnector{})); got != "host" {
		t.Fatalf("bluetooth = %q, want host", got)
	}
}

func TestConfigBrowserMode(t *testing.T) {
	if got := configMode(t, NewBrowserServer(nil)); got != "browser" {
		t.Fatalf("bluetooth = %q, want browser", got)
	}
}

func TestBrowserModeHasNoPrinterRoutes(t *testing.T) {
	h := NewBrowserServer(nil).Handler()
	for _, r := range [][2]string{
		{"GET", "/api/devices"}, {"POST", "/api/connect"}, {"POST", "/api/disconnect"},
		{"GET", "/api/status"}, {"POST", "/api/print"},
	} {
		if rr := do(t, h, r[0], r[1], "{}"); rr.Code != http.StatusNotFound {
			t.Errorf("%s %s code = %d, want 404", r[0], r[1], rr.Code)
		}
	}
}
