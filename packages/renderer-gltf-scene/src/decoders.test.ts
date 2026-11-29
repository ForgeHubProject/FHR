import { describe, it, expect } from "vitest";
import type { KTX2Loader } from "three/examples/jsm/loaders/KTX2Loader.js";
import { compressedTextureSupport, DRACO_CHUNK, KTX2_CHUNK, siblingUrl } from "./decoders.js";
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
