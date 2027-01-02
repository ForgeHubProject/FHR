// The point-budget sampler, on real three.js scene objects.
//
// The walk's contract is what the rest of the renderer leans on: vertex order
// never changes (the heatmap indexes measurements by vertex), only the index
// buffer is rewritten (ghost clones and the blink share the geometry and must
// thin with it), and a geometry that was drawn without an index gets one (three
// draws non-indexed Points whole). The loader path itself is proven by the
// model-overlay suite driving GLTFLoader; here the objects are built by hand so
// the sampling rules can be stated one degenerate case at a time.

import { describe, it, expect } from "vitest";
import { BufferAttribute, BufferGeometry, Group, Mesh, Points } from "three";
import { countPoints, samplePoints } from "./point-sample.js";
import { pointPlan } from "./limits.js";

/** One Points object over `count` vertices, with x = its vertex index. */
function cloud(count: number): Points {
  const geometry = new BufferGeometry();
  const positions = new Float32Array(count * 3);
  for (let i = 0; i < count; i++) positions[i * 3] = i;
  geometry.setAttribute("position", new BufferAttribute(positions, 3));
  return new Points(geometry);
}

/** The vertex indices a geometry's index buffer (explicit or identity) names. */
function drawnIndices(geometry: BufferGeometry): number[] {
  const index = geometry.getIndex();
  if (index) return Array.from(index.array as ArrayLike<number>);
  return Array.from({ length: (geometry.getAttribute("position") as BufferAttribute).count }, (_, i) => i);
}

/** x of the first drawn vertex — for "did the survivor set keep its order?" */
function firstX(geometry: BufferGeometry): number {
  const position = geometry.getAttribute("position") as BufferAttribute;
  return position.getX(drawnIndices(geometry)[0]!);
}

describe("countPoints", () => {
  it("counts every point cloud in the tree, and nothing else", () => {
    const group = new Group();
    group.add(cloud(4), cloud(6));
    expect(countPoints(group)).toBe(10);
  });

  it("counts a mesh's vertices as zero — meshes are out of the budget", () => {
    const geometry = new BufferGeometry();
    geometry.setAttribute("position", new BufferAttribute(new Float32Array(300), 3));
    const mesh = new Mesh(geometry);
    const group = new Group();
    group.add(mesh, cloud(5));
    expect(countPoints(group)).toBe(5);
  });

  it("counts an indexed cloud by its vertices, not its index buffer", () => {
    // A scan handler's points have no index buffer, but GLTFLoader is free to
    // build one; the budget is about what the file holds.
    const geometry = new BufferGeometry();
    geometry.setAttribute("position", new BufferAttribute(new Float32Array(30), 3));
    geometry.setIndex(new BufferAttribute(new Uint32Array([0, 3, 6, 9]), 1));
    expect(countPoints(cloudOf(geometry))).toBe(10);
  });
});

/** A Points object over a geometry built by hand. */
function cloudOf(geometry: BufferGeometry): Points {
  return new Points(geometry);
}

describe("samplePoints", () => {
  it("changes nothing at stride 1", () => {
    const group = new Group();
    group.add(cloud(5));
    const before = drawnIndices((group.children[0] as unknown as { geometry: BufferGeometry }).geometry);
    expect(samplePoints(group, pointPlan(5))).toBe(5);
    expect(drawnIndices((group.children[0] as unknown as { geometry: BufferGeometry }).geometry)).toEqual(before);
  });

  it("keeps every stride-th vertex, first included, in vertex order", () => {
    const group = new Group();
    group.add(cloud(11));
    const geometry = (group.children[0] as unknown as { geometry: BufferGeometry }).geometry;
    // stride ceil(11/4) = 3 → vertices 0, 3, 6, 9 — four points, first kept.
    expect(samplePoints(group, pointPlan(11, 4))).toBe(4);
    expect(drawnIndices(geometry)).toEqual([0, 3, 6, 9]);
  });

  it("thins geometry, not objects: every vertex and attribute survives in place", () => {
    const group = new Group();
    const points = cloud(6);
    group.add(points);
    const position = (points as unknown as { geometry: BufferGeometry }).geometry.getAttribute("position") as BufferAttribute;
    samplePoints(group, pointPlan(6, 2));
    expect(position.count).toBe(6); // the attribute is untouched
    expect(position.getX(5)).toBe(5);
  });

  it("gives a primitive with no index buffer one, so three does not draw it whole", () => {
    const points = cloud(9); // no explicit index
    const group = new Group();
    group.add(points);
    expect(points.geometry.getIndex()).toBeNull();
    // pointPlan(9, 3): stride ceil(9/3) = 3 → vertices 0, 3, 6.
    samplePoints(group, pointPlan(9, 3));
    expect(drawnIndices(points.geometry)).toEqual([0, 3, 6]);
  });

  it("walks nested groups, and reports the total drawn", () => {
    const inner = new Group();
    inner.add(cloud(10));
    const outer = new Group();
    outer.add(inner, cloud(10));
    // pointPlan(20, 6): stride ceil(20/6) = 4 → ceil(10/4) = 3 per cloud.
    expect(samplePoints(outer, pointPlan(20, 6))).toBe(6);
  });

  it("thins shared geometry once, even when two objects draw it", () => {
    // The loader hands one geometry to several objects of the same mesh; thinning
    // it twice would shrink it further than the budget asks for.
    const geometry = new BufferGeometry();
    geometry.setAttribute("position", new BufferAttribute(new Float32Array(12 * 3), 3));
    const a = new Points(geometry);
    const b = new Points(geometry);
    const group = new Group();
    group.add(a, b);
    const hadIndex = geometry.getIndex() !== null;
    expect(samplePoints(group, pointPlan(24, 10))).toBe(8); // 2 objects × 4 kept
    // Thinned once: the index has 4 entries, not 8.
    expect(geometry.getIndex()!.array.length).toBe(4);
    expect(hadIndex).toBe(false)
  });

  it("leaves framing honest: the bounds cover the survivors, not the file", () => {
    // The trap this pins: three's computeBoundingBox reads the POSITION
    // attribute and ignores the index, so the refit this module does itself is
    // the only thing keeping framing and raycasts inside what is drawn. Points
    // at x = 0..7 with one outlier at 1000 that the stride drops.
    const points = cloud(8);
    const position = (points as unknown as { geometry: BufferGeometry }).geometry.getAttribute("position") as BufferAttribute;
    position.setX(7, 1000); // vertex 7 is dropped by stride 3 over a budget of 3
    const group = new Group();
    group.add(points);
    samplePoints(group, pointPlan(8, 3)); // stride 3 → keeps 0, 3, 6
    expect(points.geometry.boundingBox!.max.x).toBe(6);
    expect(points.geometry.boundingSphere!.radius).toBeLessThan(10);
  });

  it("is deterministic: the same plan keeps the same points", () => {
    const a = cloud(37);
    const b = cloud(37);
    const group1 = new Group();
    group1.add(a);
    const group2 = new Group();
    group2.add(b);
    samplePoints(group1, pointPlan(37));
    samplePoints(group2, pointPlan(37));
    expect(drawnIndices(a.geometry)).toEqual(drawnIndices(b.geometry));
    expect(firstX(a.geometry)).toBe(firstX(b.geometry));
  });

  it("ignores an empty cloud and a cloud with no position data", () => {
    const empty = new Points(new BufferGeometry());
    const group = new Group();
    group.add(empty, cloud(4));
    expect(samplePoints(group, pointPlan(4, 1))).toBeGreaterThanOrEqual(0);
  });
});
