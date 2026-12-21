# Changelog

## 0.4.2

- A cache that cannot be saved is reported once on stderr and in the log (the relay keeps working); an unopenable `--log-file` exits 2; the shared temporary-directory cache fallback is removed (no user cache directory: run uncached with a warning, `--check` exits 2).
- Requests for the server are held in an ordered queue owned by the event loop instead of a 64-slot channel whose overflow killed a healthy server: a burst of 63 or more calls during a lazy start, or a server that briefly stops reading stdin, no longer fails every call. A very large backlog pauses reading from the client, like a full pipe.
- The recorded cache is read as untrusted input: entries that are not JSON objects and list keys other than the four known listing methods are dropped and learned again, the verification requests are encoded with `json.Marshal`, and the cache file no longer stores the server's command line. `SECURITY.md` names the cache directory as private.
- The Aiterm section of the README describes the current registration-recognition contract; `go.mod` sets Go 1.27.5 as the minimum (it carries the fix for GO-2026-7038 in encoding/json), and CI and the README build command pin exactly 1.27.5 with `GOTOOLCHAIN=go1.27.5`. The CI actions are pinned to commit SHAs.
- Help (`-help`, `help`, `config -help`, `wrap-entry -help`) prints usage to stdout and exits 0; usage lists `wrap-entry` and `config`.
- `config`, `wrap-entry` and `--check` name the real reason for a rejected invocation and never echo an `--env` value.
- The relay-executable check no longer requires POSIX execute bits on Windows.
- Public documentation scrubbed of internal names; Japanese README, architecture diagram, security, contributing and changelog added; MIT license.

## 0.4.1

- A client that leaves while the handshake or a first-page listing is pending no longer discards it: the server is kept until the answer is recorded (bounded by `-start-timeout`), so the next client is served from the cache.

## 0.4.0

- Adds the pure `wrap-entry --json` transform for callers that own their configuration files.
