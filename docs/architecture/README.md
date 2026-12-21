# mcp-lazy architecture

Canonical function and data-flow map for public main. The pure entry
transformation is described in [registration](config.md). Tables below are the diagram source.

## Functions and ownership

| Responsibility | Entry and implementation | Owned state / public connection |
| --- | --- | --- |
| Dispatch | `main.go:main` | Parses argv; dispatches `config`, `wrap-entry`, `--check`, or stdio relay. `wrap-entry` dispatch precedes relay env parsing. `--log-file` that cannot be opened exits 2 before the server starts. Help (`-help`, `help`, `config -help`, `wrap-entry -help`) and flag diagnostics are shared in `cli_help.go`: help prints usage to stdout with exit 0, a rejected invocation prints its real reason to stderr with exit 2 and never echoes an `--env` value. |
| Registration | [config.md](config.md), `config.go`, `config_json.go`, `config_toml.go`, `wrap_entry.go` | One entry transform in memory, or explicit legacy config transaction. The caller owns files when using `wrap-entry`. |
| MCP routing | `main.go:relay.run/fromClient/fromChild/forward/handshakeDone/pendingLearn/detachClient` | One event loop owns client/child request IDs, startup queues, the server-input FIFO (`outbox`, handed to the writer goroutine by a select arm, so a server that does not read stdin never blocks the loop), initialization and pending listings. No request is dropped for a full queue; while the FIFO plus the startup queue hold 4096 lines or 8 MiB the loop stops reading the client, as a full pipe would, and resumes as the writer drains it. The writer goroutine alone closes the server's stdin: a graceful stop (idle, client left) hands over what fits, closes the channel and lets the writer drain it in order; a stop after failed calls drops the FIFO and closes the pipe. The idle stop waits until the FIFO is empty. Client stdio connects through a direct child to an external MCP server. When the client leaves (stdin EOF or shutdown signal) while the handshake or a plain listing is still pending (`pendingLearn`), the loop stops writing to the client (`detachClient`) and keeps the child until the answer is recorded, the child exits, a second signal arrives, or `-start-timeout` expires; then the child is stopped as usual. |
| Child lifecycle | `main.go:startChild/stopChild/childExited`, `process_unix.go`, `process_other.go` | Child channels and startup/idle timers belong to the relay. Unix uses a process group. EOF/TERM/KILL reaps the child; new requests can start it again. Failed old tool calls are not replayed. |
| Wake predicate | `wake.go:launchWakeProbe/stopWakeProbe` | One external argv probe at a time, inherited env/cwd, bounded deadline, discarded output. Exit 0 wakes; exit 1/error sleeps until a later probe/request. |
| Cache | `main.go:cacheKey/loadCache/saveCache/learn/learnEarly/verifyList` | argv/executable fingerprint identifies private JSON cache; protocol initialization/listings and pre-initialize discovery live in memory. Temp then rename saves it. Missing/invalid cache is relearned; `loadCache` reads the file as untrusted input and drops entries that are not JSON objects and list keys outside the four listing methods, and the file stores no command line. `persistCache` reports the first save failure on stderr and in the log and keeps relaying. With no cache directory (no `--cache-dir` and no user cache directory) the relay runs uncached after one warning and `--check` exits 2; there is no shared temporary-directory fallback. |
| Inspection | `check.go:runCheck` | Starts the server under one deadline, checks discovery/init/list pages, stops child, commits cache, emits JSON report. Failure keeps prior cache. |
| Verification and supply | `*_test.go`, `tools/real-stdio-smoke.mjs`, `tools/stdio-smoke-products.mjs`, README build | Isolated tests build the executable. Product fixtures own isolated server state. The maintainer supplies the source and a fixed binary; deploying and registering it belongs to the registrar or host that embeds it. |

## Data flow and product connections

| From → to | Data and failure boundary |
| --- | --- |
| MCP client → `main` → relay → external server | argv/env and stdin messages. Cache hits answer locally; uncached traffic starts/initializes child and is forwarded. Server responses/notifications return via stdout. Routing failure fails pending requests and stops child. A client that leaves early (probe) still gets its pending handshake/first-page listing recorded in the cache, so the next probe of the same protocol revision starts nothing; replies to the gone client are discarded. Non-cacheable in-flight calls are not waited for. |
| Relay ↔ cache | Recorded protocol answers, only eligible complete first pages. Business effects and UI completion belong to the external server/client. |
| `--check` → child → cache/stdout | Inspected protocol listings and counts; failure goes to stderr/nonzero and reaps child. |
| External predicate → relay | Exit status only; no product-specific predicate storage is read by mcp-lazy. |
| User → legacy `config` → config/metadata/backups | Explicit local transaction, detailed in [registration](config.md). |
| Registrar → public `wrap-entry --json` → registrar | A registrar that owns a client's configuration holds a raw stdio entry and wants it relayed. It supplies the relay path and per-client env, and persists the result through its own atomic writer. stdin/stdout carry the entry; no product-internal files are accessed. Exact caller row: [config.md](config.md). |
| Server product's public registration → registrar | The registrar obtains the direct entry from the server product's public interface, passes it through mcp-lazy, then applies it once. The server product's facts and storage remain its own. |

The registrar owns switchover and comparison with its current registrations. This command
does not change a live CLI file, runtime relay behavior, or the existing legacy
config API. The source/binary release does not imply any production switchover.
