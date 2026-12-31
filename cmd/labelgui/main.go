// Command labelgui serves the WP9523A label-designer web app on localhost and
// drives the printer over BLE. Run it from Terminal.app so it inherits the
// macOS Bluetooth permission:
//
//	go run ./cmd/labelgui          # opens http://localhost:8080
//
// With --bluetooth browser, the page prints with the Bluetooth adapter of the
// device that opens it. The server then needs no Bluetooth access.
package main

import (
	"flag"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strconv"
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
	port := flag.Int("port", 8080, "port to serve on")
	listen := flag.String("listen", "localhost", "address to listen on (0.0.0.0 for all interfaces)")
	mode := flag.String("bluetooth", "host", "Bluetooth adapter to use: host (this computer) or browser (the device that opens the page)")
	scanTimeout := flag.Duration("scan-timeout", 20*time.Second, "BLE scan timeout for /api/devices and /api/connect")
	noOpen := flag.Bool("no-open", false, "do not auto-open the browser")
	flag.Parse()

	sub, err := fs.Sub(server.StaticFS, "static")
	if err != nil {
		panic(err)
	}
	var srv *server.Server
	switch *mode {
	case "host":
		srv = server.NewServer(bleConnector{}, *scanTimeout, sub)
	case "browser":
		srv = server.NewBrowserServer(sub)
	default:
		fmt.Fprintf(os.Stderr, "error: --bluetooth must be host or browser, got %q\n", *mode)
		os.Exit(2)
	}
	addr := net.JoinHostPort(*listen, strconv.Itoa(*port))
	host := *listen
	if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
		host = "localhost" // a browser cannot open 0.0.0.0
	}
	url := "http://" + net.JoinHostPort(host, strconv.Itoa(*port))
	fmt.Printf("labelgui listening on %s, Bluetooth mode %s (printer should be ON)\n", addr, *mode)
	if !*noOpen {
		_ = exec.Command("open", url).Start() // macOS; best-effort
	}
	if err := http.ListenAndServe(addr, srv.Handler()); err != nil {
		fmt.Println("error:", err)
		if *mode == "browser" {
			os.Exit(1) // Docker must see the failure
		}
	}
}
