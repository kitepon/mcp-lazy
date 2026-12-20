# mcp-lazy architecture

Canonical function and data-flow map for public main, starting from `74d5fb6`.
The bd14 change adds the pure entry transformation described in
[registration](config.md). The held function-map and storage candidates
are not dependencies of this version. Tables below are the diagram source.

## Functions and ownership

| Responsibility | Entry and implementation | Owned state / public connection |
| --- | --- | --- |
| Dispatch | `main.go:main` | Parses argv; dispatches `config`, `wrap-entry`, `--check`, or stdio relay. `wrap-entry` dispatch precedes relay env parsing. |
| Registration | [config.md](config.md), `config.go`, `config_json.go`, `config_toml.go`, `wrap_entry.go` | One entry transform in memory, or explicit legacy config transaction. The caller owns files when using `wrap-entry`. |
| MCP routing | `main.go:relay.run/fromClient/fromChild/forward/handshakeDone/pendingLearn/detachClient` | One event loop owns client/child request IDs, startup queues, initialization and pending listings. Client stdio connects through a direct child to an external MCP server. When the client leaves (stdin EOF or shutdown signal) while the handshake or a plain listing is still pending (`pendingLearn`), the loop stops writing to the client (`detachClient`) and keeps the child until the answer is recorded, the child exits, a second signal arrives, or `-start-timeout` expires; then the child is stopped as usual. |
| Child lifecycle | `main.go:startChild/stopChild/childExited`, `process_unix.go`, `process_other.go` | Child channels and startup/idle timers belong to the relay. Unix uses a process group. EOF/TERM/KILL reaps the child; new requests can start it again. Failed old tool calls are not replayed. |
| Wake predicate | `wake.go:launchWakeProbe/stopWakeProbe` | One external argv probe at a time, inherited env/cwd, bounded deadline, discarded output. Exit 0 wakes; exit 1/error sleeps until a later probe/request. |
| Cache | `main.go:cacheKey/loadCache/saveCache/learn/learnEarly/verifyList` | argv/executable fingerprint identifies private JSON cache; protocol initialization/listings and pre-initialize discovery live in memory. Temp then rename saves it. Missing/invalid cache is relearned. |
| Inspection | `check.go:runCheck` | Starts the server under one deadline, checks discovery/init/list pages, stops child, commits cache, emits JSON report. Failure keeps prior cache. |
| Verification and supply | `*_test.go`, `tools/real-stdio-smoke.mjs`, `tools/stdio-smoke-products.mjs`, README build | Isolated tests build the executable. Product fixtures own isolated server state. Maintainer supplies source and fixed binary; BellTeam integration/production belongs to Trony, distribution acceptance to Centi. |

## Data flow and product connections

| From → to | Data and failure boundary |
| --- | --- |
| MCP client → `main` → relay → external server | argv/env and stdin messages. Cache hits answer locally; uncached traffic starts/initializes child and is forwarded. Server responses/notifications return via stdout. Routing failure fails pending requests and stops child. A client that leaves early (probe) still gets its pending handshake/first-page listing recorded in the cache, so the next probe of the same protocol revision starts nothing; replies to the gone client are discarded. Non-cacheable in-flight calls are not waited for. |
| Relay ↔ cache | Recorded protocol answers, only eligible complete first pages. Business effects and UI completion belong to the external server/client. |
| `--check` → child → cache/stdout | Inspected protocol listings and counts; failure goes to stderr/nonzero and reaps child. |
| External predicate → relay | Exit status only; no product-specific predicate storage is read by mcp-lazy. |
| User → legacy `config` → config/metadata/backups | Explicit local transaction, detailed in [registration](config.md). |
| BellTeam registration → public `wrap-entry --json` → BellTeam registration | E2 `wrap:'mcp-lazy'` selects a raw E1 stdio entry (today approval-box for four clients). BellTeam supplies its image relay path and per-client env, owns the Aiterm >= 0.51.0 gate, and persists the result through CLI APIs or its single atomic writer. stdin/stdout carry the entry; no product-internal files are accessed. Exact caller row: [config.md](config.md). |
| Approval Box public registration → BellTeam registration | BellTeam obtains the direct entry from Approval Box's public interface, passes it through mcp-lazy, then applies it once. Approval Box facts and storage remain Approval Box-owned. |

The surrounding BellTeam design is in BellTeam PR #1396,
`docs/architecture/modules/runtime/cli-registration.md`, "One writer per CLI file";
the transformation row was agreed at head `35c8bc23` before code. BellTeam owns
switchover and comparison with current registrations. This command
does not change a live CLI file, runtime relay behavior, or the existing legacy
config API. The source/binary release does not imply production switchover.
