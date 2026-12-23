#!/usr/bin/env node
"use strict";

// Runs the mako binary from the platform package npm installed next to this one.
const { spawn } = require("node:child_process");
const { constants } = require("node:os");

const { name, optionalDependencies } = require("../package.json");

function fail(message) {
  process.stderr.write(`${JSON.stringify({ error: message })}\n`);
  process.exit(1);
}

const platform = `${process.platform}-${process.arch}`;
const pkg = `${name}-${platform}`;
if (!Object.hasOwn(optionalDependencies, pkg)) {
  fail(`mako has no build for ${platform}`);
}

let binary;
try {
  binary = require.resolve(`${pkg}/bin/${process.platform === "win32" ? "mako.exe" : "mako"}`);
} catch {
  fail(`${pkg} is missing. Reinstall without --omit=optional: npm install -g ${name}`);
}

const child = spawn(binary, process.argv.slice(2), { stdio: "inherit" });
// Ctrl-C already reaches the binary. Staying alive lets it say how to pick a job up again.
process.on("SIGINT", () => {});
process.on("SIGTERM", () => child.kill("SIGTERM"));
child.on("error", (err) => fail(`mako couldn't start: ${err.message}`));
child.on("exit", (code, signal) => process.exit(code ?? 128 + constants.signals[signal]));
