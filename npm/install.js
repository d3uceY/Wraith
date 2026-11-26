"use strict";

// Downloads the wraith binary for this machine from the matching GitHub
// release and unpacks it into vendor/<platform>-<arch>/.
//
// Runs as the package's postinstall. It is deliberately tolerant: a failed
// download must not break `npm install`, because bin/wraith.js retries on the
// first run.

const fs = require("node:fs");
const path = require("node:path");
const https = require("node:https");
const zlib = require("node:zlib");
const { execFileSync } = require("node:child_process");
const { resolve } = require("./lib/platform");

const pkg = require("./package.json");
const VENDOR = path.join(__dirname, "vendor");
const REPO = "d3uceY/Wraith";

function tag() {
  // package.json 0.1.0 -> v0.1.0. The release workflow stamps this.
  return `v${pkg.version}`;
}

function url(asset) {
  return `https://github.com/${REPO}/releases/download/${tag()}/${asset}`;
}

function get(href, redirects = 5) {
  return new Promise((resolveP, rejectP) => {
    https
      .get(href, { headers: { "user-agent": "wraith-npm-install" } }, (res) => {
        if (
          res.statusCode >= 300 &&
          res.statusCode < 400 &&
          res.headers.location &&
          redirects > 0
        ) {
          res.resume();
          resolveP(get(res.headers.location, redirects - 1));
          return;
        }
        if (res.statusCode !== 200) {
          res.resume();
          rejectP(new Error(`${href} returned HTTP ${res.statusCode}`));
          return;
        }
        const chunks = [];
        res.on("data", (c) => chunks.push(c));
        res.on("end", () => resolveP(Buffer.concat(chunks)));
        res.on("error", rejectP);
      })
      .on("error", rejectP);
  });
}

// unpack writes the executable from a tar.gz or zip buffer. It shells out to
// tar, which ships with Windows 10+ and every Linux/macOS, rather than pulling
// in an archive dependency.
function unpack(buf, archive, dest) {
  fs.rmSync(dest, { recursive: true, force: true });
  fs.mkdirSync(dest, { recursive: true });

  const tmp = path.join(VENDOR, `.download.${archive}`);
  fs.mkdirSync(VENDOR, { recursive: true });
  fs.writeFileSync(tmp, archive === "zip" ? buf : zlib.gunzipSync(buf));

  try {
    execFileSync("tar", ["-xf", tmp, "-C", dest], { stdio: "ignore" });
  } finally {
    fs.rmSync(tmp, { force: true });
  }
}

async function install() {
  if (process.env.WRAITH_SKIP_DOWNLOAD === "1") {
    console.log("wraith: skipping binary download (WRAITH_SKIP_DOWNLOAD=1)");
    return;
  }

  const target = resolve();
  const dest = path.join(VENDOR, `${process.platform}-${process.arch}`);
  const binary = path.join(dest, target.binary);

  if (fs.existsSync(binary)) return;

  console.log(`wraith: downloading ${target.asset}`);
  const buf = await get(url(target.asset));
  unpack(buf, target.archive, dest);

  if (!fs.existsSync(binary)) {
    throw new Error(`archive ${target.asset} did not contain ${target.binary}`);
  }
  if (process.platform !== "win32") fs.chmodSync(binary, 0o755);
}

module.exports = install;

if (require.main === module) {
  install().catch((err) => {
    console.warn(`wraith: binary download failed: ${err.message}`);
    console.warn("wraith: run \"wraith\" once installed to retry the download.");
  });
}
