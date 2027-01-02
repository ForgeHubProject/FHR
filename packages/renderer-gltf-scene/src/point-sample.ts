// Sampling a loaded scene's point clouds down to what the view can draw (#156).
//
// The browser-side half of the budget in limits.ts. The plan says how many
// points to keep; this file walks a loaded three.js scene and keeps them — by
// *vertex index*, stride-first, which is the only choice that keeps the rest of
// the renderer honest:
//
//   * the overlay's ghost clones and blink copy share the head/base geometries,
//     so thinning the geometry once thins every view of it at once — no second
//     code path to forget;
//   * the heatmap measures per VERTEX and reads `face`/corner indices off the
//     same buffers the paint drew, so a stride that reordered points would put
//     colours on the wrong points;
//   * unchanged regions must look unchanged between base and head: one global
//     stride per scene, vertex order unchanged, keeps corresponding points
//     present on both sides of a diff (a scan's two versions are the same scan
//     with edits).
//
// Reindexing, not deleting: a BufferAttribute keeps its order, and the draw
// drops what a primitive's index buffer no longer names. Everything else about
// the geometry — its per-vertex attributes, the accessor indices the loader
// recorded, the object tree — is untouched, because every other module in this
// renderer addresses the model the way the FILE addresses it.

import type { BufferGeometry, Object3D } from "three";
import { Box3, BufferAttribute, Sphere, Vector3 } from "three";

import type { PointPlan } from "./limits.js";

/** The one member of a POSITION attribute the count and the stride read. */
type CountingAttribute = { count: number };

/**
 * The loaded scene's point-cloud vertices, counted. Mesh geometry is out of the
 * budget (see limits.ts): a scan is points, and a mesh preview too big to draw
 * stays on the ladder's existing rungs rather than being dusted.
 *
 * A primitive with a POSITION accessor and no index buffer counts its
 * `attribute.count`; a point cloud produced by a scan handler is exactly that.
 * `Points.isPoints` is the loader's marker (associations.ts leans on the same
 * one), and a geometry whose mode was points is what GLTFLoader built it for.
 */
export function countPoints(root: Object3D): number {
  let total = 0;
  root.traverse((object) => {
    if ((object as { isPoints?: boolean }).isPoints !== true) return;
    const geometry = (object as { geometry?: BufferGeometry }).geometry;
    const position = geometry?.getAttribute("position") as CountingAttribute | undefined;
    if (position) total += position.count;
  });
  return total;
}

/**
 * Thin every point cloud under `root` to `plan`: keep vertex i when i is a
 * multiple of `plan.stride` (stride 1 draws everything and changes nothing).
 * The geometry keeps ALL of its vertices and attributes — only the index
 * buffer is rewritten to name the kept ones, because the attributes are shared
 * between every view of the model (ghost clones, the blink) and every one of
 * them must thin together. A primitive with no index buffer gets one.
 *
 * Returns how many points the thinned scene will draw, which the caller can
 * compare with `plan.kept` in tests.
 */
export function samplePoints(root: Object3D, plan: PointPlan): number {
  if (plan.stride <= 1) return countPoints(root);
  let drawn = 0;
  const seen = new Set<BufferGeometry>();
  root.traverse((object) => {
    if ((object as { isPoints?: boolean }).isPoints !== true) return;
    const geometry = (object as { geometry?: BufferGeometry }).geometry;
    if (!geometry) return;
    const position = geometry.getAttribute("position") as CountingAttribute | undefined;
    if (!position || position.count === 0) return;
    if (!seen.has(geometry)) {
      seen.add(geometry);
      reindex(geometry, position.count, plan.stride);
    }
    drawn += Math.ceil(position.count / plan.stride);
  });
  return drawn;
}

/**
 * Rewrite one geometry's index buffer to name every `stride`-th vertex, and
 * recompute its bounds over the survivors.
 *
 * The bounds cannot be left to `computeBoundingBox`: three walks the POSITION
 * attribute and never consults the index, so it would hand back the box of the
 * WHOLE cloud — fine where the extremes survive the stride, silently wrong
 * where a scan's one outlier point was thinned away, and the camera would then
 * frame (and the raycast test against) a region nothing drawn occupies. Kept
 * points are ≤ the draw budget, so the walk over them is cheap.
 */
function reindex(geometry: BufferGeometry, total: number, stride: number): number {
  const kept = Math.ceil(total / stride);
  // Uint32 indexes cover any count a browser hands three.js here: the GLB
  // ceiling (4 GiB) is far under 2³² vertices of 12 bytes each.
  const indices = new Uint32Array(kept);
  for (let i = 0, k = 0; i < total; i += stride) indices[k++] = i;
  geometry.setIndex(new BufferAttribute(indices, 1));
  refitBounds(geometry, indices);
  return kept;
}

/**
 * The bounding box and sphere of exactly the vertices the index names — the
 * ones three will draw, cull and ray-pick against.
 */
function refitBounds(geometry: BufferGeometry, indices: Uint32Array): void {
  const position = geometry.getAttribute("position");
  if (!position || indices.length === 0) {
    geometry.computeBoundingBox();
    geometry.computeBoundingSphere();
    return;
  }
  const min = [Infinity, Infinity, Infinity];
  const max = [-Infinity, -Infinity, -Infinity];
  for (let k = 0; k < indices.length; k++) {
    const i = indices[k]!;
    for (let axis = 0; axis < 3; axis++) {
      const v = position.getComponent(i, axis) as number;
      if (v < min[axis]!) min[axis] = v;
      if (v > max[axis]!) max[axis] = v;
    }
  }
  geometry.boundingBox = new Box3(
    new Vector3(min[0]!, min[1]!, min[2]!),
    new Vector3(max[0]!, max[1]!, max[2]!),
  );
  // The sphere three's own frustum culling and raycast read: centred on the
  // box, at the farthest survivor from that centre.
  const centre = geometry.boundingBox.getCenter(new Vector3());
  let radius = 0;
  for (let k = 0; k < indices.length; k++) {
    const i = indices[k]!;
    const dx = (position.getComponent(i, 0) as number) - centre.x;
    const dy = (position.getComponent(i, 1) as number) - centre.y;
    const dz = (position.getComponent(i, 2) as number) - centre.z;
    radius = Math.max(radius, dx * dx + dy * dy + dz * dz);
  }
  geometry.boundingSphere = new Sphere(centre, Math.sqrt(radius));
}
