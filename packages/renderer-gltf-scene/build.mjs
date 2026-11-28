import { build } from "esbuild";
import { execSync } from "node:child_process";
import { gzipSync } from "node:zlib";
import { readFileSync } from "node:fs";
import { readFile } from "node:fs/promises";
import { fileURLToPath } from "node:url";
import path from "node:path";

const packageRoot = path.dirname(fileURLToPath(import.meta.url));
const pkg = JSON.parse(readFileSync(path.join(packageRoot, "package.json"), "utf8"));

/**
 * Gzip budgets per output file, from package.json's `fhr.bundleBudgetGzipBytes`
 * so the build and the test that enforces it can't drift apart. SPEC-RENDERING's
 * 3 MB is a *ceiling*, not a target: the 3D chunk is lazily loaded but it is
 * still loaded over someone's connection during a review, so it gets a budget
 * with room for one more slice, not for three.js's worth of surprises.
 */
export const BUDGETS = pkg.fhr.bundleBudgetGzipBytes;

// Stamp the bundle with the same short commit SHA the release workflow uses,
// so RendererBundle.build matches the binary + wasm build for one release.
let sha = process.env["BUILD_SHA"];
if (!sha) {
  try {
    sha = execSync("git rev-parse --short HEAD").toString().trim();
  } catch {
    sha = "dev";
  }
}

const common = {
  bundle: true,
  format: "esm",
  platform: "browser",
  target: "es2020",
  define: { __BUILD__: JSON.stringify(sha) },
  minify: true,
  sourcemap: false,
  absWorkingDir: packageRoot,
};

/**
 * `import x from "pkg/file?text"` inlines a file as a string, `?binary` as
 * bytes (src/assets.d.ts types them). Only the decoder chunks use it, for the
 * decoders' JS and wasm.
 */
const assetQuery = {
  name: "asset-query",
  setup(b) {
    b.onResolve({ filter: /\?(text|binary)$/ }, async (args) => {
      const [file, kind] = args.path.split("?");
      const resolved = await b.resolve(file, { resolveDir: args.resolveDir, kind: args.kind });
      if (resolved.errors.length > 0) return { errors: resolved.errors };
      return { path: resolved.path, namespace: `asset-${kind}` };
    });
    b.onLoad({ filter: /.*/, namespace: "asset-text" }, async (args) => ({
      contents: await readFile(args.path, "utf8"),
      loader: "text",
    }));
    b.onLoad({ filter: /.*/, namespace: "asset-binary" }, async (args) => ({
      contents: await readFile(args.path),
      loader: "binary",
    }));
  },
};

/**
 * KTX2Loader imports a zstd decoder (its own inlined wasm, ~18 KB gzip) that
 * only raw, non-Basis KTX2 uses; glTF's KHR_texture_basisu is always Basis,
 * whose transcoder unpacks zstd itself. Every 3D view would pay for it, so the
 * 3D chunk gets a stand-in that refuses, and such a texture is reported like
 * any other that can't be decoded.
 */
const noZstd = {
  name: "no-zstd",
  setup(b) {
    b.onResolve({ filter: /zstddec\.module\.js$/ }, () => ({ path: "zstddec", namespace: "no-zstd" }));
    b.onLoad({ filter: /.*/, namespace: "no-zstd" }, () => ({
      contents:
        "export class ZSTDDecoder { init() { return Promise.reject(new Error(" +
        JSON.stringify("zstd-compressed KTX2 that isn't Basis can't be decoded here") +
        ")); } }",
      loader: "js",
    }));
  },
};

// Lite bundle — the change-tree view, kept tiny. It dynamic-imports the 3D
// chunk (below) at runtime only when the viewer opens the scene.
await build({ ...common, entryPoints: ["src/index.ts"], outfile: "dist/renderer.js" });

// Heavy 3D chunk — inlines three.js. Published alongside the lite bundle as
// renderer-gltf-scene-3d.js; the lite bundle resolves it as a sibling.
await build({ ...common, entryPoints: ["src/chunk-3d.ts"], outfile: "dist/renderer-3d.js", plugins: [noZstd] });

// Decoder chunks (FHR#136) — data only: a decoder's JS and wasm, no three.js.
// Published beside the 3D chunk as renderer-gltf-scene-ktx2.js and
// renderer-gltf-scene-draco.js; the 3D chunk fetches one only for a file that
// needs it (src/decoders.ts).
await build({ ...common, entryPoints: ["src/decoder-ktx2.ts"], outfile: "dist/renderer-ktx2.js", plugins: [assetQuery] });
await build({ ...common, entryPoints: ["src/decoder-draco.ts"], outfile: "dist/renderer-draco.js", plugins: [assetQuery] });

/** Gzipped size of a built file, in bytes — what a host actually ships. */
export function gzipSize(file) {
  return gzipSync(readFileSync(path.join(packageRoot, "dist", file)), { level: 9 }).byteLength;
}

const over = [];
const report = [];
for (const [file, budget] of Object.entries(BUDGETS)) {
  const size = gzipSize(file);
  const percent = Math.round((size / budget) * 100);
  report.push(`  ${file.padEnd(16)} ${fmtKb(size).padStart(9)} gzip  (${percent}% of ${fmtKb(budget)})`);
  if (size > budget) over.push(`${file} is ${fmtKb(size)} gzip, over its ${fmtKb(budget)} budget`);
}

console.log(`built dist/renderer.js, renderer-3d.js, renderer-ktx2.js and renderer-draco.js (build ${sha})`);
console.log(report.join("\n"));

function fmtKb(bytes) {
  return `${(bytes / 1024).toFixed(1)} KB`;
}

if (over.length > 0) {
  console.error(`\nbundle budget exceeded:\n  ${over.join("\n  ")}`);
  // Fail the build, not just the test suite: the release workflow builds the
  // bundle without running vitest.
  process.exitCode = 1;
}
