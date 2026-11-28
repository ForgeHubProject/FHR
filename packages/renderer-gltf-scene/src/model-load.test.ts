// Loading with on-demand decoders (FHR#136), for real through GLTFLoader in
// Node: parsing needs no WebGL. The decoders themselves are stood in for, since
// they run wasm in workers; what's proven here is what happens around them.

import { describe, it, expect, vi } from "vitest";
import type { KTX2Loader } from "three/examples/jsm/loaders/KTX2Loader.js";
import type { DRACOLoader } from "three/examples/jsm/loaders/DRACOLoader.js";
import { DecoderUnavailable, loadModel, type DecoderSource } from "./model-load.js";
import { preflightGltf, DRACO, KTX2 } from "./gltf-preflight.js";
import { decodeGltf } from "./gltf-parse.js";
import { buildGltf, toArrayBuffer, toGlb, type Fixture } from "./glb-fixture.js";

type Json = Record<string, unknown>;

// GLTFLoader reaches embedded images through `self.URL`, a browser global Node
// lacks; in Node it is the global object, as in a worker.
if (!("self" in globalThis)) (globalThis as Record<string, unknown>)["self"] = globalThis;

/** A web-build-shaped file: its material's base colour and emissive maps are KTX2 only. */
function ktx2Fixture(): Fixture {
  const fixture = buildGltf({ embeddedImage: true, extensionsRequired: [KTX2], extensionsUsed: [KTX2] });
  // The embedded image stands in for the .ktx2 bytes; nothing decodes it here.
  (fixture.json["images"] as Json[])[0]!["mimeType"] = "image/ktx2";
  fixture.json["textures"] = [{ extensions: { [KTX2]: { source: 0 } } }, { extensions: { [KTX2]: { source: 0 } } }];
  fixture.json["materials"] = [
    {
      name: "Paint",
      pbrMetallicRoughness: { baseColorTexture: { index: 0 } },
      emissiveTexture: { index: 1 },
    },
  ];
  return fixture;
}

const bytesOf = (fixture: Fixture): ArrayBuffer => toArrayBuffer(toGlb(fixture));
const preflightOf = (bytes: ArrayBuffer) => preflightGltf(decodeGltf(new Uint8Array(bytes)));

const refuse = (message: string) => () => Promise.reject(new Error(message));
const never: DecoderSource = {
  ktx2: vi.fn(refuse("not expected")) as DecoderSource["ktx2"],
  draco: vi.fn(refuse("not expected")) as DecoderSource["draco"],
};

describe("loadModel (FHR#136)", () => {
  it("asks for no decoder when the file needs none", async () => {
    const bytes = bytesOf(buildGltf());
    const { gltf, notes } = await loadModel(bytes, preflightOf(bytes), never);
    expect(gltf.scene.children.map((c) => c.name)).toEqual(["Cube"]);
    expect(notes).toEqual([]);
    expect(never.ktx2).not.toHaveBeenCalled();
    expect(never.draco).not.toHaveBeenCalled();
  });

  it("loads a KTX2 model untextured when its transcoder can't be had, and says how many textures are missing", async () => {
    const bytes = bytesOf(ktx2Fixture());
    const errors = vi.spyOn(console, "error").mockImplementation(() => {});
    const { gltf, notes } = await loadModel(bytes, preflightOf(bytes), {
      ...never,
      ktx2: refuse("the chunk wasn't served"),
    });
    errors.mockRestore();
    expect(gltf.scene.children.map((c) => c.name)).toEqual(["Cube"]);
    // One image, so GLTFLoader asks for it once and both textures go without.
    expect(notes).toHaveLength(1);
    expect(notes[0]).toContain("KTX2/Basis-compressed and couldn't be decoded here (the chunk wasn't served)");
    expect(notes[0]).toContain("Geometry and the change list are unaffected");
  });

  it("counts textures the transcoder fails on, with its reason", async () => {
    const bytes = bytesOf(ktx2Fixture());
    const failing = {
      load: (_url: string, _onLoad: unknown, _onProgress: unknown, onError?: (err: unknown) => void) =>
        onError?.(new Error("WebAssembly.instantiate(): refused")),
    } as unknown as KTX2Loader;
    const errors = vi.spyOn(console, "error").mockImplementation(() => {});
    const { notes } = await loadModel(bytes, preflightOf(bytes), { ...never, ktx2: () => Promise.resolve(failing) });
    errors.mockRestore();
    expect(notes[0]).toMatch(/^A texture in this file is KTX2\/Basis-compressed .*\(WebAssembly\.instantiate\(\): refused\)/);
  });

  it("refuses to draw a Draco model without its decoder, naming it", async () => {
    const bytes = bytesOf(buildGltf({ extensionsRequired: [DRACO], extensionsUsed: [DRACO] }));
    const load = loadModel(bytes, preflightOf(bytes), { ...never, draco: refuse("wasm refused") });
    await expect(load).rejects.toBeInstanceOf(DecoderUnavailable);
    await expect(load).rejects.toThrow(/Draco-compressed .*\(wasm refused\)\. Showing the scene-graph outline/);
  });

  it("hands GLTFLoader the Draco decoder it was given", async () => {
    // Listed as used, with no Draco primitive: the loader needs the decoder to
    // read the file, and never has to call it.
    const bytes = bytesOf(buildGltf({ extensionsUsed: [DRACO] }));
    const decoder = { preload: () => decoder } as unknown as DRACOLoader;
    const { gltf } = await loadModel(bytes, preflightOf(bytes), { ...never, draco: () => Promise.resolve(decoder) });
    expect(gltf.scene.children.map((c) => c.name)).toEqual(["Cube"]);
  });
});
