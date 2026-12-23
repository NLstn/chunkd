# Chunkd

Minecraft Java Edition server administration for your own Linux host.

Chunkd uses a Go daemon, SQLite/GORM persistence, and a React + TypeScript + Vite
interface. **Every application API is provided by go-odata**, including admin
setup, login and logout. Minecraft servers run as native managed Java
processes, with no container runtime required.

## Current status

M1–M3: versioned SQLite migrations, one local administrator, authenticated
OData APIs, a React control panel, Java runtime detection, verified Vanilla/Paper
installation and native Java Start/Stop/Restart. Server detail pages provide
CPU/memory/uptime metrics, live player counts, an incremental console with command
input, and common server.properties settings editable while stopped. Each server
has its own game port, working directory and lifecycle controls. Linux crash
recovery checks inherited server locks before allowing another launch. Stopped-world file administration and manual world backups/restores are available on Linux. Linux release binaries include the built web interface. See [the first-server workflow](docs/first-server.md).

There is no user management: no user list, roles, invitations or account screens.

## Install on Linux

See the [deployment guide](docs/deployment.md) for installing a published
release with systemd, setting up HTTPS and performing upgrades.

## Develop locally

Requirements: Go 1.26.12+, Node.js 24 (including npm); `make` for the combined command.
Install Java 21+ on the host to run Minecraft 1.20.5–1.21.11, or Java 25+ for
26.1 onward. Chunkd detects PATH, JAVA_HOME and operator-configured Java paths.
SQLite is embedded using a pure Go GORM driver; no SQLite installation or C
compiler is required for normal builds. Linux is the deployment target.

```sh
make install
make dev
```

Open http://127.0.0.1:5173. Read `data/setup-token` on the host and paste its
contents into the first-run form. Set a username and a 12–72 byte password. Setup
is allowed once; the token file is removed afterward. Only a hash of the password
and of each session token is persisted. Setup tokens rotate on daemon restart.

Alternatively, run the backend and frontend in separate terminals:

```sh
CHUNKD_DEV=true CHUNKD_ORIGIN=http://127.0.0.1:5173 go run ./cmd/chunkd
npm --prefix web run dev
```

On PowerShell, set `$env:CHUNKD_DEV='true'` and
`$env:CHUNKD_ORIGIN='http://127.0.0.1:5173'`, then run
`go run ./cmd/chunkd`. Run `npm --prefix web run dev` in another terminal. Install with
`go mod download` and `npm --prefix web ci`.

Use the exact browser address above: CSRF checks compare Origin exactly and
cookies use the browser's host. Vite proxies `/odata` to `127.0.0.1:8080` without
rewriting Origin. All other application endpoints require a valid session.

## Check and build

```sh
make test
make build
# Linux, with a C compiler for Go's race detector:
go test -race ./...
```

Build outputs are `bin/chunkd` (standalone with embedded web UI) and `web/dist`
(the generated frontend). Run `npm --prefix web run build` before
`CGO_ENABLED=0 go build -tags embedui -trimpath -o bin/chunkd ./cmd/chunkd`
when building manually. Without the `embedui` tag, the binary is API-only for
Vite development. CI runs Go race tests, vet and migration checks, frontend
tests/type-check/build, cross-compiles Linux amd64 and arm64 binaries with CGO
disabled, and exercises the amd64 binary with disposable administrator data.

Pushing a version tag such as `v0.1.0` publishes a GitHub Release only after
all CI jobs pass, with both Linux binaries, install.sh and SHA256SUMS. Tags
with prerelease suffixes publish as prereleases; the host installer selects
stable releases. Ordinary PRs do not publish releases.
CI also installs a JDK and requires an actual JVM test using a locally compiled
fixture JAR. Other tests cover duplicate launches, unexpected exits, forced
stops, runtime validation, checksum failures and authenticated OData provisioning.
Tests do not download or start Minecraft or accept its EULA.

## Configuration

| Variable | Default | Purpose |
| --- | --- | --- |
| `CHUNKD_LISTEN` | `127.0.0.1:8080` | Backend HTTP listener |
| `CHUNKD_DATA_DIR` | `./data` | SQLite, setup token; future server files/backups |
| `CHUNKD_ORIGIN` | `https://localhost` | Exact public browser origin, without trailing slash |
| `CHUNKD_DEV` | `false` | Explicitly allow HTTP cookies for loopback-only development |
| `CHUNKD_JAVA_PATHS` | empty | Additional absolute Java executable paths (OS path-list separator) |

The secure default assumes an HTTPS reverse proxy forwarding all requests
(including the embedded UI and `/odata`) to the loopback daemon. It does not start a TLS listener.
Use `CHUNKD_ORIGIN` matching the proxy's external origin and keep production
`CHUNKD_DEV=false`. See [security](docs/security.md) before exposing the host.

## Project map

```text
cmd/chunkd/                     daemon startup and shutdown
internal/api/                   go-odata registration and single-admin auth
internal/config/                environment configuration and validation
internal/domain/                persisted application contracts
internal/installer/             official metadata, stable Paper builds and verified downloads
internal/javaruntime/           trusted host Java detection and validation
internal/minecraft/             provisioning, durable jobs and lifecycle coordination
internal/supervisor/            owned native Java processes and bounded output capture
internal/storage/migrations/    immutable, versioned SQL migrations
web/src/                       React shell and typed OData client
docs/                          architecture, security and agreed roadmap
```

See [architecture](docs/architecture.md), [security](docs/security.md), and the
[MVP roadmap](docs/roadmap.json). GitHub milestones and issues C-01–C-20 track the
implementation. See [the first-server workflow](docs/first-server.md#verification)
for automated coverage and the manual two-server check.
