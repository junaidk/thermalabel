# WP9523A — `labelprint` (Go production CLI)

Drives the Vson WP9523A BLE thermal label printer from macOS. Lifts the validated
proof-of-concept ([research/phase5-go-poc/](research/phase5-go-poc/)) into clean
packages and adds text + image content. (Built in Phase 5 — see the
[project progress doc](docs/PROGRESS.md).)

## Layout

- `cmd/labelprint` — CLI entry point.
- `internal/raster` — pure encoder: `Header` (0x02), `Pack` (0x03), `BuildBox`,
  `RenderText` (bundled Go font), `LoadImage` (PNG/JPEG, scaled + Floyd–Steinberg).
- `internal/transport` — BLE central (scan/connect/discover/subscribe/write).
- `internal/protocol` — the `01→04→02→rows` sequence, width auto-detect, flow control.

## Run (from Terminal.app — needs the Bluetooth permission prompt)

Install with `go install github.com/junaidk/thermalabel/cmd/labelprint@latest`
(and `.../cmd/labelgui@latest`), or run from source:

```bash
cd thermalabel
go run ./cmd/labelprint --dry-run                 # dump bytes, no hardware
go run ./cmd/labelprint                            # box self-test label
go run ./cmd/labelprint --text "Hello\nWorld"      # text label
go run ./cmd/labelprint --image logo.png           # image label
go run ./cmd/labelprint --list                     # list BLE devices
```

Flags: `--addr`, `--text`, `--image`, `--font-size`, `--density` (39),
`--height` (278, box only), `--feed` (mm), `--label-type` (2), `--label-len`
(40), `--gap` (2.0), `--header-wait` (1.5s), `--print-wait` (3s),
`--scan-timeout` (20s), `--dry-run`, `--list`.

## Selecting the printer

By default the tools match the printer **by advertised name** — the constant
`DeviceName = "9523A_1AE5"` in `internal/transport/transport.go`. No BLE address
is hardcoded.

- **Target a specific unit by address:** pass `labelprint --addr <UUID>`, or in
  `labelgui` click **Scan** and pick the device. On macOS this is CoreBluetooth's
  opaque per-host **peripheral UUID** (e.g. `1E69E259-…`), *not* the BLE MAC — and
  it can differ on another Mac or after re-pairing.
- **Discover the UUID:** `go run ./cmd/labelprint --list` (or **Scan** in
  `labelgui`) lists each advertised device's address and name.
- **Change the auto-match default** (e.g. a different WP9523A unit advertising
  `9523A_<suffix>`): edit `DeviceName` in `internal/transport/transport.go` and
  rebuild — then update the matcher expectations in `transport_test.go`.

## Label designer GUI (`labelgui`)

A local web app: drag text/placeholder/image/box elements onto a horizontal
label, rotate in 90° steps, style text (bold/italic/underline), auto-fit images
to the label, preview the exact 1-bpp output, and print over BLE. A **text
placeholder** holds a list of values (one per line or comma-separated) and
prints one label per row (multiple placeholders zip by row); a **Copies** count
prints N copies of a plain label. Batches print as sequential jobs over one
connection.

```bash
cd thermalabel
go run ./cmd/labelgui            # serve on localhost:8080 and open the browser
go run ./cmd/labelgui --no-open  # serve without opening a browser
```

### Bluetooth modes

| Mode | Command | Adapter that prints |
|------|---------|---------------------|
| Host (default) | `labelgui` | The computer that runs `labelgui` |
| Browser | `labelgui --bluetooth browser` | The device that opens the page |

In browser mode, the server needs no Bluetooth access. Thus it can run in a container
that is not near the printer. **Connect** opens the device picker of the browser, which
shows each printer with a name that starts with `9523A_`.

- Use Chrome or Edge on a computer or an Android device. Firefox, Safari and all iPhone
  and iPad browsers cannot print.
- In Brave, turn on `brave://flags/#brave-web-bluetooth-api`.
- The page must use HTTPS or `localhost`.
- The server has no login. Limit the access in the reverse proxy.
- We printed labels from Chrome on macOS and from Vivaldi on Android. We did not test
  Windows or Linux.

`--listen` sets the address on which the server listens. The default is `localhost`.

### Release

`make release` builds the image `own/labelgui:<git hash>` on the Docker host. Then it
deploys the `labelgui` stack. The container uses browser mode on port 8080.

In host mode, run it from **Terminal.app** so it inherits the Bluetooth permission. The
browser renders the label at the printer's exact 96-dot resolution and posts the
finished bitmap; the Go server (`internal/server`) drives the existing print
sequence over a persistent connection. **Validated on hardware (2026-06-29):**
text, image, placeholder batches, and copies all print on the WP9523A over BLE.

## Tests

```bash
cd thermalabel && go test ./... && go vet ./...
```

All non-BLE logic is unit-tested (encoder byte-parity, text/image rendering,
matcher, and the full print sequence against a fake transport). The packaged
CLI is **validated on hardware (2026-06-29)**: `--text` and `--image` both
print real labels on the WP9523A over BLE from macOS.

The `labelgui` server (bitmap decode, connection lifecycle, print sequence,
width-mismatch) is unit-tested against a fake transport. The browser modules
`raster.js`, `state.js`, `packets.js` and `webble.js` have in-browser assertion harnesses
(`/raster.test.html`, `/state.test.html`, `/packets.test.html`, `/webble.test.html`) covering rasterization, text styling,
placeholder resolution, the batch-run planner, and image auto-fit; the rest of
the UI is verified by the preview==print invariant and an end-to-end check.
