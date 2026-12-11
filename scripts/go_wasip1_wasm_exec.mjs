#!/usr/bin/env -S node --no-warnings=ExperimentalWarning
// `go test -exec` runner for GOOS=wasip1 test binaries, on Node's own WASI
// (no wasmtime or wazero to install). Go passes the .wasm path, then the test
// flags. The binary sees the whole file system at / and starts in the
// current directory, as Go's own go_wasip1_wasm_exec gives it under wasmtime.
//   GOOS=wasip1 GOARCH=wasm go test -exec "$PWD/scripts/go_wasip1_wasm_exec.mjs" ./...
import { readFile } from "node:fs/promises";
import { WASI } from "node:wasi";

const [wasmPath, ...args] = process.argv.slice(2);
const wasi = new WASI({
  version: "preview1",
  args: [wasmPath, ...args],
  env: { ...process.env, PWD: process.cwd() },
  preopens: { "/": "/" },
  returnOnExit: true,
});
const module = await WebAssembly.compile(await readFile(wasmPath));
const instance = await WebAssembly.instantiate(module, wasi.getImportObject());
process.exitCode = wasi.start(instance);
