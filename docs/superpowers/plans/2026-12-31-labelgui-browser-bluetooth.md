# labelgui Browser Bluetooth Mode Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Add a `labelgui` mode that prints through the Bluetooth adapter of the device that opens the page.

**Architecture:** A startup flag selects `host` or `browser` mode. The page reads the mode from `GET /api/config` and selects one of two backends with the same functions. The browser backend does the sequence of `internal/protocol` with Web Bluetooth.

**Tech Stack:** Go 1.26 standard library, plain JavaScript modules, Web Bluetooth, Docker.

**Spec:** `docs/superpowers/specs/2026-12-31-labelgui-browser-bluetooth-design.md`

## Global Constraints

- The default behavior of `labelgui` does not change. `labelprint` does not change.
- `state.js`, `canvas.js`, `raster.js` and `interactions.js` do not change.
- All current tests pass without changes. Thus the signature of `NewServer` does not change.
- Add no Go or JavaScript dependencies. There is no JavaScript build step.
- Service `0xFFF0`, write `0xFFF1`, notify `0xFFF4`, name prefix `9523A_`.
- Write comments, documents and commit messages in ASD-STE100. Do not add AI attribution.
- Work on the branch `browser-bluetooth`. Commit only after the owner agrees to commits.

## Review Focus

1. The user closes the picker: the page shows `disconnected` with no error message, and Connect works again. (Task 3)
2. The printer turns off during a batch: the print fails with the label number, and the page stays `disconnected`. (Tasks 2 and 4)
3. The printer reports no width: the print uses the label width, as in Go. (Task 2)
4. The connection opens but `FFF0` is missing: the page releases the device and shows the error. (Task 3)
5. The browser has no Web Bluetooth: the editor works and Connect is disabled. (Task 4)

## Files

| File | Responsibility |
|------|----------------|
| `internal/server/server.go`, `server_test.go` | Mode, `/api/config`, routes |
| `cmd/labelgui/main.go` | Flags |
| `internal/server/golden_test.go` | Makes and checks the sample print jobs |
| `internal/server/static/testdata/jobs.json` | Sample print jobs |
| `internal/server/static/packets.js`, `packets.test.html` | Packet bytes |
| `internal/server/static/webble.js`, `webble.test.html` | Print sequence and connection |
| `internal/server/static/main.js`, `index.html` | Backend selection and page state |
| `Dockerfile`, `.dockerignore`, `Makefile`, `README.md` | Release and documents |

To run a `*.test.html` page: start `go run ./cmd/labelgui --no-open`, then open `http://localhost:8080/<name>.test.html`. The page must end with `ALL PASS`. Use the `check` function style of `state.test.html`.

---

### Task 1: Server mode and flags

**Files:** Modify `internal/server/server.go`, `cmd/labelgui/main.go`. Test `internal/server/server_test.go`.

**Interfaces:**
- Produces: `func NewBrowserServer(static fs.FS) *Server`
- Produces: `GET /api/config` returns `{"bluetooth":"host"}` or `{"bluetooth":"browser"}`

- [ ] **Step 1: Write the failing tests**
  - `TestConfigHostMode`: `NewServer(...)` gives code 200 and `bluetooth == "host"`.
  - `TestConfigBrowserMode`: `NewBrowserServer(nil)` gives code 200 and `bluetooth == "browser"`.
  - `TestBrowserModeHasNoPrinterRoutes`: each of these gives 404 from `NewBrowserServer(nil)`: `GET /api/devices`, `POST /api/connect`, `POST /api/disconnect`, `GET /api/status`, `POST /api/print`.
- [ ] **Step 2:** Run `go test ./internal/server/`. Expected: FAIL, `undefined: NewBrowserServer`.
- [ ] **Step 3:** Implement the constructor and the route. Register the five printer routes only in `host` mode.
- [ ] **Step 4:** Add the flags to `main.go`:
  - `--bluetooth` (default `host`). For a value that is not `host` or `browser`, print an error to stderr and exit with code 2.
  - `--listen` (default `localhost`). Use `net.JoinHostPort` for the listen address. The URL that opens stays `http://localhost:<port>`.
  - If `ListenAndServe` fails in `browser` mode, exit with code 1, so that Docker sees the failure.
- [ ] **Step 5:** Run `go test ./... && go vet ./...`. Expected: PASS. Run `go run ./cmd/labelgui --bluetooth x`. Expected: an error and a nonzero exit.
- [ ] **Step 6:** Commit: `feat: add browser Bluetooth mode to the labelgui server`

### Task 2: Packets and print sequence in JavaScript

**Files:** Create `internal/server/golden_test.go`, `static/testdata/jobs.json`, `static/packets.js`, `static/packets.test.html`, `static/webble.js`, `static/webble.test.html`.

**Interfaces:**
- Produces in `packets.js`:
  - `header(total, labelType, density, labelLenMM, gapMM) -> Uint8Array`
  - `rowPackets(packed, width, height) -> Uint8Array[]`. `packed` has `width / 8` bytes for each row.
- Produces in `webble.js`: `printJob(link, payload, sleep) -> Promise<void>`
  - `link.write(bytes)` returns a Promise. `link.onNotify` is a property that `printJob` sets to a function that accepts a `Uint8Array`.
  - `payload` is the object that `main.js` sends to `api.print` now.
- `jobs.json` is an array of `{name, payload, writes}`. Each item in `writes` is a hex string.

- [ ] **Step 1: Write `TestGoldenJobs`.** Send each payload to `/api/print` with `fakeConn` and `widthStatus(96)`. Compare the full write log with `jobs.json`. A `-update` flag writes the file. All cases use width 96 and wait times of 0. The pixels have a pattern that is not symmetrical and that includes x=0.

| Name | Height | labelType | gapMM | feedMM |
|------|--------|-----------|-------|--------|
| `gap` | 16 | 2 | 2 | 0 |
| `partial-last-packet` | 18 | 2 | 2.5 | 0 |
| `tall-with-feed` | 320 | 2 | 2 | 1.5 |
| `continuous` | 278 | 1 | 2 | 0 |

- [ ] **Step 2:** Run `go test ./internal/server/ -run Golden -update`, then run it without `-update`. Expected: PASS. Check that `partial-last-packet` ends with a packet that has row count 2.
- [ ] **Step 3: Write `packets.test.html`.** For each job, compare the header and row packets with `writes[2]` and `writes.slice(3)`. Add the blank feed rows in the test: `Math.floor(feedMM * 8 + 0.5)`.
- [ ] **Step 4: Write `webble.test.html`** for `printJob` with a fake link and a sleep that does not wait:
  - For each job, the full write log is equal to `writes`.
  - A reported width of 80 rejects with `printer width 80 != design width 96`. The only write is `01`.
  - No reported width: the print completes.
  - A write that rejects makes `printJob` reject.
  - A second print on the same link completes and does not use the status of the first print.
- [ ] **Step 5:** Open both pages. Expected: FAIL, because the modules do not exist.
- [ ] **Step 6:** Implement `packets.js` and `printJob`. Copy the sequence, the wait times (300, 600, 200, `headerWaitMs`, 500 ms) and the notification rules from `internal/protocol/protocol.go`. Decode `pixelsBase64` from the `pixels` field. Poll for completion each 100 ms, for `printWaitMs` at most.
- [ ] **Step 7:** Open both pages. Expected: `ALL PASS`.
- [ ] **Step 8:** Commit: `feat: add the print sequence in JavaScript`

### Task 3: Web Bluetooth connection

**Files:** Modify `static/webble.js`, `static/webble.test.html`.

**Interfaces:**
- Consumes: `printJob` from Task 2.
- Produces: `createBackend({ bluetooth, sleep, onDisconnect })` returns `{ connect, disconnect, print }`
  - `bluetooth` defaults to `navigator.bluetooth`.
  - `connect() -> Promise<string|null>` gives the trimmed device name, or `null` if the user closes the picker.
  - `print(payload) -> Promise<void>`
- Produces: `unsupportedReason() -> string`. It is empty if the browser can print.

- [ ] **Step 1: Write the failing tests** with a fake `bluetooth` object:
  - `requestDevice` gets `{ filters: [{ namePrefix: '9523A_' }], optionalServices: [0xfff0] }`.
  - The name `'9523A_1AE5        '` gives `'9523A_1AE5'`.
  - A `NotFoundError` from the picker gives `null`. A different error rejects.
  - If `getPrimaryService` rejects, `gatt.disconnect` runs one time and `connect` rejects.
  - A `gattserverdisconnected` event calls `onDisconnect` one time. Then `print` rejects with `not connected`.
  - Two prints on one connection call `startNotifications` one time.
- [ ] **Step 2:** Open the page. Expected: FAIL.
- [ ] **Step 3:** Implement. Call `requestDevice` before any `await`, because the browser needs the user click. Write with `writeValueWithResponse`. `unsupportedReason` checks `window.isSecureContext` first, then `navigator.bluetooth`. Use this text:
  - `Bluetooth printing needs HTTPS or localhost.`
  - `This browser cannot print over Bluetooth. Use Chrome or Edge on a computer or an Android device.`
- [ ] **Step 4:** Open the page. Expected: `ALL PASS`.
- [ ] **Step 5:** Commit: `feat: connect to the printer with Web Bluetooth`

### Task 4: Page integration

**Files:** Modify `static/main.js`, `static/index.html`.

**Interfaces:** Consumes `createBackend`, `unsupportedReason` and `GET /api/config`.

- [ ] **Step 1:** In `index.html`, add `id="scanRow"` to the row with Scan. Add `<div id="bleNote" class="note" hidden></div>` to the Printer panel.
- [ ] **Step 2:** In `main.js`, read `/api/config` when the page loads. Keep Connect disabled until the mode is known. If the request fails, show a toast and keep Connect disabled.
- [ ] **Step 3:** In `browser` mode, hide `scanRow` and use the browser backend for connect, disconnect and print. If `unsupportedReason()` is not empty, show it in `bleNote` and keep Connect disabled.
- [ ] **Step 4:** Make `onDisconnect` call `setConnected(false)`. In the error path of Print, set the status text to `connected` only if `app.connected` is true.
- [ ] **Step 5:** Check these in Chrome:
  - Default mode: Scan is visible and the page has no console errors.
  - `--bluetooth browser`: Scan is hidden and Connect opens the picker. Cancel gives `disconnected` with no toast.
  - `navigator.bluetooth` removed before load: the message shows, and Add Text works.
- [ ] **Step 6:** Run `go test ./... && go vet ./...`. Open all four test pages. Expected: PASS and `ALL PASS`.
- [ ] **Step 7:** Commit: `feat: select the Bluetooth mode in the label designer`

### Task 5: Hardware test (the owner does this)

**STOP. Do not start Task 6 until the owner reports the result.**

- [ ] **Step 1:** Run `go run ./cmd/labelgui --bluetooth browser`. In Chrome, connect and print one text label, one image label and a batch of two placeholder rows.
- [ ] **Step 2:** Turn off the printer while the page is connected. Expected: the page shows `disconnected`. Turn it on, connect and print again.
- [ ] **Step 3:** Run `go run ./cmd/labelgui` from Terminal.app and print one label in `host` mode.

If a print fails, use superpowers:systematic-debugging. If we cannot correct it, stop the project here.

### Task 6: Container, release and documents

**Files:** Create `Dockerfile`, `.dockerignore`, `Makefile`. Modify `README.md`.

- [ ] **Step 1:** Write the `Dockerfile`. Build `./cmd/labelgui` in `golang:1.26` with `CGO_ENABLED=0`. Copy the binary to `gcr.io/distroless/static-debian12:nonroot`. Expose 8080. The entry point is `labelgui --bluetooth browser --listen 0.0.0.0 --no-open`. Exclude `.git`, `docs`, `research` and `.superpowers` in `.dockerignore`.
- [ ] **Step 2:** Write the `Makefile` with a `test` target and the `release` target from `docs/release-contract.md` in the proxmox repo. Use `APP := labelgui`.
- [ ] **Step 3:** Run `docker build -t labelgui:test .`, then `docker run --rm -p 8081:8080 labelgui:test`. Expected: `curl localhost:8081/api/config` gives `{"bluetooth":"browser"}`, and `/` gives 200.
- [ ] **Step 4:** Add to `README.md`: the two modes, the flags, the supported browsers, the HTTPS rule and `make release`. State which hardware tests passed.
- [ ] **Step 5:** Commit: `feat: add the labelgui container and release target`

### Task 7: Deployment (each server change needs approval from the owner)

- [ ] **Step 1:** Ask the `proxmox-iac` session to prepare `stacks/labelgui/` and the Caddy route for `labels.gammaray.work` on a branch. The port is 8080. There are no volumes, secrets or backup paths.
- [ ] **Step 2:** The owner reviews and approves that change and the first release.
- [ ] **Step 3:** Run `make release`. Expected: `https://labels.gammaray.work/api/config` gives `{"bluetooth":"browser"}`.
- [ ] **Step 4:** The owner prints one label from each type of device that they will use. A Mac test does not prove Android, Windows or Linux, because the Bluetooth packet size can be different.
