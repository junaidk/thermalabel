package server

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"sync"
	"time"

	"github.com/junaidk/thermalabel/internal/protocol"
	"github.com/junaidk/thermalabel/internal/raster"
	"github.com/junaidk/thermalabel/internal/transport"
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

// NewBrowserServer builds a Server for browser mode. The page prints with the
// Bluetooth adapter of the client device, so the server has no printer routes.
func NewBrowserServer(static fs.FS) *Server {
	return &Server{static: static}
}

// Handler returns the routed HTTP handler.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/config", s.handleConfig)
	if s.conn != nil {
		mux.HandleFunc("GET /api/devices", s.handleDevices)
		mux.HandleFunc("POST /api/connect", s.handleConnect)
		mux.HandleFunc("POST /api/disconnect", s.handleDisconnect)
		mux.HandleFunc("GET /api/status", s.handleStatus)
		mux.HandleFunc("POST /api/print", s.handlePrint)
	}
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

// handleConfig tells the page which Bluetooth adapter to use.
func (s *Server) handleConfig(w http.ResponseWriter, r *http.Request) {
	mode := "host"
	if s.conn == nil {
		mode = "browser"
	}
	writeJSON(w, 200, map[string]string{"bluetooth": mode})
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
