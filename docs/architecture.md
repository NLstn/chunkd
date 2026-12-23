# Architecture and MVP boundaries

## Decisions

- One host, Linux first, Minecraft Java Edition only. One local administrator;
  no user-management subsystem or multi-tenant account model.
- One Go daemon owns SQLite and (from M2) supervised Java processes. Each
  Minecraft server gets an isolated directory and validated ports/runtime
  configuration. Containers, remote agents and orchestration are outside v0.1.0.
- All application APIs use `github.com/nlstn/go-odata`, including operations that
  are modeled as OData actions/functions. No parallel REST, GraphQL or WebSocket
  application API. Logs/metrics use bounded OData polling in M3.
- GORM provides persistence using SQLite in WAL mode. A single database
  connection serializes writes; busy waits are bounded. Migrations are embedded,
  numbered SQL files applied once inside a transaction; schema is not inferred
  with AutoMigrate. Add a new migration instead of editing an applied one.
- React + TypeScript + Vite uses a same-origin typed OData client. M1 serves the
  development UI through Vite and proxies OData to Go. M5 embeds the built UI in
  the Linux binary and supplies systemd/release packaging.

## M1 contracts

| OData resource | Method | Authentication | Purpose |
| --- | --- | --- | --- |
| `/odata/GetSession()` | GET | Public | Setup-required and session flags |
| `/odata/Setup` | POST | Host setup token | Create the one local administrator |
| `/odata/Login` | POST | Credentials | Issue a session cookie |
| `/odata/Logout` | POST | Session | Revoke current session |
| `/odata/$metadata` | GET | Session | OData CSDL contract |
| `/odata/Servers` | GET | Session | Server configuration and observed lifecycle state |
| `/odata/Jobs` | GET | Session | Read-only durable job contract |
| `/odata/GetJavaRuntimes()` | GET | Session | Trusted installed Java paths and versions |
| `/odata/GetMinecraftVersions()` | GET | Session | Modern Minecraft release versions |
| `/odata/GetAvailableVersions(Software='paper')` | GET | Session | Verified provider release catalogue and Java requirements |
| `/odata/CreateServer` | POST | Session + explicit EULA consent | Queue verified installation |
| `/odata/Servers(id)/Chunkd.Start` | POST | Session | Launch an owned native process |
| `/odata/Servers(id)/Chunkd.Stop` | POST | Session | Graceful stop with a bounded fallback |
| `/odata/Servers(id)/Chunkd.Restart` | POST | Session | Stop and reap the old process before launch |
| `/odata/Servers(id)/Chunkd.RetryInstall` | POST | Session | Retry a failed installation |

Setup/Login/Logout are go-odata unbound actions. GetSession is an unbound
function. M2 adds server software/version/build, trusted Java path/requirement,
memory/port, explicit EULA consent, artifact checksum and process/error fields.
Jobs include ServerID, Message and CompletedAt. Authentication tables
are private and never registered as OData entities. Generic entity mutation and
batch remain disabled; authenticated metadata and query options come from the
library. Collections default to 100 results; clients request explicit limits.

## Native process model (M2 onward)

The supervisor executes a validated Java binary directly using explicit
argument arrays, never a shell command assembled from user input. It owns
stdin/stdout/stderr, captures bounded ordered logs and serializes lifecycle changes
per server. State transitions and asynchronous Jobs are persisted; client
polling does not own process lifetime. A daemon lock prevents two instances
sharing a data directory from supervising the same servers.

Start/Stop/Restart are OData actions with authorization. Stop first
requests Minecraft's graceful shutdown, then enforces a timeout. Unique ports,
isolated working directories, verified Vanilla/Paper artifacts and explicit EULA
acceptance precede the first-server workflow. Java compatibility is checked
against the selected release before installation and again before each launch.

Install/Start/Stop/Restart return 202 and a persisted Job with Location pointing
to `/odata/Jobs(id)`. A successful Start job means the OS process launched;
State remains Starting until the captured output contains Minecraft's readiness
message. A failed or premature exit records Crashed. Per-server operation gates
reject competing requests with 409; at most four operations execute concurrently.
The UI polls bounded Servers/Jobs collections every 2.5 seconds. The supervisor
captures the latest 64 KiB of combined output per process. The details page polls
incremental logs by offset and sends commands to the selected process's stdin.
For running, owned processes, the details call also sends a Minecraft status
request to the assigned loopback port with a 750 ms deadline and a 128 KiB frame
limit. Only the online count is returned. Status failures leave the count null.

Normal shutdown stops and reaps owned processes. Before launching on Linux,
Chunkd takes an exclusive, nonblocking `flock` on the server directory, persists
its device and inode with `Starting`, then passes the open file description
to Java. Closing the daemon's copy leaves the JVM's lock intact. This covers a
crash between process creation and recording the PID.

On startup, interrupted jobs fail. Starting, Running, Stopping and Unknown
records return to Stopped only if the original directory can be locked again.
Otherwise they remain Unknown. The bound `Chunkd.Recheck` action repeats the
check for one Unknown server. Recovery never signals a stored PID or starts a
process. See [operator recovery](first-server.md#after-a-daemon-crash).

Backup restore must be consistent, confirm intent and protect
live data; file operations must reject traversal and symlink escapes. These
features are design constraints, not claimed as implemented in M1.

## Milestones

| Milestone | Issues | Outcome |
| --- | --- | --- |
| M1 Foundation | C-01–C-05 | Buildable daemon/UI, persistence, OData and local login |
| M2 First Minecraft Server | C-06–C-10 | Native Java supervision and first joinable server |
| M3 Everyday Administration | C-11–C-14 | Console, metrics, properties and multiple servers |
| M4 Files/Backups/Resilience | C-15–C-18 | Safe file access, backup/restore and failure recovery |
| M5 v0.1.0 | C-19–C-20 | Embedded frontend, Linux packaging and verified deployment |

The machine-readable [roadmap](roadmap.json) preserves titles, priorities,
dependencies and acceptance criteria. GitHub issues also have native blocked-by
relationships and linked dependencies in their descriptions.
