// gltf-scene's own 3D chunk: the shared viewport (index-3d.ts) plus the
// on-demand KTX2 and Draco decoders (FHR#136). Real-world glTF ships with both;
// the other 3D formats draw their handlers' plain GLB previews through
// index-3d.ts directly and carry neither.
import { useDecoders } from "./index-3d.js";
import { dracoLoader, ktx2Loader } from "./decoders.js";

useDecoders((page) => ({ ktx2: () => ktx2Loader(page), draco: () => dracoLoader() }));

export { mount3d } from "./index-3d.js";
