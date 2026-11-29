// The on-demand decoders (FHR#136): KTX2/Basis textures and Draco geometry, the
// two compressions browser-ready game assets ship with.
//
// Two halves, split by weight. The loaders' own code is small and lives here,
// sharing this chunk's three.js (a second copy of three in another chunk would
// make its textures foreign objects to this chunk's renderer). The heavy half,
// each decoder's JS and wasm, is a sibling chunk holding nothing but that data
// (decoder-ktx2.ts, decoder-draco.ts): a file that needs neither never
// downloads either. The host already serves a renderer's sibling chunks; that
// is how this chunk arrives.
//
// Both decoders run in workers built from blob: URLs and compile WebAssembly
// there, and KTX2's Basis transcoder also builds functions with the Function
// constructor. A page's security policy can refuse any of the three, and three's
// loaders don't fail when it does: the worker never answers, and the model
// never finishes loading. So before fetching a decoder, a throwaway worker does
// the same three things (probeDecoderWorker). If the page refuses one, the
// loader is refused here, and model-load.ts falls back with a banner.
//
// Only gltf-scene's own 3D chunk carries this module (chunk-3d.ts registers it
// with index-3d.ts): the other 3D formats draw their handlers' plain GLB
// previews, which never need either decoder.

import { LoadingManager, type WebGLRenderer } from "three";
import { KTX2Loader } from "three/examples/jsm/loaders/KTX2Loader.js";
import { DRACOLoader } from "three/examples/jsm/loaders/DRACOLoader.js";

/** What a decoder chunk exports: the decoder's JS, run in a worker, and its wasm. */
export type DecoderPayload = { js: string; wasm: Uint8Array };

/** The sibling chunks, as the release names them beside renderer-gltf-scene-3d.js. */
export const KTX2_CHUNK = "renderer-gltf-scene-ktx2.js";
export const DRACO_CHUNK = "renderer-gltf-scene-draco.js";

/** A sibling of the chunk at `own`: same directory (and build), another file. */
export function siblingUrl(own: string, name: string): string {
  return own.replace(/[^/]*(?:\?.*)?$/, name);
}

async function loadPayload(name: string): Promise<DecoderPayload> {
  let mod: { default?: DecoderPayload };
  try {
    // Built as a string so esbuild leaves it a runtime import, as scene-renderer.ts does.
    mod = (await import(/* @vite-ignore */ siblingUrl(import.meta.url, name))) as { default?: DecoderPayload };
  } catch (err) {
    // The browser's own message is a URL and a stack; the banner says it plainly
    // and the console keeps the detail.
    console.warn(`FHR: couldn't load ${name}`, err);
    throw new Error("the decoder couldn't be downloaded");
  }
  const payload = mod.default;
  if (!payload || typeof payload.js !== "string" || !(payload.wasm instanceof Uint8Array)) {
    throw new Error(`${name} isn't a decoder chunk`);
  }
  return payload;
}

const blobUrl = (data: string | Uint8Array, type: string): string =>
  URL.createObjectURL(new Blob([data as BlobPart], { type }));

/** Starts a worker from a URL: the page's own Worker, or a test's stand-in. */
export type WorkerFactory = (url: string) => Pick<Worker, "onmessage" | "onerror" | "terminate">;

/** What a probe that ran to the end answers. Any other answer names the step refused. */
const PROBE_OK = "ok";

/** Long enough for a busy page to start a worker; a refused one fails at once. */
export const PROBE_TIMEOUT_MS = 10_000;

export const POLICY_REFUSED = "this page's security policy blocks the decoder";
export const PROBE_SILENT = "the decoder didn't start";

/**
 * The code a probe worker runs: what a decoder's worker does before decoding.
 * It builds a function, when the decoder will (`evalFunctions`, Basis), then
 * compiles the smallest WebAssembly module there is. It answers PROBE_OK, or
 * the step the page refused.
 */
export function probeSource(evalFunctions: boolean): string {
  return [
    'let step = "eval";',
    "try {",
    evalFunctions ? '  new Function("return 0")();' : "",
    '  step = "wasm";',
    "  WebAssembly.compile(new Uint8Array([0, 97, 115, 109, 1, 0, 0, 0])).then(",
    `    () => postMessage(${JSON.stringify(PROBE_OK)}),`,
    '    () => postMessage("wasm"),',
    "  );",
    "} catch {",
    "  postMessage(step);",
    "}",
  ].join("\n");
}

/**
 * Resolves if this page lets a decoder's worker run (see the top of this
 * file), and rejects, with what the banner should say, if it doesn't. It
 * rejects when the worker can't be built, errors, or refuses a step, and when
 * it never answers.
 */
export function probeDecoderWorker(
  evalFunctions: boolean,
  makeWorker: WorkerFactory = (url) => new Worker(url),
  timeoutMs: number = PROBE_TIMEOUT_MS,
): Promise<void> {
  return new Promise((resolve, reject) => {
    const url = blobUrl(probeSource(evalFunctions), "text/javascript");
    let worker: ReturnType<WorkerFactory> | null = null;
    let settled = false;
    const settle = (refused: string | null, detail?: unknown): void => {
      if (settled) return;
      settled = true;
      clearTimeout(timer);
      worker?.terminate();
      URL.revokeObjectURL(url);
      if (refused === null) {
        resolve();
        return;
      }
      console.warn(`FHR: a decoder worker can't run on this page (${String(detail)})`);
      reject(new Error(refused));
    };
    const timer = setTimeout(() => settle(PROBE_SILENT, "no answer"), timeoutMs);
    try {
      worker = makeWorker(url);
    } catch (err) {
      settle(POLICY_REFUSED, err);
      return;
    }
    worker.onmessage = (event: MessageEvent) =>
      event.data === PROBE_OK ? settle(null) : settle(POLICY_REFUSED, `refused: ${String(event.data)}`);
    worker.onerror = (event: ErrorEvent | Event) =>
      settle(POLICY_REFUSED, "message" in event && event.message ? event.message : "the worker was refused");
  });
}

/**
 * What KTX2Loader.detectSupport reads off a renderer, read off a throwaway
 * WebGL2 context instead. The model loads before the viewport's renderer
 * exists, and the transcoder has to know which compressed formats this GPU
 * takes; the same browser on the same GPU gives the renderer the same answer.
 * Without WebGL every format reads as unsupported, and the transcoder writes
 * plain RGBA, which every context takes.
 */
export function compressedTextureSupport(page: Document): Pick<WebGLRenderer, "extensions"> {
  const names = new Set<string>();
  let astcHdr = false;
  try {
    const gl = page.createElement("canvas").getContext("webgl2");
    for (const name of gl?.getSupportedExtensions() ?? []) names.add(name);
    const astc = gl?.getExtension("WEBGL_compressed_texture_astc") as { getSupportedProfiles?: () => string[] } | null;
    astcHdr = astc?.getSupportedProfiles?.().includes("hdr") ?? false;
    gl?.getExtension("WEBGL_lose_context")?.loseContext();
  } catch {
    // No WebGL here at all: every flag false.
  }
  const extensions = {
    has: (name: string) => names.has(name),
    get: (name: string) =>
      name === "WEBGL_compressed_texture_astc" && names.has(name)
        ? { getSupportedProfiles: () => (astcHdr ? ["hdr"] : ["ldr"]) }
        : null,
  };
  return { extensions } as unknown as Pick<WebGLRenderer, "extensions">;
}

// One loader of each kind per page: each owns workers and a copy of its
// decoder, and three warns when a page builds several. A failure stays cached
// too (a host that doesn't serve the chunk won't start serving it mid-review);
// reloading the page tries again.
let ktx2: Promise<KTX2Loader> | null = null;
let draco: Promise<DRACOLoader> | null = null;

/** The page's KTX2 loader, its transcoder fetched on first use. Rejects when it can't be had. */
export function ktx2Loader(page: Document): Promise<KTX2Loader> {
  ktx2 ??= (async () => {
    // Before the download: a transcoder this page won't run isn't worth fetching.
    await probeDecoderWorker(true);
    const { js, wasm } = await loadPayload(KTX2_CHUNK);
    const files: Record<string, string> = {
      "basis_transcoder.js": blobUrl(js, "text/javascript"),
      "basis_transcoder.wasm": blobUrl(wasm, "application/wasm"),
    };
    // KTX2Loader fetches its transcoder by name from `transcoderPath`; the
    // manager hands it the in-memory copies instead.
    const manager = new LoadingManager();
    manager.setURLModifier((url) => files[url.slice(url.lastIndexOf("/") + 1)] ?? url);
    const loader = new KTX2Loader(manager).setTranscoderPath("fhr-basis/");
    loader.detectSupport(compressedTextureSupport(page) as WebGLRenderer);
    await loader.init();
    return loader;
  })();
  return ktx2;
}

/** The page's Draco loader, its decoder fetched on first use. Rejects when it can't be had. */
export function dracoLoader(): Promise<DRACOLoader> {
  draco ??= (async () => {
    await probeDecoderWorker(false);
    const { js, wasm } = await loadPayload(DRACO_CHUNK);
    const loader = new DRACOLoader();
    // r185 takes explicit URLs for the two files, so no manager is needed.
    (loader.setDecoderPath as (path: { js: string; wasm: string }) => DRACOLoader)({
      js: blobUrl(js, "text/javascript"),
      wasm: blobUrl(wasm, "application/wasm"),
    });
    loader.preload();
    await (loader as unknown as { decoderPending: Promise<unknown> }).decoderPending;
    return loader;
  })();
  return draco;
}

/** Test hook: forget the page's loaders. */
export function __resetDecoders(): void {
  ktx2 = null;
  draco = null;
}
