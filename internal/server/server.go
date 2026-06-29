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
	conn   Connector
	scanTO time.Duration
	static fs.FS
	sleep  func(time.Duration) // indirected so print tests skip settle delays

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
	prev := s.live
	s.live, s.devName = conn, req.Name
	s.mu.Unlock()
	if prev != nil {
		_ = prev.Disconnect()
	}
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

func (s *Server) handlePrint(w http.ResponseWriter, r *http.Request) {
	writeErr(w, http.StatusNotImplemented, "print not implemented yet")
}
