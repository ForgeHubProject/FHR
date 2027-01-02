import { describe, it, expect } from "vitest";
import {
  allowGhostBase,
  formatMb,
  ghostBaseSkippedMessage,
  GHOST_BASE_MAX_BYTES,
  DRAW_POINTS_MAX,
  formatCount,
  pointPlan,
  pointsSampledMessage,
} from "./limits.js";

describe("ghost-base size gate", () => {
  it("allows a base blob at or under the cap", () => {
    expect(allowGhostBase(1024)).toBe(true);
    expect(allowGhostBase(GHOST_BASE_MAX_BYTES)).toBe(true);
  });

  it("refuses a base blob over the cap", () => {
    expect(allowGhostBase(GHOST_BASE_MAX_BYTES + 1)).toBe(false);
    expect(allowGhostBase(72 * 1024 * 1024)).toBe(false);
  });

  it("allows an unreported size — a host without sizes shouldn't lose the feature", () => {
    expect(allowGhostBase(undefined)).toBe(true);
  });

  // Regression: a host that hasn't filled the size field in sends zero, which is
  // indistinguishable from a genuinely empty blob. Inferring "no bytes there"
  // from it silently disabled the ghost overlay, the blink, removed-part ghosts
  // and old-pose motion vectors against a host serving both versions fine — and
  // because the skip banner names a size, that case was the only skip with no
  // banner at all. A meaningless size must mean "try it and report", not "skip".
  it("allows any size it cannot trust, rather than guessing there are no bytes", () => {
    expect(allowGhostBase(0)).toBe(true);
    expect(allowGhostBase(-1)).toBe(true);
    expect(allowGhostBase(Number.NaN)).toBe(true);
    expect(allowGhostBase(Number.POSITIVE_INFINITY)).toBe(true);
  });

  it("refuses only a size it knows to be over the cap", () => {
    // Every refusal therefore carries a real number, so no skip is ever silent.
    for (const size of [undefined, 0, -1, Number.NaN, 1024, GHOST_BASE_MAX_BYTES]) {
      expect(allowGhostBase(size)).toBe(true);
    }
    expect(allowGhostBase(GHOST_BASE_MAX_BYTES + 1)).toBe(false);
  });

  it("honours a caller-supplied cap", () => {
    expect(allowGhostBase(2048, 1024)).toBe(false);
    expect(allowGhostBase(512, 1024)).toBe(true);
  });

  it("formats megabytes for banners", () => {
    expect(formatMb(32 * 1024 * 1024)).toBe("32 MB");
    expect(formatMb(1.5 * 1024 * 1024)).toBe("1.5 MB");
  });

  it("explains the skip in plain language, with both numbers", () => {
    const msg = ghostBaseSkippedMessage(72 * 1024 * 1024);
    expect(msg).toContain("72 MB");
    expect(msg).toContain("32 MB");
    expect(msg).toContain("A/B blink");
    expect(msg).toContain("still painted");
  });
});

// The point-cloud draw budget (#156): a scan preview over what a reviewer's
// machine survives is drawn from a sample, and the sample's shape is the
// contract every other module leans on — deterministic, stride-first, first
// point kept, never over budget.
describe("point-cloud draw budget", () => {
  it("draws a cloud at or under the budget whole", () => {
    expect(pointPlan(1)).toEqual({ stride: 1, kept: 1, total: 1 });
    expect(pointPlan(DRAW_POINTS_MAX)).toEqual({ stride: 1, kept: DRAW_POINTS_MAX, total: DRAW_POINTS_MAX });
  });

  it("strides a cloud over the budget down to it", () => {
    // The 16 M-point pair from the issue drew safely; the 107 M-point scan of
    // ForgeHubProject/ForgeHub#357 would be a 4.7 GB preview — 7 points, 1 kept.
    const plan = pointPlan(DRAW_POINTS_MAX + 1);
    expect(plan.stride).toBe(Math.ceil((DRAW_POINTS_MAX + 1) / DRAW_POINTS_MAX));
    expect(plan.kept).toBeLessThanOrEqual(DRAW_POINTS_MAX);
    expect(plan.total).toBe(DRAW_POINTS_MAX + 1);
  });

  it("never samples past the budget however the count divides", () => {
    for (const total of [DRAW_POINTS_MAX + 1, 107_000_000, 180_000_000, 3 * DRAW_POINTS_MAX + 7]) {
      const plan = pointPlan(total);
      expect(plan.stride).toBeGreaterThan(1);
      expect(plan.kept).toBeLessThanOrEqual(DRAW_POINTS_MAX);
      expect(plan.kept).toBe(Math.ceil(plan.total / plan.stride));
    }
    // A count under the budget is not a sample at all — stride 1, even when it
    // divides awkwardly (33 across a budget of 4 would tempt a stride of 9).
    expect(pointPlan(33, 16_000_000)).toEqual({ stride: 1, kept: 33, total: 33 });
  });

  it("keeps the first point, so a one-point remnant of any cloud still draws", () => {
    const plan = pointPlan(33, 4);
    expect(plan.stride).toBe(9); // ceil(33/4)
    expect(plan.kept).toBe(4); // 0, 9, 18, 27
  });

  it("treats a count it cannot trust as an empty cloud, not an error", () => {
    for (const garbage of [Number.NaN, 0, -5, Number.POSITIVE_INFINITY]) {
      expect(pointPlan(garbage)).toEqual({ stride: 1, kept: 0, total: 0 });
    }
    expect(pointPlan(10.9).total).toBe(10); // a fractional count is floored, not rounded up
  });

  it("honours a caller-supplied budget", () => {
    expect(pointPlan(10, 10)).toEqual({ stride: 1, kept: 10, total: 10 });
    expect(pointPlan(11, 10).stride).toBe(2);
    expect(pointPlan(11, 10).kept).toBe(6); // ceil(11/2)
  });

  it("says the ratio the reviewer is looking at", () => {
    const msg = pointsSampledMessage(7);
    expect(msg).toContain("1 in 7 points");
    expect(msg).toContain("16 million");
    expect(msg).toContain("change list");
  });

  it("reads a big count the way people do", () => {
    expect(formatCount(16_000_000)).toBe("16 million");
    expect(formatCount(4_700_000)).toBe("4.7 million");
    expect(formatCount(107_000_000)).toBe("107 million");
    expect(formatCount(940_000)).toBe("940,000");
    expect(formatCount(1)).toBe("1");
    expect(formatCount(0)).toBe("0");
  });
});
