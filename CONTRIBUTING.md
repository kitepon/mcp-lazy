# Contributing

Thanks for helping. mcp-lazy is a small tool; changes should stay small and keep its behavior easy to explain.

## Setup

- Go 1.27.1. `go.mod` sets it as the minimum (`toolchain go1.27.1`); CI and the release build pin it exactly with `GOTOOLCHAIN=go1.27.1`, so use the same setting to reproduce them.
- `go build -o mcp-lazy .` builds the relay.

## Before you open a pull request

- Run `go vet ./...` and `MCP_LAZY_TEST_RACE=1 go test -race ./...`. CI runs the same checks on every pull request and on pushes to `main`.
- Add or update a test for any behavior you change. Tests build the real executable and use isolated temporary directories.
- If you change a command-line behavior, a public contract or a data flow, update `README.md`, `README.ja.md` and `docs/architecture/` in the same pull request.

## Scope

- One change per pull request, with the reason stated in the description.
- Keep the relay free of network listeners and of product-specific logic; adapters belong to the caller.
- Report security problems privately as described in [SECURITY.md](SECURITY.md).
