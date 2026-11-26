<p align="left"><img src="assets/wraith-256.png" alt="Wraith" width="120"></p>

# Wraith

A terminal for AI agents. Gives the ai agent access to the CLI. Can perform stdin ops and read stdout and stderr. MCP streamable HTTP

Separate stdout and stderr, persistent shells, absolute read cursors, and an
optional tray. Windows, macOS and Linux.

## Install

Homebrew (macOS/Linux):

```sh
brew install --cask d3uceY/wraith-homebrew-cask/wraith
```

npm:

```sh
npm install -g @deuce/wraith
```

npm 11.4+ blocks postinstall scripts. Allow it with
`--allow-scripts=@deuce/wraith`, or let the shim download on first run.
Prebuilt binaries: [releases](https://github.com/d3uceY/Wraith/releases).
Build with Go 1.25.5+:

```sh
go build -o wraith .
```

## Run

```sh
wraith serve                    # MCP: http://127.0.0.1:7799/mcp
wraith serve --token "secret"   # require Authorization: Bearer secret
wraith tray                     # serve with a tray icon
wraith run -- go test ./...     # local command, same terminal
wraith info                     # OS, shell, workdir
```

| Flag | Does | Example |
| --- | --- | --- |
| `--listen` | Bind address; default `127.0.0.1:7799`. | `wraith serve --listen 127.0.0.1:9000` |
| `--path` | MCP endpoint path; default `/mcp`. | `wraith serve --path /ghost` |
| `--token` | Require `Authorization: Bearer`; default `$WRAITH_TOKEN`. | `wraith serve --token secret` |
| `--workdir` | Default session directory; default current. | `wraith serve --workdir ~/code/app` |
| `--tray` | Show a tray icon; off for `serve`, on for `tray`. | `wraith serve --tray` |
| `--stateless` | No MCP session IDs; default off. | `wraith serve --stateless` |
| `--allow-remote` | Permit a non-loopback bind without a token; default off (prefer `--token`). | `wraith serve --listen 0.0.0.0:7799 --allow-remote` |
| `--log-level` | `debug`, `info`, `warn` or `error`; default `info`. | `wraith serve --log-level debug` |

Other limits: `--max-sessions`, `--buffer-bytes`, `--exec-timeout`,
`--session-ttl`, `--exited-ttl`. Full list: `wraith serve --help`.

## Connect

Streamable HTTP client config (field names vary):

```json
{
  "mcpServers": {
    "wraith": {
      "type": "streamable-http",
      "url": "http://127.0.0.1:7799/mcp",
      "headers": { "Authorization": "Bearer secret" }
    }
  }
}
```

Omit `headers` when no token is set. Health: `GET /healthz`.

## Tools

| Tool | Does |
| --- | --- |
| `terminal_info` | OS, arch, host, shells, workdir, limits. |
| `terminal_exec` | One command; returns stdout, stderr, exit code. |
| `terminal_open` | Persistent shell or direct process. |
| `terminal_write` | stdin; `newline: true` submits a line. |
| `terminal_read` | Long-poll stdout/stderr; pass the returned cursors back. |
| `terminal_close` | Terminate the session's process tree. |
| `terminal_list` | Live and exited sessions. |

Non-zero exits are results, not tool errors. Read exited sessions before
closing. Shells: `pwsh`/PowerShell/`cmd` on Windows; `$SHELL`, then
bash/zsh/fish/sh elsewhere. stdout/stderr are pipes, not a PTY: full-screen TUI
apps need a non-interactive mode.

## Security

Commands run as the user. There is no sandbox.

- Loopback by default.
- Non-loopback binds require `--token` unless `--allow-remote`.
- `/sse` is a 404. Health and `/` carry no secrets.
- Report vulnerabilities via [SECURITY.md](SECURITY.md).

## Docs

[Agent workflow](docs/for-agents.md) · [Publishing](docs/publishing.md) ·
[Logo source](assets/wraith.aseprite)

## Develop

```sh
go test ./...
go vet ./...
goreleaser check
```

MIT.
