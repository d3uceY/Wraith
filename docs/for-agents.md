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
- the session, job, file-size and read-time limits

Use the returned shell to pick syntax. A Windows machine may default to
PowerShell, not `sh`. Do not assume POSIX redirection, `export`, single
quotes or `/` paths on Windows.

## Picking a tool

| You need | Tool |
| --- | --- |
| One command or script, then the result | `terminal_exec` |
| A long command that must not block | `job_start` + `job_status` / `job_cancel` |
| To move a file between hosts | `file_read` / `file_write` |
| A REPL, a prompt, a server, or repeated commands in one context | `terminal_open` + `terminal_write` + `terminal_read` |
| To inspect or clean up sessions and jobs | `terminal_list` / `terminal_close` |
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

### Plain text and large output

`format: "text"` returns only the command's output, with no JSON wrapper:

```json
{ "command": "agent-desktop skills get desktop", "format": "text" }
```

A successful command returns stdout verbatim. Wraith appends
`--- stderr ---`, `--- exit 1 ---` or `--- waiting for input ---`
only when there is something to report. Use `format: "json"` when you need
the exit code and separate fields.

`output_file` streams the complete output to the host, unaffected by
`max_output_bytes`:

```json
{ "command": "& ./scrape.ps1", "output_file": "C:/Users/me/rows.json" }
```

The result then reports `stdout_file` and `stdout_file_bytes` instead of
inline output. Read it back with `file_read`.

`echo_command: false` drops the command echo from a JSON result. Text
format never echoes the command.

### Scripts without a quoting layer

Pass multi-line PowerShell, cmd, or POSIX shell as `script`; Wraith writes
it to a temporary file and runs it with the chosen shell:

```json
{
  "shell": "powershell",
  "script": "$rows = Get-Content rows.json | ConvertFrom-Json\nforeach ($r in $rows) { $r.id }"
}
```

No quoting, `$` expansion or here-string rewriting happens on the way in.
`script` and `command` are mutually exclusive, and `shell: "none"` is
rejected.

### Waiting for input

If the newest output looks like a prompt (`Password:`, `[y/n]`,
`Enter a value:`, `Press any key`) and nothing new arrives for
`input_idle_ms` (default 3000), Wraith stops the process tree and returns
`waiting_for_input: true` with the `prompt` line. Ask the user
instead of waiting out `timeout_ms`. Set `input_idle_ms: 0` to
disable detection.

## Moving files

`file_read` returns up to `max_bytes` (default 512 KiB, max 4 MiB) and
tells you how to continue:

```json
{ "path": "C:/Users/me/rows.json", "offset": 0, "max_bytes": 262144 }
```

- `encoding: "auto"` returns `text` for valid UTF-8 without NULs and
  `base64` otherwise. Force either with `"text"` or `"base64"`.
- Pass `next_offset` as `offset` to continue; `eof` marks the end.
  Text paging never splits a character.
- The text content of the result is the file bytes (or its base64), so you
  can write it elsewhere without unwrapping JSON.
- If your client spills large results to a file, keep `max_bytes` below its
  limit (for example 16384) and page with `next_offset`.

`file_write` accepts `content` or `content_base64`. It creates parent
directories by default (`create_dirs: false` to refuse), truncates unless
`append: true`, and returns `bytes_written` and the final `size`.

## Background jobs

`job_start` returns immediately with a job id:

```json
{
  "command": "& ./scrape.ps1",
  "shell": "powershell",
  "timeout_ms": 3600000
}
```

Poll with `job_status`:

```json
{ "job_id": "…", "tail_lines": 20, "wait_ms": 0 }
```

- `running` and `exit_code` report the state.
- `stdout_tail` / `stderr_tail` are the last `tail_lines` lines.
- `wait_ms` blocks until the job exits or the wait expires.
- `waiting_for_input` and `prompt` work like `terminal_exec`.
- A job id is also a `session_id`: `terminal_read` returns full output with
  cursors, `terminal_write` sends stdin (useful to answer a detected prompt),
  and `terminal_close` removes it.

`job_cancel` stops the process tree but keeps the job readable so you can
collect its final output. Finished jobs are forgotten after the exited TTL.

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
`session_id`/`job_id`, unknown session or job, bad base64, both input forms,
an unknown shell, a missing working directory, a missing file, a directory
where a file was expected, and `format: "text"` on binary data. A command that
ran and failed is a successful tool call with a non-zero `exit_code`.

If the server is shutting down, in-flight commands are canceled and the tool
reports a shutdown error. Reconnect and start a new session.

## Safety

Wraith runs with the user's permissions. There is no sandbox. Destructive
commands really delete things, and `file_write` overwrites by default. Prefer
read-only inspection before mutations, and never assume the working directory
from a previous session: read `cwd` from the session or pass it explicitly.
