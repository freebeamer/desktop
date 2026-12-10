# FreeBeamer Desktop

![Desktop banner](assets/social-preview.png)

Experimental ECU calibration editor and live-data viewer built with Go, Wails, Angular, and Plotly.

> [!WARNING]
> Experimental software. Not validated for vehicle use. Do not flash files produced by FreeBeamer.

Wails hosts the Angular calibration workspace and live-data viewer. The UI provides editable tables, line/heatmap/3D views, undo/redo, diff review, and guarded Save As. Live-data sources and vehicle-profile bindings remain experimental.

![Illustrative calibration workspace](docs/assets/freebeamer-workspace.svg)

![Historical mock live-data session, before the FreeBeamer rename](docs/assets/freebeamer-live-data.png)

Install the Go version in `go.mod`, Node.js 24, and Wails v2.15.0. On Linux, install the Wails GTK3/WebKitGTK development prerequisites; `webkit2_41` is for WebKitGTK 4.1. See the [official Wails prerequisites](https://wails.io/docs/gettingstarted/installation).

## Garage sign-in

Open **Garage settings** and sign in with your garage server's address,
username and password. The app reads the server's `/.well-known/freebeamer`
to find its services, signs in at auth and gets a 15-minute garage access
token from accounts, renewed automatically.

- **Session storage:** the session (never the password) is kept in
  `freebeamer/account.json` in your user config directory, readable only by
  you. Sign out ends it.
- **Live data:** when the server has a relay, the live view connects with
  your access token. Creating pairing links needs the `devices.pair` right.
- **Vehicles:** pick the vehicle you're working on. Save As then also stores
  the verified BIN and the workspace's definition file as that vehicle's next
  map iteration, with optional notes. The local file is saved even if storing
  the iteration fails.
- **Transfers:** the Transfers view lists other garages' requests for your
  cars' history and the requests you sent.
  - With `vehicles.transfer.approve`, approve a request and choose what to
    send (profile, map iterations, definition files, live readings), or
    decline it.
  - With `vehicles.transfer`, ask another garage's server for a car's
    history by VIN. Once they approve, create the vehicle from it.
  - Your garage server must have history transfers turned on (see the
    vehicles README).
- **Admin token:** connecting to a relay with its admin token is still
  available under the sign-in form.

`FREEBEAMER_DESKTOP_E2E_SERVER` (with `…_USERNAME`, `…_PASSWORD`, and
optionally `…_BIN` and `…_DEFINITION`) runs
`TestAccountAgainstRealServer` against a running server.

## Development

```sh
npm --prefix frontend ci
npm --prefix frontend run test:ci
npm --prefix frontend run build
go test ./internal/desktop/...
wails build -tags webkit2_41
```

## Related projects

- [Core](https://github.com/freebeamer/core) — Go libraries for ECU calibration formats, binary editing, checksums, vehicle profiles, and telemetry contracts.
- [CLI](https://github.com/freebeamer/cli) — Command-line tools for inspecting calibration files, reviewing binary changes, verifying checksums, and collecting experimental live data.
- [Relay](https://github.com/freebeamer/relay) — Self-hosted Go telemetry relay with authenticated ingestion, SQLite storage, session history, and WebSocket live feeds.
- [Mobile](https://github.com/freebeamer/mobile) — Experimental Flutter companion for read-only MHD/ENET live-data acquisition and upload to a FreeBeamer telemetry relay.

## Contributing and license

See [CONTRIBUTING.md](CONTRIBUTING.md). Source and original artwork are licensed under [MIT](LICENSE). Do not submit proprietary firmware, customer files, secrets, or identifying vehicle data.
