// Budgets the 3D view enforces on itself. Pure numbers + predicates so the
// gating is testable and stated in one place instead of inline magic numbers.

/**
 * Largest base blob we'll download and keep resident for the ghost overlay and
 * the A/B blink. Both features hold a *second* full model in memory, so the cap
 * is about the reviewer's machine, not the network: past this size the diff
 * paint on the head model is still shown, and a banner says what was skipped.
 * `BlobRef.size` lets us decide before spending the download.
 */
export const GHOST_BASE_MAX_BYTES = 32 * 1024 * 1024;

/** Human-readable megabytes for banners: 33554432 → "32 MB". */
export function formatMb(bytes: number): string {
  const mb = bytes / (1024 * 1024);
  return `${mb >= 10 ? Math.round(mb) : Math.round(mb * 10) / 10} MB`;
}

/**
 * May we load the base model alongside the head one?
 *
 * This refuses one thing only: a size we *know* to be over the cap. Every other
 * value — absent, zero, negative, NaN — means the host told us nothing useful,
 * and the answer is to try the fetch and report whatever actually happens.
 *
 * Treating zero as "no bytes there" is the tempting reading and it was wrong.
 * A host that simply hasn't filled the field in sends zero, which is
 * indistinguishable from a genuinely empty blob, so the inference silently
 * disabled the ghost overlay, the A/B blink, removed-part ghosts and old-pose
 * motion vectors against a host that was serving both versions perfectly well.
 * Worse, refusing here on a zero size produced the *only* skip with no banner,
 * because the banner names a size and there was no size worth naming — so the
 * one case that most needed an explanation was the one case that gave none.
 *
 * If the bytes really are absent, the fetch says so and that path already
 * reports it honestly. Guessing from a sentinel buys nothing and costs the whole
 * feature.
 */
export function allowGhostBase(size: number | undefined, cap: number = GHOST_BASE_MAX_BYTES): boolean {
  if (size === undefined || !Number.isFinite(size) || size <= 0) return true;
  return size <= cap;
}

/** The banner shown when the base model was skipped for being too large. */
export function ghostBaseSkippedMessage(size: number, cap: number = GHOST_BASE_MAX_BYTES): string {
  return (
    `The previous version is ${formatMb(size)} (over the ${formatMb(cap)} the 3D view keeps in memory), ` +
    `so the ghost overlay, the A/B blink and removed-part ghosts are turned off. ` +
    `Changes on the current version are still painted below.`
  );
}

// ── the point-cloud draw budget (#156) ───────────────────────────────────────

/**
 * Most point-cloud vertices the 3D view draws whole.
 *
 * Point previews are the unbounded case: a scan handler's GLB carries one
 * vertex per point with no ceiling below the 4 GiB the format itself imposes,
 * and #156 measured what a reviewer's machine survives — a 16 M-point preview
 * (a 704 MB GLB) drew on an Intel UHD 630 with the browser peaking at 3.4 GB,
 * and twice that "would not be safe on such a machine". So the budget is that
 * measured figure, as a count of what is actually drawn and not as megabytes of
 * GLB: the same points cost very different bytes depending on which attributes
 * a file carries, and the thing that runs out is memory for vertices.
 *
 * One figure for every device. A renderer cannot ask a browser how much memory
 * it may use, and a guess per device would be a second number to be wrong
 * about; a host that knows better can pass its own budget to `pointPlan`.
 *
 * Meshes are deliberately outside this budget: striding a mesh's vertices
 * leaves its triangles with missing corners, and keeping only the triangles
 * whose corners all survive keeps about one in k³ of them — dust, which reads
 * as corruption rather than as sampling. A mesh preview that big stays on the
 * ladder's rungs below this one.
 */
export const DRAW_POINTS_MAX = 16_000_000;

/** A big count the way people read one: 16000000 → "16 million", 940000 → "940,000". */
export function formatCount(n: number): string {
  if (!Number.isFinite(n) || n <= 0) return "0";
  if (n >= 1_000_000) {
    const m = n / 1_000_000;
    const rounded = m >= 10 ? Math.round(m) : Math.round(m * 10) / 10;
    return `${rounded} million`;
  }
  return `${Math.round(n)}`.replace(/\B(?=(\d{3})+(?!\d))/g, ",");
}

/** What the sampler will do with one file's point cloud. */
export type PointPlan = {
  /**
   * Keep vertex i only when i is a multiple of this. 1 draws everything; the
   * stride is global to the view — head and previous version alike — so an
   * unchanged region is the same points on both sides (#156's overlays).
   */
  stride: number;
  /** Points the sampled view draws: ceil(total / stride). */
  kept: number;
  /** Points the file has. */
  total: number;
};

/**
 * The sample plan for a point count: draw it whole at or under the budget,
 * otherwise keep every `stride`-th point, first point included, so the sample
 * never exceeds the budget and is the same deterministic subset every load —
 * which is what lets base and head be sampled by one stride and stay
 * comparable.
 */
export function pointPlan(total: number, budget: number = DRAW_POINTS_MAX): PointPlan {
  const count = Number.isFinite(total) && total > 0 ? Math.floor(total) : 0;
  if (count <= budget) return { stride: 1, kept: count, total: count };
  const stride = Math.ceil(count / budget);
  return { stride, kept: Math.ceil(count / stride), total: count };
}

/** The banner for a sampled view: the ratio the issue asked the page to say. */
export function pointsSampledMessage(stride: number, budget: number = DRAW_POINTS_MAX): string {
  return (
    `Showing 1 in ${stride} points — this file has more than the ${formatCount(budget)} points ` +
    `this view draws at once. The shape and the change list below are unaffected.`
  );
}
