"use strict";

// Maps Node's platform/arch pair onto the names GoReleaser puts in the
// release archives. Keep in sync with name_template in .goreleaser.yaml:
//
//   wraith_<Os>_<x86_64|arm64>.<zip|tar.gz>

const ARCH = {
  x64: "x86_64",
  arm64: "arm64",
};

const OS = {
  darwin: "Darwin",
  linux: "Linux",
  win32: "Windows",
};

function resolve(platform = process.platform, arch = process.arch) {
  const os = OS[platform];
  const cpu = ARCH[arch];

  if (!os) {
    throw new Error(
      `wraith does not ship a binary for platform "${platform}". ` +
        `Supported: ${Object.keys(OS).join(", ")}.`
    );
  }
  if (!cpu) {
    throw new Error(
      `wraith does not ship a binary for architecture "${arch}". ` +
        `Supported: ${Object.keys(ARCH).join(", ")}.`
    );
  }

  const ext = platform === "win32" ? "zip" : "tar.gz";
  return {
    asset: `wraith_${os}_${cpu}.${ext}`,
    archive: ext,
    binary: platform === "win32" ? "wraith.exe" : "wraith",
  };
}

module.exports = { resolve };
