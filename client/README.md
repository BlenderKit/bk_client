# Blendkit-Client

This is a Client for Blendkit (previously daemon).
It's a local server that listens for requests from Blendkit add-ons and processes them.
Written in Go.

## Editing stored settings

Choose **Open Client Status** from the system tray menu. **Overview** shows
the running Client's version, server, connectivity summary and connected apps.
Use the sidebar to open a focused panel:

- **Connected apps**: live connections and disconnect actions.
- **Network**: host checks and connection diagnostics.
- **Client settings**: shared server and usage-data settings.
- **App settings**: saved preferences, including apps that are offline.
- **Executables**: registered paths and default arguments.
- **Advanced**: full Client information and global variables.

On narrow screens the sidebar becomes a horizontally scrollable tab bar.
Arrow keys and Home/End navigate the tabs. Panel URLs can be bookmarked
(for example, `/#app-settings`). Switching panels preserves unsaved edits;
sidebar badges show which panels have changes.

Each setting has its own **Save** and **Reset** buttons. **Reload settings**
fetches changes made by apps and asks before discarding unsaved edits. Saved
changes persist across Client restarts and are included in connected apps'
next settings sync. Failed disk writes are reported as errors and do not
publish a new settings revision.

App/global variables retain their existing string storage format. Recognizable
JSON booleans use checkboxes; JSON numbers, arrays, objects and null are validated
without changing their outer type or reserializing their contents. Other values
remain plain text. The Client has no app-specific schema, so it cannot validate
enum choices, numeric ranges or nested JSON field types. Executable names and
versions remain fixed; arguments must be a JSON array of strings.

Server changes apply immediately to new Client API requests and are broadcast
on every app report. Compatible add-ons update their API and browser URLs on
their next settings sync. Trailing slashes are normalized; requests already in
flight keep their existing destination. The saved server also applies after a
Client restart. Scheduled network checks use the current server.
Startup/network options (proxy, TLS, port and auto-shutdown) are not part of
this editor.

## Network connectivity status

The Client status page shows background checks of the configured API server,
thumbnail host, download mirrors, and optional legacy website and Gravatar
hosts. Checks run at startup and hourly, using the Client's proxy and TLS
settings. Failed checks are retried once before being reported. The tray warns
only when the API or thumbnail check fails twice, or every download mirror
fails twice; it clears the warning after a successful later check.

The download hosts can require signed URLs, so their checks establish HTTP
reachability only, not whether an asset can be downloaded. A response such as
403 can be expected at a host's root. The server provides actual download URLs
and may not offer every mirror, including the conditional CloudFront fallback.
The Client cannot verify connectivity from a plugin's separate network stack.

## Remote download fallback

Signed download metadata accepts an ordered `filePaths: [{"url": "..."}]`
list and the legacy `filePath` string. The Client deduplicates candidates and
retains the legacy URL as a final candidate if it is not already in the list.

Client-owned asset downloads (including Blender, browser-triggered software
downloads, and `.prxc` files) try the candidates sequentially. Connection and
read failures, HTTP 403/404/408, and server errors advance to the next source.
Cancellation, local filesystem failures, and HTTP 429 stop the operation.
Transfers have a 30-second stalled-response timeout in addition to the configured
HTTP client timeout. Partial files are cleaned up; only completed files are
renamed into the destination. Retries restart from zero.

The URL-only `/wrappers/get_download_url` endpoint keeps its existing response
shape. It checks candidates with HEAD, falling back to a one-byte range GET for
HTTP 403/405/501, and returns one reachable URL. Each probe has a five-second
timeout and does not read the asset body. Reachability is not a guarantee that a
later full download will succeed. The filename remains based on the first
candidate, independent of which mirror succeeds.

API authentication is used only for metadata requests, not CDN transfers or
probes. Source errors identify candidate numbers without exposing signed URLs.
Thumbnail format fallback remains separate.

## How is it run
The Client is built for Windows, MacOS and Linux for both x86_64 and arm64.
Blendkit-Client binaries are shipped in the blenderkit.zip file, in /client directory where normally in the repo Client's source code is placed.
On add-on start, the Client binary is copied into global_dir/client/bin/vX.Y.Z directory, and started.

### Client start
Client can be started from the add-on automatically, but it can be also started manually.
When Client is started from the add-on, the add-on automatically fills some flags:
- `--version` informing about the version of the add-on which starts Client
- `--software` in which software starting add-on runs - for now it is just Blender
- `--pid` the process number of the software whose add-on starts the Client

For manual start these flags are empty (if the user does not specify those from CLI).
In the future Client could behave differently when started manually - e.g. does not shutdown automatically after a while.

## API documentation

The Client exposes a local HTTP API. It is documented from a single source of truth — the
route registry in [`internal/apispec`](internal/apispec/apispec.go) — and rendered into two files:

- [`docs/openapi.json`](docs/openapi.json) — OpenAPI 3.1 spec. Import it into Postman/Insomnia,
  render it with Swagger UI / Redoc, or generate client SDKs in any language.
- [`docs/API.md`](docs/API.md) — human-readable reference for quick viewing on Git.

### Regenerating the docs

Run from the `client/` directory:

```sh
go generate ./...
```

This runs `cmd/apidocgen`, which reads the registry and the `VERSION` file and rewrites both
files in `docs/`.

### How it stays in sync

The drift test `TestAPISpecMatchesRoutes` (in `apidoc_test.go`) parses the `mux.HandleFunc`
registrations in `main.go` and fails if any route is missing from the registry, has a mismatched
handler, or a mismatched versioned alias — and vice versa. So `go test ./...` guarantees the
published docs always match the real routes.

When you add, remove or rename an endpoint:

1. Update the `mux.HandleFunc(...)` registration in `main.go` as usual.
2. Add/update the matching `Route` entry in `internal/apispec/apispec.go`.
3. Run `go generate ./...` and commit the updated `docs/`.

CI ([`.github/workflows/api-docs.yml`](../.github/workflows/api-docs.yml)) regenerates the docs and
fails the build if the committed files are stale, then runs `go vet` and the test suite.

> Note: request bodies are documented by their Go struct name (e.g. `GetReportData`). Full JSON
> schemas are not yet generated because those structs live in `package main`; a future,
> non-frozen change can move the shared request structs into a package so schemas can be emitted
> automatically.

### Developer dashboard (`/dev`)

The Client serves a self-contained developer dashboard at the `/dev` endpoint. It's an
HTML page with buttons to call the Client's endpoints and view their raw responses,
useful for manual testing.

Because the page is served by the Client itself, all requests it makes are same-origin,
so endpoints that don't emit CORS headers (like the settings endpoints) work directly
from the browser.

To use it, start the Client and open the dashboard in a browser at the Client's port, e.g.:

```
http://localhost:<port>/dev
```

For example, to build and run the Client manually and open the dashboard:

```sh
go build -o bkclient .
./bkclient --port 63998
# then open http://localhost:63998/dev
```
