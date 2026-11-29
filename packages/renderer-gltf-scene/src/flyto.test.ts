import { describe, it, expect } from "vitest";
import { Box3, MathUtils, PerspectiveCamera, Vector3 } from "three";
import {
  createFlyTo,
  DEFAULT_FLY_MS,
  fitHalfAngle,
  frameBox,
  OPENING_DIRECTION,
  smoothstep,
  type OrbitLike,
} from "./flyto.js";

/** OrbitControls' surface as far as the tween is concerned. */
function fakeControls(): OrbitLike & { updates: number } {
  return { target: new Vector3(), updates: 0, update(): void { this.updates++; } };
}

const boxAt = (center: Vector3, size = 2): Box3 =>
  new Box3().setFromCenterAndSize(center, new Vector3(size, size, size));

describe("smoothstep", () => {
  it("is clamped and eased at both ends", () => {
    expect(smoothstep(-1)).toBe(0);
    expect(smoothstep(0)).toBe(0);
    expect(smoothstep(0.5)).toBeCloseTo(0.5);
    expect(smoothstep(1)).toBe(1);
    expect(smoothstep(2)).toBe(1);
  });

  it("starts and ends slowly (the point of using it)", () => {
    expect(smoothstep(0.1)).toBeLessThan(0.1);
    expect(smoothstep(0.9)).toBeGreaterThan(0.9);
  });
});

describe("frameBox", () => {
  it("centres the orbit target on the box", () => {
    const camera = new PerspectiveCamera(50, 1.5, 0.1, 5000);
    camera.position.set(0, 0, 100);
    const framing = frameBox(boxAt(new Vector3(5, 1, -2)), camera);
    expect(framing.target.toArray()).toEqual([5, 1, -2]);
  });

  it("backs off far enough to fit the box in the field of view", () => {
    const camera = new PerspectiveCamera(50, 1.5, 0.1, 5000);
    camera.position.set(0, 0, 10);
    const near = frameBox(boxAt(new Vector3(), 2), camera);
    const far = frameBox(boxAt(new Vector3(), 20), camera);
    const distance = (p: Vector3): number => p.length();
    expect(distance(far.position)).toBeGreaterThan(distance(near.position) * 5);
  });

  it("keeps the current viewing direction, so a fly-to isn't a teleport", () => {
    const camera = new PerspectiveCamera(50, 1.5, 0.1, 5000);
    camera.position.set(0, 0, 50); // looking down +Z at the origin
    const framing = frameBox(boxAt(new Vector3()), camera);
    expect(framing.position.x).toBeCloseTo(0);
    expect(framing.position.y).toBeCloseTo(0);
    expect(framing.position.z).toBeGreaterThan(0);
  });

  it("uses a three-quarter view when the camera has no direction yet", () => {
    const camera = new PerspectiveCamera(50, 1.5, 0.1, 5000);
    const framing = frameBox(boxAt(new Vector3()), camera);
    expect(framing.position.x).toBeGreaterThan(0);
    expect(framing.position.y).toBeGreaterThan(0);
    expect(framing.position.z).toBeGreaterThan(0);
  });

  it("frames from a given direction instead of the current one", () => {
    const camera = new PerspectiveCamera(50, 1.5, 0.1, 5000);
    camera.position.set(0, 0, 50);
    const framing = frameBox(boxAt(new Vector3()), camera, undefined, new Vector3(1, 0, 0));
    expect(framing.position.x).toBeGreaterThan(0);
    expect(framing.position.y).toBeCloseTo(0);
    expect(framing.position.z).toBeCloseTo(0);
  });

  // A side-by-side column is usually narrower than it is tall. A fit made for
  // the vertical field alone cut the model off at both sides of such a pane.
  it("fits a picture narrower than it is tall across its width too", () => {
    const camera = new PerspectiveCamera(50, 1.5, 0.1, 5000);
    camera.position.set(0, 0, 10);
    const box = boxAt(new Vector3(), 2);
    const radius = box.getSize(new Vector3()).length() / 2;
    const framing = frameBox(box, camera, 1, undefined, 0.5);
    const distance = framing.position.distanceTo(framing.target);
    // At margin 1 the bounding sphere exactly fills the horizontal half-angle.
    const horizontal = Math.atan(Math.tan(MathUtils.degToRad(25)) * 0.5);
    expect(Math.asin(radius / distance)).toBeCloseTo(horizontal);
  });

  it("frames a landscape picture as it always did, and defaults to the camera's aspect", () => {
    const camera = new PerspectiveCamera(50, 1.5, 0.1, 5000);
    camera.position.set(0, 0, 10);
    const box = boxAt(new Vector3(), 2);
    const vertical = frameBox(box, camera, undefined, undefined, 1.5).position.length();
    expect(frameBox(box, camera, undefined, undefined, 4).position.length()).toBeCloseTo(vertical);
    expect(frameBox(box, camera).position.length()).toBeCloseTo(vertical);
    const radius = box.getSize(new Vector3()).length() / 2;
    // The box sits on the origin, so the camera's distance from it is the framing's.
    expect(vertical).toBeCloseTo((radius / Math.sin(MathUtils.degToRad(25))) * 1.35);
  });

  it("leaves the camera alone for an empty box", () => {
    const camera = new PerspectiveCamera();
    camera.position.set(1, 2, 3);
    expect(frameBox(new Box3(), camera).position.toArray()).toEqual([1, 2, 3]);
  });
});

describe("fitHalfAngle", () => {
  it("is the vertical half-angle for a picture at least as wide as it is tall", () => {
    expect(fitHalfAngle(50, 1)).toBeCloseTo(MathUtils.degToRad(25));
    expect(fitHalfAngle(50, 2.5)).toBeCloseTo(MathUtils.degToRad(25));
  });

  it("is the horizontal one for a narrower picture", () => {
    expect(fitHalfAngle(50, 0.5)).toBeCloseTo(Math.atan(Math.tan(MathUtils.degToRad(25)) * 0.5));
    expect(fitHalfAngle(50, 0.5)).toBeLessThan(MathUtils.degToRad(25));
  });

  it("falls back to the vertical one for an aspect that isn't one", () => {
    // A zero-width pane during a layout pass must not frame from infinitely far.
    for (const aspect of [0, -1, Number.NaN]) expect(fitHalfAngle(50, aspect)).toBeCloseTo(MathUtils.degToRad(25));
  });
});

describe("createFlyTo", () => {
  // The opening view must not depend on where the model sits. The camera
  // starts at the origin, and "its current direction" was the direction from
  // the model back to the origin: top-down for a model above it, and edge-on
  // for a flat model beside it — which drew nothing at all.
  it("opens on the three-quarter view wherever the model sits", () => {
    for (const center of [new Vector3(0, 0.4, 0), new Vector3(4.5, 0.5, 0), new Vector3(-3, 0, 7)]) {
      const camera = new PerspectiveCamera(50, 1.5, 0.1, 5000);
      const flyTo = createFlyTo(camera, fakeControls());
      flyTo.snap(boxAt(center));
      const dir = camera.position.clone().sub(center).normalize();
      expect(dir.toArray().map((v) => +v.toFixed(3))).toEqual(OPENING_DIRECTION.toArray().map((v) => +v.toFixed(3)));
    }
  });

  it("never opens edge-on to a flat part", () => {
    // A single face in the XY plane, sitting along +X: zero depth in Z.
    const flat = new Box3(new Vector3(0, 0, 0), new Vector3(9, 1, 0));
    const camera = new PerspectiveCamera(50, 1.5, 0.1, 5000);
    createFlyTo(camera, fakeControls()).snap(flat);
    const center = flat.getCenter(new Vector3());
    const viewing = center.clone().sub(camera.position).normalize();
    // The face's normal is Z; edge-on means viewing ⟂ Z. Well away from that:
    expect(Math.abs(viewing.z)).toBeGreaterThan(0.4);
  });

  it("snaps without a tween", () => {
    const camera = new PerspectiveCamera(50, 1.5, 0.1, 5000);
    const controls = fakeControls();
    const flyTo = createFlyTo(camera, controls);

    flyTo.snap(boxAt(new Vector3(10, 0, 0)));
    expect(controls.target.x).toBeCloseTo(10);
    expect(flyTo.active).toBe(false);
    expect(controls.updates).toBeGreaterThan(0);
  });

  it("eases the camera and the orbit target to the framing, then finishes", () => {
    const camera = new PerspectiveCamera(50, 1.5, 0.1, 5000);
    camera.position.set(0, 0, 40);
    const controls = fakeControls();
    const flyTo = createFlyTo(camera, controls);

    flyTo.to(boxAt(new Vector3(20, 0, 0)));
    expect(flyTo.active).toBe(true);

    expect(flyTo.update(1000)).toBe(true); // first frame sets the clock
    expect(controls.target.x).toBeCloseTo(0); // t = 0
    flyTo.update(1000 + DEFAULT_FLY_MS / 2);
    const halfway = controls.target.x;
    expect(halfway).toBeGreaterThan(0);
    expect(halfway).toBeLessThan(20);

    expect(flyTo.update(1000 + DEFAULT_FLY_MS)).toBe(false); // done
    expect(controls.target.x).toBeCloseTo(20);
    expect(flyTo.active).toBe(false);
  });

  it("does nothing for an empty box, and updates are no-ops when idle", () => {
    const camera = new PerspectiveCamera(50, 1.5, 0.1, 5000);
    camera.position.set(0, 0, 5);
    const flyTo = createFlyTo(camera, fakeControls());
    flyTo.to(new Box3());
    expect(flyTo.active).toBe(false);
    expect(flyTo.update(0)).toBe(false);
    expect(camera.position.toArray()).toEqual([0, 0, 5]);
  });

  it("a cancelled flight stops where it is — it does not snap to the target", () => {
    const camera = new PerspectiveCamera(50, 1.5, 0.1, 5000);
    camera.position.set(0, 0, 40);
    const controls = fakeControls();
    const flyTo = createFlyTo(camera, controls);

    flyTo.to(boxAt(new Vector3(20, 0, 0)));
    flyTo.update(0);
    flyTo.update(DEFAULT_FLY_MS / 2);
    const interrupted = controls.target.x;
    flyTo.cancel();
    flyTo.update(DEFAULT_FLY_MS);
    expect(controls.target.x).toBe(interrupted);
    expect(flyTo.active).toBe(false);
  });

  it("a new flight starts from wherever the camera is now", () => {
    const camera = new PerspectiveCamera(50, 1.5, 0.1, 5000);
    camera.position.set(0, 0, 40);
    const controls = fakeControls();
    const flyTo = createFlyTo(camera, controls);

    flyTo.to(boxAt(new Vector3(20, 0, 0)));
    flyTo.update(0);
    flyTo.update(DEFAULT_FLY_MS / 3);
    const midX = controls.target.x;

    flyTo.to(boxAt(new Vector3(-20, 0, 0)));
    flyTo.update(1000);
    expect(controls.target.x).toBeCloseTo(midX); // continues, doesn't jump
    flyTo.update(1000 + DEFAULT_FLY_MS);
    expect(controls.target.x).toBeCloseTo(-20);
  });

  it("plans each flight for the picture's aspect, read when the flight starts", () => {
    const camera = new PerspectiveCamera(50, 1.5, 0.1, 5000);
    camera.position.set(0, 0, 40);
    let aspect = 1.5;
    const flyTo = createFlyTo(camera, fakeControls(), () => aspect);
    flyTo.to(boxAt(new Vector3()), 0);
    const canvasFit = camera.position.length();
    aspect = 0.5; // the same canvas, now a column of a split
    flyTo.to(boxAt(new Vector3()), 0);
    expect(camera.position.length()).toBeGreaterThan(canvasFit * 1.5);
  });

  it("a zero-duration flight applies immediately", () => {
    const camera = new PerspectiveCamera(50, 1.5, 0.1, 5000);
    const controls = fakeControls();
    const flyTo = createFlyTo(camera, controls);
    flyTo.to(boxAt(new Vector3(3, 0, 0)), 0);
    expect(controls.target.x).toBeCloseTo(3);
    expect(flyTo.active).toBe(false);
  });
});
