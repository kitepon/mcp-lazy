![mcp-lazy: a quiet relay keeps sleeping servers ready to wake on signal](https://raw.githubusercontent.com/kitepon/mcp-lazy/main/.github/og.png)

*This image represents a quiet nocturnal relay watchpost waking only the single workshop called by a signal while neighboring servers stay peacefully dormant.*

# mcp-lazy

[![CI](https://github.com/kitepon/mcp-lazy/actions/workflows/ci.yml/badge.svg)](https://github.com/kitepon/mcp-lazy/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/github/license/kitepon/mcp-lazy)](LICENSE)
![Go 1.27.5](https://img.shields.io/badge/Go-1.27.5-00ADD8)

**English** · [日本語](README.ja.md)

[Quick Start](#build-and-run) · [Modes & Config](#modes-and-safety-defaults) · [Architecture](docs/architecture/README.md) · [Security](SECURITY.md) · [Contributing](CONTRIBUTING.md) · [Changelog](CHANGELOG.md) · [Releases](https://github.com/kitepon/mcp-lazy/releases) · [License](LICENSE)

> **A stdio MCP relay that starts the real server only when it is needed.**
>
> - One small Go binary (about 4 MB), no runtime and no network listener.
> - Recorded `initialize` and listings answer the client from a cache, so unused servers stay asleep.
> - The real server starts on the first `tools/call` (or when a wake predicate says so), in its own process group, and is cleaned up with it.
> - Registration backups and metadata are written with mode 0600.

Built and maintained by [Quo](https://x.com/QLyun35332) at [kitepon.dev](https://kitepon.dev/en).

Version 0.4.2. Linux amd64 is the tested platform; macOS and Windows are
cross-built only (see [Platform limits](#platform-limits)). License: MIT.

Aiterm and Approval Box are other kitepon products that mcp-lazy is deployed with;
the relay itself does not depend on them.

## How it works

```mermaid
flowchart LR
  C["AI CLI (stdio)"] --> R["mcp-lazy relay"]
  R -->|"initialize / tools list"| K[("recorded cache")]
  K -->|"answered locally"| C
  R -->|"first tools/call or wake predicate"| S["real MCP server (own process group)"]
  S <-->|"plain pipe once started"| C
```

## Modes and safety defaults

| Mode | Command | What it does | Safety defaults |
| --- | --- | --- | --- |
| Relay | `mcp-lazy [flags] -- <command> [args...]` | Sits between the client and a stdio server; serves recorded answers; starts the server on demand | No network listener; the server runs in its own process group and is stopped with the relay |
| Check | `mcp-lazy --check <command> [args...]` | Starts the server once, records its listings, prints a JSON report | Never calls a tool; a failed check keeps the previous cache |
| Wrap entry | `mcp-lazy wrap-entry --json` | Converts one stdio registration entry (stdin to stdout) | Writes no files; never echoes `--env` values in errors |
| Config | `mcp-lazy config wrap|reapply|unwrap|status` | Wraps, re-applies or restores one registration in a client config file | Backups and metadata are mode 0600; `--dry-run` reports field names only |

Run `mcp-lazy -help` for the flags of every mode.

## Build and run

Requires Go 1.27.5. TOML configuration editing uses
`github.com/pelletier/go-toml/v2` v2.4.3, pinned in `go.mod` and `go.sum`.
The relay does not require a Go runtime or contact the network at runtime.

For a local build, run `go build -o mcp-lazy .` and check a server with
`./mcp-lazy --check /absolute/path/to/node /absolute/path/to/server.mjs`.
Run `mcp-lazy -help` for the four modes (relay, `--check`, `wrap-entry`, `config`).

To reproduce the distributed Linux amd64 executable, use a clean checkout of
the release commit, Go 1.27.5, and these exact options:

```sh
GOTOOLCHAIN=go1.27.5 CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -buildvcs=false -trimpath -ldflags '-s -w' -o mcp-lazy .
./mcp-lazy /absolute/path/to/node /absolute/path/to/server.mjs
```

The reference SHA-256 of that executable is `f770603984ddc8cdc1cee185195cc3a0e6300ecd27417b3b616e6adc71df5d53` (0.4.2, Go 1.27.5); a change to the source or to the Go version changes it.

Put the relay in the existing MCP registration's `command`, and put the original
command before the original arguments in `args`. Keep the server's registration
name, environment, working directory and other client settings.

```json
{
  "command": "/absolute/path/to/mcp-lazy",
  "args": ["/absolute/path/to/node", "/absolute/path/to/server.mjs"],
  "env": {
    "MCP_LAZY_START_TIMEOUT": "60s",
    "MCP_LAZY_IDLE_STOP": "0",
    "MCP_LAZY_CACHE_DIR": "/absolute/path/to/cache"
  }
}
```

Options and `--` are optional. This allows registrations whose existing doctor
checks the first argument as a file. Environment settings work without adding
relay options to `args`.

## Transform one registration without writing files

Registrars that own their CLI configuration files can convert a direct stdio
entry before saving it:

```sh
printf '%s\n' '{"command":"node","args":["/path/server.mjs"],"env":{"KEEP":"value"}}' |
  mcp-lazy wrap-entry --json --relay /absolute/path/to/mcp-lazy \
    --env MCP_LAZY_CACHE_DIR=/absolute/path/to/cache \
    --env MCP_LAZY_IDLE_STOP=0
```

`wrap-entry --json` reads exactly one JSON entry object from stdin and writes
one JSON entry plus newline to stdout. It puts the relay in `command`, prepends
the original command to `args`, merges explicit `--env MCP_LAZY_NAME=value`
overrides (last repeat wins), and preserves other entry fields, JSON numbers
and environment values. Omitted args becomes an explicit array; without env
overrides the original absent/null/empty env shape is kept. `--relay` defaults
to this executable; the path is resolved to absolute and must name an existing
executable regular file, matching `config wrap`.

It writes no files, cache, locks, registration metadata or backups, and starts
no MCP server. The caller owns persistence and rollback (re-apply the direct
entry). Input must be stdio with a nonempty command, string args and string env
values. Invalid JSON/fields, duplicate root/env keys, URLs and already relayed
commands return nonzero with stderr and no transformed entry. The next call can
use a corrected direct entry; an already relayed entry is never nested.
As with the existing config commands, a command named `mcp-lazy*` is recognized
as a relay. stdout contains the entry's env, so the caller must handle it as
privately as the original registration.

The [function and data-flow maps](docs/architecture/README.md) include the
registrar caller contract. Version 0.4.0 adds this public transform. Version 0.4.1 changes relay runtime
behavior in one way: a client that leaves (stdin EOF or a shutdown signal) while the
handshake or a first-page listing is still pending no longer discards it; the server
is kept until the answer is recorded, bounded by `-start-timeout`, so the next
client of that protocol revision is served from the cache. Version 0.4.2 changes
only the command-line text and exit codes: `-help`, `help`, `config -help` and
`wrap-entry -help` print usage to stdout and exit 0; usage lists `wrap-entry` and
`config`; `config` and `wrap-entry` name the real reason for a rejected invocation
(never echoing an `--env` value); and relay-executable checks no longer require
POSIX execute bits on Windows. The legacy config transaction interface is unchanged.

## Configuration

| Flag | Environment variable | Default |
| --- | --- | --- |
| `--start-timeout` | `MCP_LAZY_START_TIMEOUT` | `60s` |
| `--idle-stop` | `MCP_LAZY_IDLE_STOP` | `0` (keep alive) |
| `--cache-dir` | `MCP_LAZY_CACHE_DIR` | User cache directory + `/mcp-lazy`; with no user cache directory the relay runs without a cache (one warning), and `--check` exits 2 |
| `--log-file` | `MCP_LAZY_LOG_FILE` | No file; a file that cannot be opened exits 2 |
| `--verbose` | `MCP_LAZY_VERBOSE` | `false` |
| `--wake-command` | `MCP_LAZY_WAKE_COMMAND` | Disabled; JSON argv when set |
| `--wake-interval` | `MCP_LAZY_WAKE_INTERVAL` | `5s` |
| `--wake-timeout` | `MCP_LAZY_WAKE_TIMEOUT` | `1s` |

An explicitly supplied flag overrides its environment variable. Invalid
configuration exits with status 2 before starting the server. If the cache
cannot be saved (for example an unwritable directory), the relay keeps working,
reports the first failure on stderr and in the log, and starts the server in every
session until the directory is fixed. mcp-lazy never falls back to a shared
temporary directory for the cache. Startup timeout,
wake interval and wake timeout must be positive. Idle-stop accepts zero or a
positive Go duration (`500ms`, `30s`, `2m`). Boolean values use Go's flag syntax,
including `true` and `false`.

The startup deadline covers initial startup, an unanswered initialization or
pre-initialization request, and internal listing refresh after a cached
initialization is replayed. It does not set a timeout for ordinary tool calls
after startup has completed. On timeout, outstanding requests receive an error,
queued requests are discarded, and the process group is stopped. A subsequent
request can start a fresh server; previous tool calls are never retried
automatically.

On Linux and macOS, the relay creates a process group for the server. EOF,
SIGTERM, SIGINT, SIGHUP, startup failure and an unexpected server exit clean up
that group. Shutdown first closes stdin, then sends SIGTERM after 250ms and
SIGKILL after another 500ms if needed. Failure to reap the direct child within a
further second ends the relay with status 1. Descendants that explicitly detach
into another process group, including independent persistent daemons, are
outside this cleanup boundary. SIGKILL cannot be handled by the relay.

## Check and prepare the cache

The check starts the real server, so its startup work also runs. A stateful
server may register delivery owners, recover jobs or write to its data directory
even though no tool is called. Use an isolated data directory for checks when
startup must not affect live work. For Aiterm, set `AITERM_STATE_BASE` to an
isolated directory. Keep the command, working directory, protocol and any
settings that affect listings compatible with the intended registration.

```sh
mcp-lazy --check /absolute/path/to/node /absolute/path/to/server.mjs
```

The check sends `server/discover` before `initialize`, sends
`notifications/initialized`, retrieves every advertised listing, stops the
server and saves the record. It never calls a tool or runs the wake predicate.
Success prints one JSON report containing `ok`, `version`, `protocolVersion`,
`cachePath`, `beforeRequests` and per-list `count`, `pages` and `cached` values.
Failure prints its reason on stderr and exits with status 1. Configuration errors
exit with status 2. The server's stderr remains connected to stderr.

The entire protocol check shares one startup deadline. A failed check leaves the
previous cache file intact. Multi-page listings are fully counted, but are not
cached as a single page. The first real listing request then reaches the server.

The default check initialization uses protocol `2025-06-18`, empty client
capabilities and client name `mcp-lazy-check`. Supply the client's full, actual
initialization parameters when preparing its cache. For example, the captured
Claude Code 2.1.289 handshake uses:

```sh
export MCP_LAZY_CHECK_INITIALIZE='{"protocolVersion":"2025-11-25","capabilities":{"roots":{"listChanged":true},"elicitation":{"form":{},"url":{}}},"clientInfo":{"name":"claude-code","title":"Claude Code","version":"2.1.289","description":"Anthropic\u0027s agentic coding tool","websiteUrl":"https://claude.com/claude-code"}}'
```

The default discovery parameters use `_meta` with protocol `2026-07-28`, and the
`clientInfo` and `capabilities` from those initialization parameters. To preserve
a captured request's exact field order and raw JSON, supply its method and params
in `MCP_LAZY_CHECK_BEFORE`:

```sh
export MCP_LAZY_CHECK_BEFORE='[{"method":"server/discover","params":{"_meta":{"io.modelcontextprotocol/protocolVersion":"2026-07-28","io.modelcontextprotocol/clientInfo":{"name":"claude-code","title":"Claude Code","version":"2.1.289","description":"Anthropic\u0027s agentic coding tool","websiteUrl":"https://claude.com/claude-code"},"io.modelcontextprotocol/clientCapabilities":{"roots":{"listChanged":true},"elicitation":{"form":{},"url":{}}}}}}]'
mcp-lazy --check /absolute/path/to/node /absolute/path/to/server.mjs
```

Shell-escaped examples use `\u0027` for the apostrophe. For exact byte matching,
load the captured JSON from a file with `MCP_LAZY_CHECK_BEFORE=$(cat before.json)`.
Only the read-only `server/discover` probe is accepted. Set
`MCP_LAZY_CHECK_BEFORE='[]'` to omit it for a server that cannot accept discovery
before initialization.

Successful discovery results are keyed by method and the full raw params hash.
Only an actual `-32601` (Method not found) response also has a fallback key that
omits `clientInfo.version`. This lets an unsupported discovery probe stay lazy
after a CLI version update, while preserving protocol, capabilities, client
identity and every other parameter. The fallback never supplies a successful
result or a different error. A later successful response clears its matching
unsupported fallback. Unknown requests still reach the real server.

If the server negotiates a different initialization revision, the check fails;
rerun with that supported revision. A check that needs interactive client input
fails explicitly. This command checks MCP startup and listings; it does not
verify hooks, approval delivery or a server's other background work.

## Wake a server for background work

Register a small condition-checking program when a server must start to recover
pending work without a tool call. The relay runs it after
`notifications/initialized` and at the configured interval while the server is
asleep. Its exit codes are:

| Exit | Meaning |
| --- | --- |
| 0 | Start the server |
| 1 | Keep sleeping |
| Any other code, launch error or timeout | Log a failure and keep sleeping |

```sh
export MCP_LAZY_WAKE_COMMAND='["/absolute/path/to/needs-recovery","--state-dir","/absolute/path/to/server-state"]'
export MCP_LAZY_WAKE_INTERVAL=5s
export MCP_LAZY_WAKE_TIMEOUT=1s
mcp-lazy /absolute/path/to/node /absolute/path/to/server.mjs
```

The JSON array is executed directly, with the relay's environment and working
directory. Shell expansion is not performed. The predicate receives closed
stdin; stdout and stderr are discarded to keep them out of the MCP stream.
Use the relay log for timeout and exit failures. Only one predicate runs at a
time, and no predicate runs while the server is alive. Normal MCP requests can
start the server while a predicate is running. Each predicate has its own process
group; timeout and relay shutdown kill it and its descendants.

When the condition matches, the relay starts the server, replays the actual
client's initialization and refreshes cached listings. With `idle-stop=0`, it
then stays alive. The wake mechanism requires a completed initialization; it
does not recover work before the client connects. The predicate must be safe to
run repeatedly. Product-specific delivery ownership and recovery remain the
predicate's responsibility; a matching condition alone does not prove delivery.

## Aiterm integration

- **Registration recognition.** `aiterm-setup` keeps a registration whose `command` is an executable whose basename starts with `mcp-lazy` (ignoring case) and whose `args` wrap the direct command and arguments. Relay flags before `--` are allowed. It does not rewrite such a registration back to the direct one. Name the relay binary with that prefix (for example `mcp-lazy`, `mcp-lazy-0.4.2` or `mcp-lazy.exe`); an alias with another name is treated as an ordinary command. Aiterm never creates a relay registration; the registrar does.
- **No process counting.** Since Aiterm 0.70.44, a seat's own work is only what runs under the harness's own command-execution shell. MCP servers and relays are not counted, so the relay's name and parent-child layout do not affect whether a seat can close.
- **Wake predicate.** Aiterm ships a delivery-wake command that answers a relay's `--wake-command` (exit 0 wakes, 1 stays asleep). It does not start child processes.

Since 0.3.0, SIGHUP also stops the server's process group. A surviving, initialized
relay can run a wake predicate; when all relays are gone, an external recovery
mechanism is required. Delivery acceptance must cover both conditions.

## Wrap, reapply and restore a registration

Use an explicit client file, server name and persistent state directory. The
command handles one existing stdio registration at a time. JSON files use
`--client claude` or `cursor`; TOML files use `codex` or `grok`.

```sh
mcp-lazy config wrap --client claude --file /absolute/path/to/config.json \
  --server example --state-dir /absolute/path/to/registration-state \
  --env MCP_LAZY_CACHE_DIR=/absolute/path/to/cache \
  --env MCP_LAZY_IDLE_STOP=0 --dry-run

# Run the same command without --dry-run to apply it.
mcp-lazy config wrap --client claude --file /absolute/path/to/config.json \
  --server example --state-dir /absolute/path/to/registration-state \
  --env MCP_LAZY_CACHE_DIR=/absolute/path/to/cache --env MCP_LAZY_IDLE_STOP=0

# Run after the original product's setup/register has finished.
mcp-lazy config reapply --client claude --file /absolute/path/to/config.json \
  --server example --state-dir /absolute/path/to/registration-state

mcp-lazy config status --client claude --file /absolute/path/to/config.json \
  --server example --state-dir /absolute/path/to/registration-state
mcp-lazy config unwrap --client claude --file /absolute/path/to/config.json \
  --server example --state-dir /absolute/path/to/registration-state
```

If `--state-dir` is omitted, registration metadata and backups go under
`<user config dir>/mcp-lazy/registrations`. The relay path defaults to this executable. Use `--relay /absolute/path/to/new`
to select or upgrade it. Each `--env MCP_LAZY_NAME=value` sets a managed relay
option. Reapply is idempotent and never adds a second wrapper. If setup restored a
direct registration, reapply adopts its latest command and arguments before
wrapping it. Other client settings, including `env_vars`, timeouts, permissions,
working directory and unrelated registrations, are kept. Unwrap restores the
latest direct command and arguments, and restores only environment values that
still match the managed overrides. Later user changes to those values are kept.
Environment values retained by setup are not adopted as original values when
they still match the previous managed overrides. A newly wrapped registration
records whether `env` was present; unwrap removes an empty object/table created
by the relay and preserves one that was originally empty.

Registration metadata written by 0.3.0 remains readable. It did not record the
original presence of `env`, so unwrap conservatively keeps an empty object/table
for that metadata. If 0.3.0 reapply already saved a relay override as its original
value, recover the original value from its pre-wrap backup before wrapping again;
the intended original cannot be inferred from the overwritten metadata.

If an external writer restores an old wrapped configuration after a successful
unwrap deleted its metadata, `config status` reports `wrapped: true`,
`managed: false` and, for a supported shape, `recoverable: true`. A relay is
recognized by its command matching `--relay` (this executable by default), or
by a basename beginning with `mcp-lazy`, ignoring case. This name check is a
recognition convention; it does not verify the executable's contents.

After stopping external writers, explicitly recover the command and arguments:

```sh
mcp-lazy config unwrap --recover --client cursor \
  --file /absolute/path/to/config.json --server example \
  --state-dir /absolute/path/to/registration-state --dry-run
# Inspect changedFields, then repeat without --dry-run.
```

Metadata-free recovery requires the original nonempty command to be first in
`args`, followed by its arguments. A first argument beginning with `-`, a missing
command or another recognizable relay is rejected. Recovery leaves all `env`
values intact because their original values and ownership are unknown. An
explicit `args` array remains, including an empty array: the original presence
of that key is also unknown. The report includes `recovered: true` and
`environmentPreserved: true`. Consult the pre-wrap backup to restore original
environment values. If valid metadata exists, ordinary restoration uses it even
when `--recover` is supplied; invalid metadata is still rejected. Normal wrap
and reapply continue to refuse unmanaged relays instead of nesting wrappers.

`--dry-run` validates the edited document and reports changed field names without
writing files or printing values. Changed configuration files are backed up in
`<state-dir>/backups/`; backups and registration metadata have mode 0600. They may
contain credentials, so keep the state directory private. The edited config
keeps its existing permissions. JSON edits replace only changed values and
insert or remove managed fields. Unedited bytes, key order, whitespace, numeric
spelling and the presence or absence of a trailing newline are preserved.
Duplicate keys in objects along an edited path are rejected. TOML expressions are parsed with
the library; unedited settings and comments remain unchanged. A TOML registration
must use ordinary or dotted table keys; an enclosing inline-table registration
is rejected without writing the configuration. Inline `env` tables are supported.
HTTP registrations and unmanaged nested relays are rejected.

Unwrap restores the decoded settings rather than the original byte representation
of edited fields. JSON argument arrays can become a single line; TOML keys can
be quoted and removed expressions can leave blank lines. Unedited settings and
bytes retain the guarantees above.

Use one state directory for all relay edits to a configuration file. Relay
commands serialize those edits on Linux/macOS. External setup/register commands
do not share that lock. Stop clients and other programs that can write the file
before applying changes; in particular, close Claude sessions before editing
`~/.claude.json`. Run reapply after setup/register has finished.

Immediately before replacing the configuration, the command checks that its
contents, file identity and permissions still match what was read. A detected
change aborts the write, restores registration metadata and retains the backup.
Backups from rejected edits are also retained and can accumulate during repeated
conflicts. There is no automatic pruning; review and remove unneeded backups
after confirming the recovered configuration.
This is an optimistic check, not an atomic compare-and-swap with external writers:
a write between the final check and rename can still be lost. An offline editing
window is required for safe use. This command does not monitor files or restart an
already connected CLI. Reconnect the client to use the new registration.

## Platform limits

- Linux amd64 has been tested. macOS process-group and configuration-lock code is
  provided but has not passed real-machine acceptance. Other platforms are
  untested, only stop the direct process, and do not support config writes.
- Aiterm must use `idle-stop=0`. A server that does background work needs a
  verified wake/recovery predicate before it is deployed behind the relay.
  Approval Box's independent daemon must continue to be started and recovered by
  its existing setup.
- Cached initialization entries are still partitioned by protocol version;
  the file key uses the command and file metadata. Client-dependent or
  environment-dependent listings need separate cache directories until richer
  cache scoping is implemented. A check is only a suitable warmup when its
  initialization and server configuration are compatible with the live client.
- The initialize-free protocol does not yet get lazy cached listings. Recorded
  discovery responses support a client's fallback to the initialize handshake.

## Verification

```sh
go test -v -timeout 90s ./...
go vet ./...
MCP_LAZY_TEST_RACE=1 GORACE=atexit_sleep_ms=0 go test -race -timeout 90s ./...
```

The race command instruments both the test helper and the relay binary exercised
by subprocess tests. Tests cover cached and cold startup, failed-request retry,
blocked stdin, all listings and metadata forwarding; checked discovery and CLI
version changes; SIGHUP cleanup; wake conditions, deadlines and ordinary calls
during a predicate; and JSON/TOML wrapping, repeated application, setup changes,
restoration, backups, exact preservation of unedited JSON bytes, missing/empty
environment restoration, setup-retained overrides and late-write conflict
rejection with registration-state rollback; and explicit recovery after a stale
external write restores a wrapper whose metadata was deleted.

With Node.js and the real server executables available, an optional isolated
protocol smoke test compares discovery, initialization and listings with a
direct connection, then checks first-session lazy startup, wake startup and
SIGHUP cleanup:

```sh
node tools/real-stdio-smoke.mjs /absolute/path/to/mcp-lazy \
  /absolute/path/to/smoke-artifacts /absolute/path/to/approval-box/cli.mjs \
  /absolute/path/to/aiterm-mcp/index.js
```

It uses isolated HOME and Aiterm state, points Approval Box at an unreachable
local endpoint and invokes no tools. It does not test an AI CLI or actual
approval/child-answer delivery.
