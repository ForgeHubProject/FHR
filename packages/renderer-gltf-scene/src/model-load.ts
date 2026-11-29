// Loading one version of a model with the decoders its preflight asked for
// (FHR#136), and saying what couldn't be decoded. Two different costs:
//
//   KTX2 textures   only textures: GLTFLoader leaves one that fails off its
//                   material, so the geometry still loads. A banner counts them.
//   Draco geometry  the geometry itself: without a decoder there's no model to
//                   draw, so this throws DecoderUnavailable and the caller falls
//                   back to the scene-graph outline.
//
// The decoders are passed in so the tests can refuse them without a browser.

import type { KTX2Loader } from "three/examples/jsm/loaders/KTX2Loader.js";
import type { DRACOLoader } from "three/examples/jsm/loaders/DRACOLoader.js";
import { loadGltf, type LoadedGltf } from "./gltf-load.js";
import type { Preflight } from "./gltf-preflight.js";

export type DecoderSource = {
  ktx2: () => Promise<KTX2Loader>;
  draco: () => Promise<DRACOLoader>;
};

/** A decoder the file can't be drawn without couldn't be had; the message is the banner. */
export class DecoderUnavailable extends Error {
  constructor(message: string) {
    super(message);
    this.name = "DecoderUnavailable";
  }
}

export type ModelLoad = {
  gltf: LoadedGltf;
  /** Banners for what this load couldn't show. */
  notes: string[];
};

const reasonOf = (err: unknown): string => (err instanceof Error ? err.message : String(err));

/** Load `bytes` (a whole .glb/.gltf) with the decoders `preflight` names. */
export async function loadModel(
  bytes: ArrayBuffer,
  preflight: Preflight,
  decoders: DecoderSource,
  onResourceError?: (url: string) => void,
): Promise<ModelLoad> {
  let draco: DRACOLoader | null = null;
  if (preflight.decoders.draco) {
    try {
      draco = await decoders.draco();
    } catch (err) {
      throw new DecoderUnavailable(dracoUnavailableMessage(reasonOf(err)));
    }
  }

  let ktx2: ReturnType<typeof countingKtx2> | null = null;
  if (preflight.decoders.ktx2) {
    let base: KTX2Loader | null = null;
    let reason = "";
    try {
      base = await decoders.ktx2();
    } catch (err) {
      reason = reasonOf(err);
    }
    ktx2 = countingKtx2(base, reason);
  }

  const { gltf, meshoptReady } = await loadGltf(bytes, {
    meshopt: preflight.needsMeshopt,
    ktx2: ktx2?.loader ?? null,
    draco,
    onResourceError,
  });

  const notes: string[] = [];
  if (preflight.needsMeshopt && !meshoptReady) {
    notes.push(
      "This file's geometry is meshopt-compressed and the decoder was blocked by this page's " +
        "security policy, so some geometry may be missing.",
    );
  }
  const failed = ktx2?.failures();
  if (failed && failed.count > 0) notes.push(ktx2FailedMessage(failed.count, failed.reason));
  return { gltf, notes };
}

export function ktx2FailedMessage(count: number, reason: string | null): string {
  const what = count === 1 ? "A texture in this file is" : `${count} textures in this file are`;
  const why = reason ? ` (${reason})` : "";
  return (
    `${what} KTX2/Basis-compressed and couldn't be decoded here${why}, so the model is shown ` +
    `without ${count === 1 ? "it" : "them"}. Geometry and the change list are unaffected.`
  );
}

export function dracoUnavailableMessage(reason: string): string {
  return (
    `This file's geometry is Draco-compressed (KHR_draco_mesh_compression) and couldn't be decoded here ` +
    `(${reason}). Showing the scene-graph outline instead — the change list below is unaffected.`
  );
}

/**
 * A KTX2 loader for one model load that counts the textures it couldn't
 * decode. GLTFLoader leaves a texture that fails off its material and carries
 * on, so without this a transcoder that couldn't run would show an untextured
 * model and never say why. With no loader at all (`base` null, its chunk
 * refused), every KTX2 texture fails the same way, with `reason`: the geometry
 * still loads, which an absent loader would not allow for a file that requires
 * KTX2.
 */
export function countingKtx2(base: KTX2Loader | null, reason: string): {
  loader: KTX2Loader;
  failures: () => { count: number; reason: string | null };
} {
  let count = 0;
  let firstReason: string | null = null;
  const fail = (err: unknown): void => {
    count += 1;
    firstReason ??= err instanceof Error ? err.message : String(err);
  };
  type Load = KTX2Loader["load"];
  const load: Load = (url, onLoad, onProgress, onError) => {
    const reportingError = (err: unknown): void => {
      fail(err);
      onError?.(err);
    };
    if (!base) {
      reportingError(new Error(reason));
      return;
    }
    try {
      base.load(url, onLoad, onProgress, reportingError);
    } catch (err) {
      reportingError(err);
    }
  };
  // Everything but `load` is the page's loader itself (GLTFLoader calls nothing
  // else on it); with none, there is nothing else.
  const loader = Object.create(base) as KTX2Loader;
  loader.load = load;
  return { loader, failures: () => ({ count, reason: firstReason }) };
}
