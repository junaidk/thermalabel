# labelgui browser Bluetooth mode: design

## Intent

`labelgui` prints through the Bluetooth adapter of the computer that runs the server.
We want to deploy `labelgui` to a home server that is not near the printer.
In the new mode, the browser prints through the Bluetooth adapter of the device that opens the page.

## Goals

- One binary and one web page support both modes.
- The default behavior of `labelgui` does not change.
- The new mode runs in a Docker container without Bluetooth access.
- A label prints the same way in both modes.

## Non-goals

- iPhone, iPad, Safari and Firefox support. These browsers do not have Web Bluetooth.
- Changes to `labelprint`.
- A login. Caddy limits access to the LAN and Tailscale.
- Storage of labels on the server.

## Approaches

| Approach | Advantage | Disadvantage | Result |
|----------|-----------|--------------|--------|
| A mode in `labelgui` | Least duplication | `labelgui` code changes | Selected by the owner |
| A new server that shares the editor files | `labelgui` code does not change | A second page and main script | Not selected |
| A full copy of the web app | The apps are fully separate | Each editor change is necessary two times | Not selected |

## Design

### Server

| Flag | Default | Purpose |
|------|---------|---------|
| `--bluetooth` | `host` | `host` uses the adapter of the server. `browser` uses the adapter of the client device. |
| `--listen` | `localhost` | The address on which the server listens. The container uses `0.0.0.0`. |

- `GET /api/config` returns `{"bluetooth": "host"}` or `{"bluetooth": "browser"}`.
- In `browser` mode, the server does not register the device, connect, disconnect, status and print routes.
- An unknown `--bluetooth` value stops the program with an error.

### Web page

| File | Change |
|------|--------|
| `packets.js` (new) | Builds the `0x02` header and the `0x03` row packets. It has no Bluetooth code. |
| `webble.js` (new) | Connects, disconnects and runs the print sequence with Web Bluetooth. |
| `api.js` | Keeps the current functions for `host` mode. |
| `main.js` | Reads the mode when the page loads. Then it uses `api.js` or `webble.js`. |
| `index.html` | Gets a place for the message about browser support. |

The editor files `state.js`, `canvas.js`, `raster.js` and `interactions.js` do not change.

### Behavior in browser mode

1. The page hides the Scan button and the device list.
2. Connect opens the device picker of the browser. The picker shows devices with the name prefix `9523A_`.
3. The page connects to service `FFF0`, write characteristic `FFF1` and notify characteristic `FFF4`.
4. Print uses the same sequence, wait times and settings as `internal/protocol`.
5. Each write waits for the response of the printer.
6. The page stops the print if the printer reports a width that is different from the label width.

### Errors

| Condition | Result |
|-----------|--------|
| The browser has no Web Bluetooth | The page shows a message and disables Connect. The editor continues to work. |
| The page does not use HTTPS or `localhost` | The page shows a message that HTTPS is necessary. |
| The user closes the picker | The page goes back to `disconnected`. |
| The connection stops | The page shows `disconnected`. A print in progress fails with the label number. |

### Tests

- Go tests examine `/api/config` and the routes of each mode.
- A Go test compares a JSON file of sample packets with the output of `internal/raster`.
- `packets.test.html` compares the output of `packets.js` with the same JSON file.
- `webble.test.html` runs the print sequence against a fake device.
- All current tests must pass without changes.

### Deployment

- This repo gets a `Dockerfile` and a `Makefile` with a `release` target. The image is `own/labelgui:<git hash>`.
- The container runs `labelgui --bluetooth browser --listen 0.0.0.0 --no-open` on port 8080 as a user that is not root.
- The proxmox repo gets `stacks/labelgui/` and a Caddy route. The proposed host is `labels.gammaray.work`.
- The stack has no volumes, no secrets and no backup paths.

## Order of work

1. Build the browser mode.
2. Print a label from Chrome on the Mac at `http://localhost:8080`. The owner does this test.
3. Do a `host` mode print to make sure that it still works.
4. Add the `Dockerfile` and the `Makefile`.
5. Ask the `proxmox-iac` session to prepare the stack and the route. The owner approves the deployment.

If step 2 fails and we cannot correct it, we stop before the deployment work.

## Risks

- We did not test this printer with Web Bluetooth. Step 2 gives the answer.
- Chrome on Linux can need a browser flag for Web Bluetooth.

## Decisions left to the builder

- The text of messages and the internal structure of `webble.js`.
