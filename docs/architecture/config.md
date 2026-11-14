# Registration functions and data flow

Canonical detail reached from [the overall map](README.md). Owner: Leona.
The public boundary is argv plus stdin/stdout; client configuration files and
saved metadata belong only to the legacy `config` path.

## Caller contract

Leviathan accepted this diagram scope on 2026-11-14. Molly agreed the caller
in BellTeam PR #1396 head `35c8bc23`, "Transform step (mcp-lazy, Leona)",
before implementation:

| Caller | Input → transform → output | Source / owner |
| --- | --- | --- |
| BellTeam CLI registration, per client | E2 product marked `wrap:'mcp-lazy'` (today Approval Box raw E1 `approval-box` for claude/cursor/codex/grok) → public `wrap-entry --json --relay <BellTeam relay path> --env MCP_LAZY_CACHE_DIR=$HOME/.cache/mcp-lazy/approval-box-<client> --env MCP_LAZY_IDLE_STOP=0` → BellTeam sole writer | BellTeam owns image relay path, seat HOME, client env, and Aiterm >= 0.51.0 gate. Below that version it applies raw E1 without transformation, as today. |

Current caller (Leviathan's verified inventory): bot-7b140b27
`environment/setup.sh` → `integrations/mcp-lazy/reapply-approval-box.sh` →
`config wrap` for `approval-box` on four clients, with those per-client env
values and the Aiterm gate. Retiring that script, its setup lines, and its
`integrations/mcp-lazy/state` belongs to that Bot's owner after Molly's E2
equality receipt. This product does not change those files or that state.

The new command owns only transformation. Rollback is the caller ceasing to
wrap and re-applying the raw E1 entry; it does not call mcp-lazy unwrap or use
legacy metadata. The old config wrap/unwrap API stays available to other users.

## Functions and callers

| Function | Callers → callees | Contract / owned data |
| --- | --- | --- |
| `wrapEntryCommand` | `main` → JSON validation, `wrapEntryChanges`, JSON encoder | Requires `--json`; optional `--relay`, repeated `--env`. Reads exactly one JSON object from stdin; emits one wrapped object plus newline. No file, directory, cache, metadata, lock or backup writes. Does not start the MCP server or parse relay runtime env. |
| `validateStdioEntry` | `serverEntry`, `wrapEntryCommand` | Nonempty command string; non-null URL rejected. Shared `entryArgs`/`entryEnv` validate args and env. |
| `wrapEntryChanges` | `wrapEntryCommand`, `manageRegistrationWithWrite` | Pure command/args/env changes: relay command, original command prepended to args, explicit managed env overrides. No mutation or I/O. |
| `configCommand` | `main` → path/flag validation → `manageRegistration` | Existing wrap/reapply/unwrap/status interface. Validates target client, file, server and executable; selects persistent registration directory. |
| `manageRegistrationWithWrite` | `manageRegistration`, transaction tests → shared validators/transform, `patchConfiguration`, `atomicWriteChecked` | Owns legacy metadata, baseline env, backup and rollback transaction. Reapply recognizes stored relay/prior relay; unwrap preserves later user edits. The new helper replaces only construction of wrapped field values. |
| `patchConfiguration` | Legacy transaction → `patchJSON`/`patchToml` → `decodeConfig` | Minimal field edits; unrelated bytes/comments retained, edited model verified against intended model. Duplicate edited JSON paths and unsupported TOML shapes fail before commit. |
| `atomicWriteChecked` / lock helpers | Legacy transaction | Private temp, sync, recheck file identity/mode/content, rename. Unix per-config flock only covers cooperating mcp-lazy writers; unsupported platforms reject legacy mutation. The pure CLI needs no lock. |

## Pure command flow

1. Caller (BellTeam or another registrar) owns the direct stdio entry and sends
   it to `mcp-lazy wrap-entry --json [--relay PATH] [--env MCP_LAZY_NAME=value]`.
2. Parse flags using existing `envFlags` rules (last repeated override wins).
   Relay defaults to this executable, resolves to an absolute path, and must be
   an existing executable regular file, matching `config wrap`.
3. Decode one JSON object with exact JSON numbers and no trailing document.
   Validate command, args array of strings and env object of strings; reject
   ambiguous duplicate root/env fields. Existing recognizable relay commands
   are rejected (nonzero exit, empty stdout) to prevent wrong-target nesting.
   Self-exit: the next configure supplies the unwrapped E1 entry again.
4. Shared pure helper returns command/args/managed-env field values. Apply to the
   in-memory entry, preserving unknown fields and original env values except
   explicit overrides. Omitted args becomes an explicit argv array. Without
   overrides, omitted/null/empty env retains its original shape.
5. Encode only the resulting entry to stdout. Input/transform/output errors
   return nonzero and generic stderr without entry/env values. The caller keeps
   its current config and can retry with a corrected direct entry. Successful
   conversion creates no registration metadata and has no unwrap/reapply state.
6. BellTeam validates the result and persists through the CLI's public interface
   or its one atomic writer. Configuration persistence and live CLI uptake are
   external completion boundaries.

## Legacy transaction flow (preserved)

`configCommand` → optional mutation flock → read/stat/decode config → exact
server selection and saved registration validation → status report or
wrap/reapply/unwrap plan → patch/verify → dry-run field-name report or private
backup → metadata save → file identity/mode/content recheck → atomic config
rename → unwrap metadata removal → stdout result.

Late conflict/write failure restores/removes prior metadata; private backup is
retained and an error is returned. A later explicit invocation retries after the
other writer finishes. External uncooperative writers can still race: callers
needing one writer use `wrap-entry` and own the entire persistence transaction.

## Affected verification

Public CLI parity with legacy wrap for the supported JSON/TOML entry semantics,
unknown field/number/env preservation, absent args/env, repeat overrides,
malformed/invalid/already-relayed entries, and an isolated HOME/config/cache tree
unchanged by the new command. Existing config tests cover metadata/reapply/
unwrap/rollback paths touched by the shared helper. Relay routing, child/wake,
business delivery and production configuration are outside the changed path.
