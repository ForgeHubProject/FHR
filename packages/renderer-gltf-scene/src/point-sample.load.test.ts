// The budget against the real loader: a scan preview (mode-0 primitives, no
// material — what a point-cloud GLB is) loaded by GLTFLoader, then sampled the
// way mount3d samples it. Parsing needs no WebGL, so the whole path the mount
// takes before it draws runs here for real; only the pixels are missing.

import { describe, it, expect } from "vitest";
import { BufferAttribute, Group } from "three";
import { loadGltf } from "./gltf-load.js";
import { buildGltf, toArrayBuffer, toGlb, type FixtureSpec } from "./glb-fixture.js";
import { countPoints, samplePoints } from "./point-sample.js";
import { pointPlan } from "./limits.js";

if (!("ProgressEvent" in globalThis)) {
  (globalThis as Record<string, unknown>)["ProgressEvent"] = class {
    constructor(
      readonly type: string,
      readonly init?: unknown,
    ) {}
  };
}

/** A scan-like file: two nodes of mode-0 points, no material. */
const scan = (positionsPerNode: number): Partial<FixtureSpec> => ({
  mode: 0,
  noMaterial: true,
  primitives: 1,
  nodes: [
    { name: "Bay_A", mesh: 0 },
    { name: "Bay_B", mesh: 0, translation: [10, 0, 0] },
  ],
  // The fixture puts every primitive's positions on mesh 0, so both nodes
  // instance one mesh — the reused-geometry shape a real scan shares, and the
  // reason thinning must happen on the geometry, not on the object.
  positions: Array.from({ length: positionsPerNode * 3 }, (_, i) => (i % positionsPerNode) * 0.5),
});

const loadedScene = async (spec: Partial<FixtureSpec>): Promise<Group> => {
  const { gltf } = await loadGltf(toArrayBuffer(toGlb(buildGltf(spec))));
  return gltf.scene;
};

const drawn = (scene: Group): number[] => {
  const out: number[] = [];
  scene.traverse((object) => {
    if ((object as { isPoints?: boolean }).isPoints !== true) return;
    const geometry = (object as { geometry?: { getIndex(): { array: ArrayLike<number> } | null; getAttribute(a: string): { count: number } | undefined } }).geometry!;
    const index = geometry.getIndex();
    const positions = geometry.getAttribute?.("position") as BufferAttribute | undefined;
    out.push(index ? index.array.length : (positions?.count ?? 0));
  });
  return out;
};

describe("the point budget on a loaded scan preview", () => {
  it("counts a mode-0 preview by its vertices", async () => {
    const scene = await loadedScene(scan(6));
    expect(countPoints(scene)).toBe(12); // two nodes, 6 points each — shared geometry counted twice
  });

  it("samples a preview over the budget down to it, keeping the first point", async () => {
    // pointPlan(12000, 4): stride ceil(12000/4) = 3000 → 4 points per node.
    const scene = await loadedScene(scan(6_000));
    const plan = pointPlan(12_000, 4);
    expect(plan.stride).toBe(3000);
    expect(samplePoints(scene, plan)).toBe(4); // 2 kept per object, but shared geometry thinned once: 2 per object counted twice = 4 draws
    expect(drawn(scene)).toEqual([2, 2]);
  });

  it("thins the shared geometry once, so both nodes drawing it lose points together", async () => {
    // Both nodes instance mesh 0, so GLTFLoader built ONE Points per node over
    // ONE BufferGeometry (its instances share it, as model-overlay.ts records).
    // Thin through one object and the other must follow — the invariant that
    // keeps a blink between base and head showing the same sample.
    const scene = await loadedScene(scan(6_000));
    const first = (scene.children[0] as unknown as { geometry: unknown }).geometry;
    samplePoints(scene, pointPlan(12_000, 4));
    const second = (scene.children[1] as unknown as { geometry: unknown }).geometry;
    expect(second).toBe(first); // identity, so one thinning served both
    expect(drawn(scene)).toEqual([2, 2]);
  });
});
