// glTF node index → the three.js objects the loader built for it, and back.
//
// GLTFLoader records this for us in `parser.associations`: a Map from every
// Object3D/Material/Texture it created to the glTF indices it came from, with
// plural collection keys ({ nodes: 3 }, { meshes: 1, primitives: 0 }). It has
// been stable since r133 and is the only mapping in the stack that survives name
// mangling, because it never involves a name.
//
// Two shapes to expect for one glTF node:
//   * mesh with a single primitive → one Mesh, associated { meshes, primitives, nodes }
//   * mesh with several primitives → a Group associated { nodes }, whose child
//     Meshes are associated { meshes, primitives } and carry no `nodes` key
// so "the objects for node i" is the associated object *plus its descendants*,
// and "the node for this object" is found by walking up to the first ancestor
// with a `nodes` key (the raycast-picking direction, used by #45).
//
// An entry's value can be undefined. The loader gives a points or lines
// primitive (and a vertex-coloured or flat-shaded one) a material cloned from
// the primitive's own, and copies the original's association to the clone; a
// primitive with no material of its own has a default one that was never
// associated, so the clone is set to `undefined`. A point cloud, which has no
// material, is the common case.

import type { Material, Object3D, Texture } from "three";

/** The parts of GLTFLoader's result this module needs (keeps tests light). */
export type AssociatedGltf = {
  scene: Object3D;
  parser: { associations: Map<Object3D | Material | Texture, { nodes?: number } | undefined> };
};

const isObject3D = (v: unknown): v is Object3D =>
  typeof v === "object" && v !== null && (v as { isObject3D?: boolean }).isObject3D === true;

/**
 * Node index → the objects created for that node, in traversal order. One index
 * can map to several objects when the loader instances a reused node.
 */
export function objectsByNodeIndex(gltf: AssociatedGltf): Map<number, Object3D[]> {
  const out = new Map<number, Object3D[]>();
  for (const [object, record] of gltf.parser.associations) {
    if (record?.nodes === undefined || !isObject3D(object)) continue;
    const existing = out.get(record.nodes);
    if (existing) existing.push(object);
    else out.set(record.nodes, [object]);
  }
  return out;
}

/**
 * The glTF node index an object belongs to, walking up ancestors until one is
 * associated with a node. Returns null for objects the loader didn't create
 * (lights, helpers, the ghost overlay's clones).
 */
export function nodeIndexOfObject(object: Object3D | null, gltf: AssociatedGltf): number | null {
  const associations = gltf.parser.associations;
  for (let current = object; current; current = current.parent) {
    const record = associations.get(current);
    if (record?.nodes !== undefined) return record.nodes;
  }
  return null;
}

/**
 * Every drawn primitive in a subtree, in the loader's primitive order: a Mesh
 * for triangles, Points for a point cloud (a scan, often). The loader builds
 * one object per primitive whatever its mode, so a diff's primitive ordinal
 * indexes this list.
 *
 * glTF lines are left out: the overlay draws its motion vectors as Lines, and
 * those are not part of the model.
 */
export function meshesIn(root: Object3D): Object3D[] {
  const out: Object3D[] = [];
  root.traverse((object) => {
    if (isDrawnPrimitive(object)) out.push(object);
  });
  return out;
}

/** A Mesh or Points the loader built for a primitive (see meshesIn). */
export function isDrawnPrimitive(object: Object3D): boolean {
  const o = object as { isMesh?: boolean; isPoints?: boolean };
  return o.isMesh === true || o.isPoints === true;
}
