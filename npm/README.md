# @deuce/wraith

A terminal for AI agents, served over MCP streamable HTTP.

```sh
npm install -g @deuce/wraith
wraith serve
```

The MCP endpoint is `http://127.0.0.1:7799/mcp` by default. Use
`wraith serve --token <token>` if the endpoint is reachable by anything other
than this machine.

## Install scripts

This package downloads the native binary for your platform in a `postinstall`
script. npm 11.4+ blocks install scripts by default, so you may see:

```
npm warn install-scripts   @deuce/wraith@0.1.0 (postinstall: node install.js)
```

Allow it in either of these ways:

```sh
npm install -g --allow-scripts=@deuce/wraith                 # this install only
npm config set allow-scripts=@deuce/wraith --location=user   # all future installs
```

Allowing it is optional: if the script is skipped, `wraith` downloads the
binary on first run instead. Set `WRAITH_SKIP_DOWNLOAD=1` to skip the download
entirely.

## Commands

| Command | What it does |
| --- | --- |
| `wraith serve` | start the MCP server |
| `wraith serve --tray` | start it with a system tray icon |
| `wraith tray` | start it and keep a tray icon |
| `wraith run -- <command>` | run a command locally, with this terminal's stdio |
| `wraith info` | show the OS, shell and workdir |
| `wraith version` | print the build |

Full documentation: <https://github.com/d3uceY/Wraith#readme>
