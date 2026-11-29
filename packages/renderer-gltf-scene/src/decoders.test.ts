import { afterEach, beforeEach, describe, it, expect, vi } from "vitest";
import type { KTX2Loader } from "three/examples/jsm/loaders/KTX2Loader.js";
import {
  compressedTextureSupport,
  DRACO_CHUNK,
  KTX2_CHUNK,
  POLICY_REFUSED,
  PROBE_SILENT,
  probeDecoderWorker,
  probeSource,
  siblingUrl,
  type WorkerFactory,
} from "./decoders.js";
import { countingKtx2 } from "./model-load.js";

describe("siblingUrl", () => {
  it("names a file beside the chunk, under the same build", () => {
    expect(siblingUrl("https://hub.test/renderers/c6f405f/renderer-gltf-scene-3d.js", KTX2_CHUNK)).toBe(
      "https://hub.test/renderers/c6f405f/renderer-gltf-scene-ktx2.js",
    );
    expect(siblingUrl("http://127.0.0.1:8787/gltf-scene/renderer-gltf-scene-3d.js?v=2", DRACO_CHUNK)).toBe(
      "http://127.0.0.1:8787/gltf-scene/renderer-gltf-scene-draco.js",
    );
  });
});

/** A page whose canvas answers with this WebGL2 context, or with none. */
function page(gl: unknown): Document {
  return { createElement: () => ({ getContext: (kind: string) => (kind === "webgl2" ? gl : null) }) } as unknown as Document;
}

describe("compressedTextureSupport", () => {
  it("reads the GPU's compressed formats off a throwaway context, then lets the context go", () => {
    let lost = false;
    const gl = {
      getSupportedExtensions: () => ["WEBGL_compressed_texture_s3tc", "WEBGL_compressed_texture_astc", "WEBGL_lose_context"],
      getExtension: (name: string) =>
        name === "WEBGL_lose_context"
          ? { loseContext: () => (lost = true) }
          : name === "WEBGL_compressed_texture_astc"
            ? { getSupportedProfiles: () => ["ldr", "hdr"] }
            : {},
    };
    const { extensions } = compressedTextureSupport(page(gl));
    expect(extensions.has("WEBGL_compressed_texture_s3tc")).toBe(true);
    expect(extensions.has("EXT_texture_compression_bptc")).toBe(false);
    const astc = extensions.get("WEBGL_compressed_texture_astc") as unknown as { getSupportedProfiles(): string[] };
    expect(astc.getSupportedProfiles()).toContain("hdr");
    expect(lost).toBe(true);
  });

  it("without WebGL, supports nothing, so the transcoder writes plain RGBA", () => {
    const { extensions } = compressedTextureSupport(page(null));
    expect(extensions.has("WEBGL_compressed_texture_s3tc")).toBe(false);
    expect(extensions.get("WEBGL_compressed_texture_astc")).toBeNull();
  });
});

describe("countingKtx2", () => {
  const call = (loader: KTX2Loader) =>
    new Promise<string>((resolve) => loader.load("blob:x", () => resolve("loaded"), undefined, (err) => resolve(`failed: ${(err as Error).message}`)));

  it("with no loader, fails every texture with the reason the loader couldn't be had", async () => {
    const { loader, failures } = countingKtx2(null, "the chunk wasn't served");
    expect(await call(loader)).toBe("failed: the chunk wasn't served");
    expect(await call(loader)).toBe("failed: the chunk wasn't served");
    expect(failures()).toEqual({ count: 2, reason: "the chunk wasn't served" });
  });

  it("passes loads through to the page's loader and counts only the failures", async () => {
    let n = 0;
    const base = {
      load: (_u: string, onLoad: (t: unknown) => void, _p: unknown, onError: (e: unknown) => void) =>
        ++n === 2 ? onError(new Error("transcode failed")) : onLoad({}),
      workerConfig: { astcSupported: false },
    } as unknown as KTX2Loader;
    const { loader, failures } = countingKtx2(base, "");
    expect(await call(loader)).toBe("loaded");
    expect(await call(loader)).toBe("failed: transcode failed");
    expect(await call(loader)).toBe("loaded");
    expect(failures()).toEqual({ count: 1, reason: "transcode failed" });
    // Everything else is the page's loader.
    expect((loader as unknown as { workerConfig: unknown }).workerConfig).toEqual({ astcSupported: false });
  });

  it("counts a loader that throws instead of calling back", async () => {
    const base = { load: () => { throw new Error("Missing initialization"); } } as unknown as KTX2Loader;
    const { loader, failures } = countingKtx2(base, "");
    expect(await call(loader)).toBe("failed: Missing initialization");
    expect(failures().count).toBe(1);
  });
});

// A page's security policy can refuse a decoder's worker, its WebAssembly, or
// (Basis) its runtime-built functions, and three's loaders then wait forever on
// a worker that never answers. The probe turns each of those into a rejection
// the banner can say, before the decoder is downloaded.
describe("probeDecoderWorker", () => {
  type Fake = {
    onmessage: ((event: MessageEvent) => void) | null;
    onerror: ((event: Event) => void) | null;
    terminated: boolean;
    terminate(): void;
  };

  /** Workers that do `act` once the probe has listened to them. */
  function workers(act: (worker: Fake) => void): { factory: WorkerFactory; made: Fake[] } {
    const made: Fake[] = [];
    const factory: WorkerFactory = () => {
      const worker: Fake = { onmessage: null, onerror: null, terminated: false, terminate() { this.terminated = true; } };
      made.push(worker);
      queueMicrotask(() => act(worker));
      return worker as unknown as ReturnType<WorkerFactory>;
    };
    return { factory, made };
  }
  const answer = (data: string) => (worker: Fake) => worker.onmessage?.({ data } as MessageEvent);

  beforeEach(() => {
    vi.spyOn(console, "warn").mockImplementation(() => {});
  });
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it("resolves when the worker runs every step, and stops the worker", async () => {
    const { factory, made } = workers(answer("ok"));
    await expect(probeDecoderWorker(true, factory)).resolves.toBeUndefined();
    expect(made[0].terminated).toBe(true);
  });

  it("rejects when the page refuses the worker", async () => {
    const { factory, made } = workers((worker) => worker.onerror?.(new Event("error")));
    await expect(probeDecoderWorker(false, factory)).rejects.toThrow(POLICY_REFUSED);
    expect(made[0].terminated).toBe(true);
  });

  it("rejects when building the worker throws, as some browsers do for a refused one", async () => {
    const factory: WorkerFactory = () => {
      throw new DOMException("Failed to construct 'Worker'", "SecurityError");
    };
    await expect(probeDecoderWorker(false, factory)).rejects.toThrow(POLICY_REFUSED);
  });

  it("rejects when the worker runs but a step is refused", async () => {
    await expect(probeDecoderWorker(true, workers(answer("eval")).factory)).rejects.toThrow(POLICY_REFUSED);
    await expect(probeDecoderWorker(false, workers(answer("wasm")).factory)).rejects.toThrow(POLICY_REFUSED);
  });

  it("gives up on a worker that never answers", async () => {
    const { factory, made } = workers(() => {});
    await expect(probeDecoderWorker(false, factory, 20)).rejects.toThrow(PROBE_SILENT);
    expect(made[0].terminated).toBe(true);
  });
});

describe("probeSource", () => {
  /** Runs the probe's code here, with stand-ins for what a page's policy refuses. */
  const run = (source: string, env: { Function?: unknown; WebAssembly?: unknown } = {}) =>
    new Promise<unknown>((resolve) => {
      new Function("postMessage", "Function", "WebAssembly", source)(
        resolve,
        env.Function ?? Function,
        env.WebAssembly ?? WebAssembly,
      );
    });
  const refusedEval = function () {
    throw new EvalError("Evaluating a string as JavaScript violates the policy");
  };
  const refusedWasm = { compile: () => Promise.reject(new WebAssembly.CompileError("refused")) };

  it("answers ok where both steps run", async () => {
    expect(await run(probeSource(true))).toBe("ok");
    expect(await run(probeSource(false))).toBe("ok");
  });

  it("names the step refused", async () => {
    expect(await run(probeSource(true), { Function: refusedEval })).toBe("eval");
    expect(await run(probeSource(true), { WebAssembly: refusedWasm })).toBe("wasm");
    expect(await run(probeSource(false), { WebAssembly: refusedWasm })).toBe("wasm");
  });

  it("only builds a function for a decoder that will (Basis, not Draco)", async () => {
    expect(await run(probeSource(false), { Function: refusedEval })).toBe("ok");
  });
});
