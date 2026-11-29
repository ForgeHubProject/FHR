// The Draco decoder chunk (FHR#136): three's glTF build of Google's Draco
// decoder, its JS and its wasm, as data and nothing else. decoders.ts hands both
// to DRACOLoader, which runs them in workers. Published beside the 3D chunk as
// renderer-gltf-scene-draco.js, and fetched only for a file that needs it.
import js from "three/examples/jsm/libs/draco/gltf/draco_wasm_wrapper.js?text";
import wasm from "three/examples/jsm/libs/draco/gltf/draco_decoder.wasm?binary";
import type { DecoderPayload } from "./decoders.js";

export default { js, wasm } satisfies DecoderPayload;
