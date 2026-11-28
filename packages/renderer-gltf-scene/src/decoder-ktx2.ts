// The KTX2 decoder chunk (FHR#136): three's Basis Universal transcoder, its JS
// and its wasm, as data and nothing else. decoders.ts hands both to KTX2Loader,
// which runs them in workers. Published beside the 3D chunk as
// renderer-gltf-scene-ktx2.js, and fetched only for a file that needs it.
import js from "three/examples/jsm/libs/basis/basis_transcoder.js?text";
import wasm from "three/examples/jsm/libs/basis/basis_transcoder.wasm?binary";
import type { DecoderPayload } from "./decoders.js";

export default { js, wasm } satisfies DecoderPayload;
