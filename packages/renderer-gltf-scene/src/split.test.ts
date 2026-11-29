import { describe, it, expect } from "vitest";
import { Box3, PerspectiveCamera, Vector3 } from "three";
import {
  boxSize,
  defaultSplit,
  drawSplit,
  framesOnSwitch,
  otherSplit,
  splitAspect,
  splitPanes,
  SPLIT_GAP,
  type PaneLayout,
  type SplitOrientation,
  type SplitTarget,
} from "./split.js";
import { createFlyTo, frameBox } from "./flyto.js";
import { withPaneAspect } from "./camera-sync.js";

describe("defaultSplit — the initial choice, from the model's own proportions", () => {
  it("stacks a wide model, so each pane is wide too", () => {
    expect(defaultSplit({ x: 10, y: 2, z: 3 })).toBe("rows");
  });

  it("puts a tall model side by side", () => {
    expect(defaultSplit({ x: 1, y: 8, z: 1 })).toBe("columns");
  });

  it("reads width off whichever ground axis is longer", () => {
    // glTF is Y-up, so a model can be long in X or in Z and be equally "wide".
    expect(defaultSplit({ x: 1, y: 2, z: 9 })).toBe("rows");
  });

  it("falls back to columns when there are no proportions to read", () => {
    expect(defaultSplit({ x: 0, y: 0, z: 0 })).toBe("columns");
    expect(defaultSplit({ x: 5, y: 0, z: 5 })).toBe("columns");
  });
});

describe("boxSize", () => {
  it("measures a box", () => {
    const box = new Box3(new Vector3(-1, 0, -2), new Vector3(3, 4, 2));
    expect(boxSize(box)).toEqual({ x: 4, y: 4, z: 4 });
  });

  it("reports an empty box as nothing, not as -Infinity", () => {
    // An empty Box3 carries ±Infinity bounds; letting that reach defaultSplit
    // would make the initial orientation a coin flip on a NaN comparison.
    expect(boxSize(new Box3())).toEqual({ x: 0, y: 0, z: 0 });
  });
});

describe("splitPanes — scissor geometry", () => {
  it("cuts two columns that add back up to the canvas exactly", () => {
    const [left, right] = splitPanes("columns", { width: 800, height: 400 });
    expect(left!.gl).toEqual({ x: 0, y: 0, width: 399, height: 400 });
    expect(right!.gl).toEqual({ x: 401, y: 0, width: 399, height: 400 });
    expect(left!.gl.width + SPLIT_GAP + right!.gl.width).toBe(800);
  });

  it("gives the remainder to the second pane on an odd width", () => {
    // A rounding leak shows up as an unpainted seam column, which reads as a
    // rendering bug rather than as a gutter.
    const [left, right] = splitPanes("columns", { width: 801, height: 400 });
    expect(left!.gl.width).toBe(399);
    expect(right!.gl.width).toBe(400);
    expect(left!.gl.width + SPLIT_GAP + right!.gl.width).toBe(801);
  });

  it("puts the previous version first — left, and top", () => {
    expect(splitPanes("columns", { width: 800, height: 400 }).map((p) => p.side)).toEqual(["base", "head"]);
    expect(splitPanes("rows", { width: 800, height: 400 }).map((p) => p.side)).toEqual(["base", "head"]);
  });

  it("flips CSS and GL vertical origins for a stacked split", () => {
    // CSS runs top-down and GL bottom-up: the top pane is the one with the
    // *higher* GL y, and getting this backwards silently swaps the two labels.
    const [top, bottom] = splitPanes("rows", { width: 800, height: 400 });
    expect(top!.gl).toEqual({ x: 0, y: 201, width: 800, height: 199 });
    expect(top!.css).toEqual({ x: 0, y: 0, width: 800, height: 199 });
    expect(bottom!.gl).toEqual({ x: 0, y: 0, width: 800, height: 199 });
    expect(bottom!.css).toEqual({ x: 0, y: 201, width: 800, height: 199 });
  });

  it("gives each pane its own aspect", () => {
    const [left] = splitPanes("columns", { width: 800, height: 400 });
    expect(left!.aspect).toBeCloseTo(399 / 400, 6);
    const [top] = splitPanes("rows", { width: 800, height: 400 });
    expect(top!.aspect).toBeCloseTo(800 / 199, 6);
  });

  it("survives a canvas too small to hold a gutter", () => {
    const panes = splitPanes("columns", { width: 1, height: 1 });
    expect(panes).toHaveLength(2);
    for (const pane of panes) expect(pane.gl.width).toBeGreaterThanOrEqual(0);
  });
});

describe("otherSplit", () => {
  it("is the toggle", () => {
    expect(otherSplit("columns")).toBe("rows");
    expect(otherSplit("rows")).toBe("columns");
  });
});

// The gutter is deliberate; unpainted pixels in it are not. three.js clears
// *inside* render(), and gl.clear obeys the scissor box, so two scissored passes
// write the two panes and nothing else. With alpha:false and no preserved
// drawing buffer the strip between them is undefined after a swap — in practice
// the last full-canvas frame before the mode switch, flickering between buffers.
describe("drawSplit — the gutter is painted, not left to the last frame", () => {
  type Call = { op: string; args: number[] };

  const record = (): { calls: Call[]; target: SplitTarget; scissor: boolean[] } => {
    const calls: Call[] = [];
    const scissor: boolean[] = [];
    let on = false;
    const target: SplitTarget = {
      setScissorTest(next): void {
        on = next;
        calls.push({ op: next ? "scissorOn" : "scissorOff", args: [] });
      },
      setScissor(...args): void {
        calls.push({ op: "scissor", args });
      },
      setViewport(...args): void {
        calls.push({ op: "viewport", args });
      },
      clear(): void {
        scissor.push(on);
        calls.push({ op: "clear", args: [] });
      },
    };
    return { calls, target, scissor };
  };

  const size = { width: 800, height: 400 };

  it("clears the whole canvas with the scissor test off, before any pane", () => {
    const { calls, target, scissor } = record();
    drawSplit(target, size, splitPanes("columns", size), () => calls.push({ op: "pane", args: [] }));
    expect(scissor).toEqual([false]); // exactly one clear, and it was unscissored
    const ops = calls.map((c) => c.op);
    expect(ops.indexOf("clear")).toBeLessThan(ops.indexOf("pane"));
    // The clear covers the canvas, not a pane: the gutter is what needs it.
    expect(calls[ops.indexOf("clear") - 1]).toEqual({ op: "viewport", args: [0, 0, 800, 400] });
  });

  it("draws every pane inside its own scissor rect", () => {
    const { calls, target } = record();
    const panes = splitPanes("rows", size);
    drawSplit(target, size, panes, (pane) => calls.push({ op: "pane", args: [pane.gl.x, pane.gl.y] }));
    const scissored = calls.filter((c) => c.op === "scissor").map((c) => c.args);
    expect(scissored).toEqual(panes.map((p) => [p.gl.x, p.gl.y, p.gl.width, p.gl.height]));
    expect(calls.filter((c) => c.op === "pane")).toHaveLength(2);
  });

  it("leaves the scissor test off and the viewport whole", () => {
    // A mode switch back to a single picture reuses this renderer, and a scissor
    // rect left behind would clip the full-canvas frame to one pane.
    const { calls, target } = record();
    drawSplit(target, size, splitPanes("columns", size), () => {});
    expect(calls[calls.length - 2]).toEqual({ op: "scissorOff", args: [] });
    expect(calls[calls.length - 1]).toEqual({ op: "viewport", args: [0, 0, 800, 400] });
  });
});

describe("splitAspect — what a framing has to fit while split", () => {
  it("is a pane's aspect, not the canvas's", () => {
    expect(splitAspect("columns", { width: 800, height: 400 })).toBeCloseTo(399 / 400);
    expect(splitAspect("rows", { width: 800, height: 400 })).toBeCloseTo(800 / 199);
  });

  it("is the narrower pane's when the two differ", () => {
    // 801 wide: the panes are 399 and 400, and the framing must fit the 399.
    expect(splitAspect("columns", { width: 801, height: 400 })).toBeCloseTo(399 / 400);
  });
});

describe("framesOnSwitch — when a presentation switch re-frames the model", () => {
  const single: PaneLayout = { sideBySide: false, split: "columns" };
  const columns: PaneLayout = { sideBySide: true, split: "columns" };
  const rows: PaneLayout = { sideBySide: true, split: "rows" };

  it("frames on entering side-by-side, whichever way it cuts", () => {
    expect(framesOnSwitch(single, columns)).toBe(true);
    expect(framesOnSwitch({ ...single, split: "rows" }, rows)).toBe(true);
  });

  it("frames when the cut turns while split — the panes changed shape", () => {
    expect(framesOnSwitch(columns, rows)).toBe(true);
    expect(framesOnSwitch(rows, columns)).toBe(true);
  });

  it("leaves the camera where the reviewer put it otherwise", () => {
    expect(framesOnSwitch(columns, single)).toBe(false); // leaving: the canvas is the larger picture
    expect(framesOnSwitch(single, single)).toBe(false); // structural ⇄ overlay
    expect(framesOnSwitch(single, { ...single, split: "rows" })).toBe(false); // a cut nobody is looking at
    expect(framesOnSwitch(columns, columns)).toBe(false);
  });
});

// The reported bug, end to end through the pure parts scene-3d.ts wires
// together: open the view in structural, let it fly to the change, switch to
// side-by-side. The camera kept the structural close-up — fitted to the whole
// canvas and aimed at the change — so the panes showed a sliver of each
// version, or nothing, until the reviewer pressed Frame all.
describe("entering side-by-side frames both versions in both panes", () => {
  // Both versions are drawn in the same place, so the scene box holds both.
  const scene = new Box3(new Vector3(-2, 0, -2), new Vector3(2, 2, 2));
  const change = new Box3().setFromCenterAndSize(new Vector3(1.6, 1.8, 1.6), new Vector3(0.3, 0.3, 0.3));

  const corners = (box: Box3): Vector3[] =>
    [0, 1, 2, 3, 4, 5, 6, 7].map(
      (i) =>
        new Vector3(
          i & 1 ? box.max.x : box.min.x,
          i & 2 ? box.max.y : box.min.y,
          i & 4 ? box.max.z : box.min.z,
        ),
    );

  /** Every corner of `box` lands inside every pane, each drawn with its own aspect. */
  const inEveryPane = (
    camera: PerspectiveCamera,
    box: Box3,
    split: SplitOrientation,
    canvas: { width: number; height: number },
  ): boolean => {
    camera.updateMatrixWorld();
    return splitPanes(split, canvas).every((pane) => {
      let inside = true;
      withPaneAspect(camera, pane.aspect, () => {
        for (const corner of corners(box)) {
          const p = corner.project(camera);
          if (Math.abs(p.x) > 1 || Math.abs(p.y) > 1 || Math.abs(p.z) > 1) inside = false;
        }
      });
      return inside;
    });
  };

  /**
   * The mount's camera, as scene-3d.ts builds it: flights fit the picture the
   * current layout draws, the view opens on the model and flies to the change,
   * and a switch re-frames the whole scene when `framesOnSwitch` says so.
   */
  const mount = (canvas: { width: number; height: number }) => {
    const camera = new PerspectiveCamera(50, canvas.width / canvas.height, 0.1, 5000);
    const controls = { target: new Vector3(), update(): void {} };
    let layout: PaneLayout = { sideBySide: false, split: "columns" };
    const flyTo = createFlyTo(camera, controls, () =>
      layout.sideBySide ? splitAspect(layout.split, canvas) : camera.aspect,
    );
    flyTo.snap(scene);
    flyTo.to(change, 0); // the opening flight to the changes, landed
    return {
      camera,
      switchTo(next: PaneLayout): void {
        const reframe = framesOnSwitch(layout, next);
        layout = next;
        if (reframe) flyTo.to(scene, 0);
      },
      frameAll(): void {
        flyTo.to(scene, 0);
      },
    };
  };

  it("the camera structural leaves behind does not show both versions in a pane", () => {
    const canvas = { width: 800, height: 400 };
    const view = mount(canvas);
    expect(inEveryPane(view.camera, scene, "columns", canvas)).toBe(false);
    expect(inEveryPane(view.camera, scene, "rows", canvas)).toBe(false);
  });

  for (const split of ["columns", "rows"] as const) {
    for (const canvas of [
      { width: 800, height: 400 },
      { width: 600, height: 600 },
      { width: 420, height: 640 },
    ]) {
      it(`frames the whole model on entry — ${split}, ${canvas.width}×${canvas.height}`, () => {
        const view = mount(canvas);
        view.switchTo({ sideBySide: true, split });
        expect(inEveryPane(view.camera, scene, split, canvas)).toBe(true);
      });
    }
  }

  it("re-frames for the new panes when the cut turns", () => {
    // Square canvas: stacked panes are wide, side-by-side ones narrow, so a fit
    // for the first overflows the second sideways.
    const canvas = { width: 600, height: 600 };
    const view = mount(canvas);
    view.switchTo({ sideBySide: true, split: "rows" });
    expect(inEveryPane(view.camera, scene, "columns", canvas)).toBe(false); // what turning alone would show
    view.switchTo({ sideBySide: true, split: "columns" });
    expect(inEveryPane(view.camera, scene, "columns", canvas)).toBe(true);
  });

  it("Frame all fits a pane, not the canvas", () => {
    const canvas = { width: 600, height: 600 };
    const view = mount(canvas);
    view.switchTo({ sideBySide: true, split: "columns" });
    view.frameAll();
    expect(inEveryPane(view.camera, scene, "columns", canvas)).toBe(true);
    // A canvas-shaped fit — what Frame all did before — overflows the column.
    const canvasFit = frameBox(scene, view.camera);
    view.camera.position.copy(canvasFit.position);
    view.camera.lookAt(canvasFit.target);
    expect(inEveryPane(view.camera, scene, "columns", canvas)).toBe(false);
  });
});
