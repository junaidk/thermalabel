// Command labelgui serves the WP9523A label-designer web app on localhost and
// drives the printer over BLE. Run it from Terminal.app so it inherits the
// macOS Bluetooth permission:
//
//	go run ./cmd/labelgui          # opens http://localhost:8080
package main

import (
	"flag"
	"fmt"
	"io/fs"
	"net/http"
	"os/exec"
	"time"

	"github.com/junaidk/thermalabel/internal/server"
	"github.com/junaidk/thermalabel/internal/transport"
)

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

	sub, err := fs.Sub(server.StaticFS, "static")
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
