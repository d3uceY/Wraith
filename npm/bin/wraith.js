#!/usr/bin/env node
"use strict";

// The npm entry point. npm cannot publish a native executable, so the Go binary
// is downloaded beside this shim by install.js and spawned here. If the
// postinstall was skipped (npm 11.4+ blocks install scripts by default), this
// retries the download before giving up.

const fs = require("node:fs");
const path = require("node:path");
const { spawn } = require("node:child_process");
const { resolve } = require("../lib/platform");

function binPath() {
  const target = resolve();
  return path.join(__dirname, "..", "vendor", `${process.platform}-${process.arch}`, target.binary);
}

async function ensureBinary() {
  const binary = binPath();
  if (fs.existsSync(binary)) return binary;

  process.stderr.write("wraith: binary missing, downloading...\n");
  try {
    await require("../install.js")();
  } catch (err) {
    process.stderr.write(`wraith: download failed: ${err.message}\n`);
  }
  return fs.existsSync(binary) ? binary : null;
}

async function main() {
  const binary = await ensureBinary();
  if (!binary) {
    process.stderr.write(
      "wraith: could not install the binary.\n" +
        "wraith: download one manually from https://github.com/d3uceY/Wraith/releases\n"
    );
    process.exit(1);
  }

  const child = spawn(binary, process.argv.slice(2), { stdio: "inherit" });

  child.on("error", (err) => {
    process.stderr.write(`wraith: ${err.message}\n`);
    process.exit(1);
  });

  child.on("exit", (code, signal) => {
    if (signal) process.kill(process.pid, signal);
    else process.exit(code ?? 1);
  });
}

main().catch((err) => {
  process.stderr.write(`wraith: ${err.message}\n`);
  process.exit(1);
});
