# Wraith for agents

Wraith exposes one job with a small vocabulary: inspect the machine, run one
command, or drive a persistent session through stdin, stdout and stderr.

The transport is MCP **streamable HTTP**. There is no legacy SSE endpoint.

## First call

Call `terminal_info` once, before writing commands. It returns:

- `os`, `arch`, `name`, `version`
- `shell`: the default shell, its path and the arguments Wraith uses
- `shells`: the shells actually installed
- `cwd` / workdir, path separator and line ending
- the session limit and buffer size

Use the returned shell to pick syntax. A Windows machine may default to
PowerShell, not `sh`. Do not assume POSIX redirection, `export`, single
quotes or `/` paths on Windows.

## Picking a tool

| You need | Tool |
| --- | --- |
| One command, then the result | `terminal_exec` |
| A REPL, a prompt, a server, or repeated commands in one context | `terminal_open` + `terminal_write` + `terminal_read` |
| To inspect or clean up sessions | `terminal_list` / `terminal_close` |
| To learn the host | `terminal_info` |

Prefer `terminal_exec`. It is one call, it returns the exit code, and there
is no session to forget.

## terminal_exec

```json
{
  "command": "npm test",
  "cwd": "web",
  "shell": "auto",
  "timeout_ms": 120000,
  "max_output_bytes": 200000
}
```

- A non-zero `exit_code` is a normal result, not a tool error. Read
  `stdout` and `stderr` too: a command can succeed with warnings.
- `args` is only valid with `shell: "none"`. With a shell, put the whole
  command line in `command`.
- `env` is an array of `KEY=VALUE` strings. It layers over the server
  environment.
- Output above the budget keeps the head and tail; `stdout_truncated` or
  `stderr_truncated` is true. Ask for a narrower command rather than pulling
  a huge log.
- Binary output is returned as `stdout_base64` / `stderr_base64` with
  `stdout_encoding: "base64"`. Text is UTF-8.

## terminal_open

```json
{ "shell": "auto", "cwd": ".", "env": ["NODE_ENV=development"] }
```

Or start a direct program:

```json
{ "command": "python3", "args": ["-i"] }
```

The response includes `session_id`, `running` and the initial cursors.
Sessions are line-oriented when they are shells: send complete lines.

## terminal_write

```json
{ "session_id": "…", "data": "npm run dev", "newline": true }
```

- `newline: true` adds `\n` only if `data` does not already end with a
  newline. Use it for shell commands.
- `close_stdin: true` sends EOF after writing. It cannot be undone.
- For binary stdin use `data_base64`.
- A blocked write is closed and reported as an error rather than hanging the
  tool call; the session can still be read, but its stdin is spent.

## terminal_read

```json
{
  "session_id": "…",
  "stdout_cursor": 0,
  "stderr_cursor": 0,
  "wait_ms": 5000
}
```

Cursors are absolute byte offsets. **Always pass the returned cursors back** on
the next call; otherwise you replay the whole buffer. The call long-polls up to
`wait_ms` when there is no new output, so do not busy-loop.

The response has:

- `stdout.text` / `stderr.text` (or `.base64` with `.encoding`)
- `stdout.cursor` / `stderr.cursor`: the next offsets
- `stdout.dropped` / `stderr.dropped`: bytes lost to buffer overflow
- `stdout.eof` / `stderr.eof`
- `stdout.timed_out`: no new output before the wait expired
- `running` and `exit_code`

When the process exits, read once more to collect the tail, then call
`terminal_close`. `terminal_close` removes the session, so the final output
is gone afterwards.

## Windows notes

- Default shell order is `pwsh`, Windows PowerShell, `cmd.exe`.
- PowerShell errors often go to stderr but may be formatted as records.
- `cmd.exe` uses `/c` for one-shot commands; Wraith handles that internally.
- Send `\n`, not `\r\n`; both shells accept it through a pipe.
- Paths are case-insensitive; use the path separator from `terminal_info` if
  you are constructing paths in a non-shell language.

## Errors

Tool errors are explicit (`isError`) for things the agent can fix: missing
`session_id`, unknown session, bad base64, both `data` and `data_base64`,
an unknown shell, a missing working directory. A command that ran and failed is
a successful tool call with a non-zero `exit_code`.

If the server is shutting down, in-flight commands are canceled and the tool
reports a shutdown error. Reconnect and start a new session.

## Safety

Wraith runs with the user's permissions. There is no sandbox. Destructive
commands really delete things. Prefer read-only inspection before mutations, and
never assume the working directory from a previous session: read `cwd` from
the session or pass it explicitly.
