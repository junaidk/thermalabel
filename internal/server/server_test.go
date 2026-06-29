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
