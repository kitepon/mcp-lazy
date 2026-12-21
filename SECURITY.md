# Security policy

## Reporting a vulnerability

Please report suspected vulnerabilities privately to **contact@kitepon.dev**. Do not open a public issue for them. Include the version (`mcp-lazy -version`), your platform, and steps to reproduce. We aim to acknowledge a report within a few days.

## Supported versions

Only the latest released version is supported. Fixes land on `main` and ship in the next release.

## Privacy boundary

- mcp-lazy opens no network listener. It talks to its client over stdio and starts the server you name.
- `config wrap` and `config reapply` write registration metadata and backups with mode 0600 under the state directory (default: `<user config dir>/mcp-lazy/registrations`). They can contain the server command, arguments and environment values of the registration they back up; keep that directory private.
- `wrap-entry --json` writes no files. Its output contains the entry's environment values, so handle it as privately as the original registration. Error messages never echo an `--env` value.
- The recorded cache holds protocol answers (initialize results and listings), not tool inputs, tool outputs or the server's command line. The relay creates its directory with mode 0700 and its files with 0600; keep the cache directory private (do not point `--cache-dir` at a shared place), because the relay replays what it finds there to the client. A file that is not in the format the relay writes is ignored and learned again.
