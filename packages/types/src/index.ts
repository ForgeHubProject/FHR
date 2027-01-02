// ─── Wire format (mirrors forge/internal/handler/handler.go) ─────────────────

/**
 * "renamed" and "reparented" are additive: `fhrVersion` stays 1, and consumers
 * are required to carry a kind they do not recognise rather than drop it (see
 * the SDK's `countKinds`), so a renderer built before these kinds existed still
 * counts and shows them. A renamed change's label and path use the entity's
 * *new* name, with `before`/`after` carrying old → new; anything else that
 * changed at the same time hangs off it as a child. A reparented change (#42)
 * is one node that kept its identity and moved to a different parent:
 * `before`/`after` carry the old/new parent KEY (`after` plus the pairing
 * evidence), and the pre-existing `<node>/parent` child row is kept underneath
 * as carry-through for older consumers. A pair that is both renamed and
 * reparented reports as `renamed` with the parent row under it — one change.
 */
export type ChangeKind = "added" | "removed" | "modified" | "renamed" | "reparented";

export type DiffChange = {
  path: string;
  kind: ChangeKind;
  /** Human-readable label, e.g. "Armature bone: spine_01" */
  label?: string;
  before?: unknown;
  after?: unknown;
  /** Nested changes for hierarchical formats */
  children?: DiffChange[];
};

export type StructuredDiff = {
  version: "1.0";
  /** Handler id that produced this diff, e.g. "gltf-scene" */
  format: string;
  changes: DiffChange[];
};

export type SemanticConflict = {
  /** Semantic path, e.g. "nodes[2].translation" */
  path: string;
  ours: unknown;
  theirs: unknown;
};

export type ConflictInfo = {
  conflicts: SemanticConflict[];
};

export type MergeResult = {
  blob: Buffer;
  conflicts?: ConflictInfo;
};

// ─── Backend handler contract ─────────────────────────────────────────────────
// Implemented by each handler package (handler-gltf-scene, handler-plain-text, …)
// Used by: ForgeHub API (direct import or WASM), Forge CLI (subprocess protocol)

export type HandlerCapabilities = {
  semanticCompare: boolean;
  semanticMerge: boolean;
  /** Answers `import`: converts the format to a GLB, the 3D family's pivot. */
  import?: boolean;
  /** Answers `export`: writes a GLB out as the format (SPEC §7). */
  export?: boolean;
};

export type IngestInput = {
  repoId: string;
  sourceFile: string;
  utf8Text: string;
  label: string | null;
  gitCommitSha: string | null;
};

export interface ArtifactHandler {
  /** Unique identifier. Must match the handler name in manifest.toml. */
  readonly id: string;
  readonly capabilities: HandlerCapabilities;

  /** Return true if this handler should process the given file path. */
  matchesPath(path: string): boolean;

  /** Ingest a raw file into ForgeHub's canonical intermediate representation. */
  ingestFromUtf8Text(input: IngestInput): Promise<string>;

  /** Produce a structured semantic diff between two raw file blobs. */
  diff(base: Buffer, head: Buffer): Promise<StructuredDiff>;

  /**
   * Attempt a 3-way semantic merge.
   * Omit (or return conflicts) if format cannot merge cleanly.
   * ForgeHub falls back to blob pick if this is not implemented.
   */
  merge?(base: Buffer, ours: Buffer, theirs: Buffer): Promise<MergeResult>;
}

// ─── Frontend renderer contract ───────────────────────────────────────────────
// Implemented by each renderer package (renderer-gltf-scene, renderer-plain-text, …)
// Used by: ForgeHub web (loaded via Module Federation or iframe postMessage)

import type { ComponentType } from "react";

export type Snapshot = {
  id: string;
  commitSha: string;
  filePath: string;
  /** Raw file content, base64-encoded */
  content: string;
  /** Parsed intermediate representation (format-specific, from ingestFromUtf8Text) */
  entities: unknown;
};

/** 1. Single-file viewer — blob page, commit page */
export type SnapshotRendererProps = {
  snapshot: Snapshot;
};

/** 2. Diff view — compare page, PR diff */
export type DiffRendererProps = {
  baseSnapshot: Snapshot;
  targetSnapshot: Snapshot;
  diffResult: StructuredDiff;
  selectedChangeId?: string;
  onSelectChange: (id: string | null) => void;
};

/** 3. Conflict resolution UI — PR merge page */
export type MergeResolverProps = {
  baseSnapshot: Snapshot;
  oursSnapshot: Snapshot;
  theirsSnapshot: Snapshot;
  diffResult: StructuredDiff;
  onResolve: (entityId: string, field: string | null, side: "base" | "incoming") => void;
};

/** Props passed to optional extended full-page routes (ceiling) */
export type ExtendedRouteProps = {
  /** Caller's auth token for API calls back to ForgeHub */
  token: string;
  repo: { owner: string; name: string };
  currentRef: string;
  filePath: string;
};

export type ExtendedRoute = {
  /**
   * Path pattern relative to /:owner/:repo/
   * e.g. "3d-workspace/:ref/*filePath"
   * ForgeHub mounts it at /:owner/:repo/3d-workspace/...
   */
  path: string;
  component: ComponentType<ExtendedRouteProps>;
  /** Tab label shown in ForgeHub navigation */
  label?: string;
};

/**
 * The default export of every renderer bundle (renderer.js).
 * ForgeHub imports this to wire up renderers for a file extension.
 */
export interface FHRManifest {
  /** Must match ArtifactHandler.id and the handler name in manifest.toml */
  handlerId: string;
  extensions: string[];
  renderers: {
    snapshot: ComponentType<SnapshotRendererProps>;
    diff: ComponentType<DiffRendererProps>;
    mergeResolver: ComponentType<MergeResolverProps>;
  };
  /** Optional extended pages (ceiling). Omit if not needed. */
  routes?: ExtendedRoute[];
}

// ─── Renderer mount() contract (framework-agnostic bundle boundary) ───────────
// See SPEC-RENDERING.md §2. Where FHRManifest above is the *authoring* floor
// (React components), a built renderer.js bundle's default export is a
// RendererBundle: consumers (ForgeHub web, forge's local `--web` shell) call
// mount() without needing to know the bundle uses React — or anything — inside.
//
// The key difference from the FHRManifest floor: mount() consumes a
// StructuredDiff plus raw blob references, which are available in *every*
// compute tier (server, in-browser WASM, or local forge). The floor's
// Snapshot-shaped props assume server-side ingestion and stay ForgeHub-only.

export type RendererMode = "view" | "diff" | "merge";

/** A blob the consumer serves (same-origin URL) plus its byte size, so a host
 *  can show honest download costs before choosing a client-side tier. */
export type BlobRef = { url: string; size: number };

export type RendererBlobs = {
  base?: BlobRef;
  head?: BlobRef;
  ours?: BlobRef;
  theirs?: BlobRef;
};

/** Events a renderer emits back to its host. */
export type RendererEvent =
  | { type: "select"; changePath: string | null }
  /** The viewer switched to the declared view whose id is `id` (#88). */
  | { type: "view"; id: string }
  /** A merge resolution the renderer produced, as a base64-encoded blob. */
  | { type: "resolved"; blobBase64: string }
  | { type: "error"; message: string };

export type MountProps = {
  mode: RendererMode;
  /** The semantic diff — produced by any tier; the renderer does not care which. */
  diff?: StructuredDiff;
  /** Raw blob references, served same-origin by the consumer. */
  blobs?: RendererBlobs;
  /**
   * The view to open in: the `id` of one of the bundle's declared
   * `RendererView`s (#88). The inbound half of the view round trip whose
   * outbound half is `RendererEvent.view`: a host remembering the user's choice
   * per format pushes it back in here, and the renderer opens there instead of
   * on its own default. Undefined means "no remembered choice" — the renderer
   * opens on whatever its default is. A view id the bundle does not declare is
   * ignored, the same way an unknown `view` URL falls back: the bundle opens on
   * its default rather than an empty panel.
   */
  view?: string;
  /**
   * The same sides as `blobs`, converted by the handler's optional `preview`
   * call (SPEC.md §7) into what a browser can draw — for the 3D family, a GLB
   * whose element names are the names the diff's change paths address. Present
   * only when the handler declares a preview and the host computed it (on
   * demand, cached by blob id + handler build — never stored beside the file).
   *
   * A renderer for such a format draws these and keeps `blobs` for anything
   * that needs the original bytes. Absent means no preview is available here,
   * and the renderer MUST degrade to what it can show without one.
   */
  previews?: RendererBlobs;
  theme?: "light" | "dark";
  /**
   * The change the host wants selected, as a `DiffChange.path`. The inbound half
   * of the selection round trip whose outbound half is `RendererEvent.select`:
   * a host that highlights a row in its own UI pushes the same key back in here,
   * and the renderer highlights it (and, for a 3D renderer, frames it).
   * Undefined means "the host isn't driving selection"; null means "nothing".
   */
  selectedChangePath?: string | null;
  /**
   * What the handler that produced `diff` declares about itself — the same
   * `capabilities` object it exposes on `ArtifactHandler`, surfaced to the
   * renderer so a presentation can be chosen honestly.
   *
   * The one that matters today is `semanticCompare`. A renderer with several
   * presentations (SPEC-RENDERING §2e) opens on a structural one when semantic
   * comparison is meaningful for this format, and on a see-for-yourself one
   * (side-by-side) when it is not — instead of showing a structural diff that
   * says "everything changed" because the topology was regenerated.
   *
   * Optional, and a renderer MUST have a sensible default without it: a host
   * that doesn't plumb the handler's declaration through is not an error.
   */
  capabilities?: HandlerCapabilities;
  /** Host callback for renderer-emitted events (selection, resolution, error). */
  onEvent?: (e: RendererEvent) => void;
};

/** Live handle returned by mount(); lets the host push new props or tear down. */
export type RendererInstance = {
  update(props: MountProps): void;
  unmount(): void;
};

/**
 * One view a renderer bundle offers of a format (#88) — one position on the
 * picker a host draws from what the bundle declares. Views that share the
 * loaded model, camera and selection stay inside one bundle (a separate bundle
 * per 3D view would reload three.js and the model on every switch, and lose
 * the camera and the selection); genuinely different views are sibling
 * renderers, each declaring its own.
 *
 * The ids are the renderer's own vocabulary — there is no fixed ladder at the
 * contract level, because the ladder's rungs are format-shaped (SPEC-RENDERING
 * §2e's presentations are one renderer's answer). A host only ever echoes ids
 * back.
 */
export type RendererView = {
  /** Opaque to the host; stable across builds of the same renderer. */
  readonly id: string;
  /** What the picker shows. The renderer's own wording, untranslated. */
  readonly label: string;
  /**
   * What this view needs, in SPEC-RENDERING §2e's vocabulary, so a host can
   * grey a view whose inputs are missing instead of mounting it to a banner:
   * "both" — both revisions resident (overlay, side-by-side, deviation);
   * "single" — the current revision alone (the structural view, the image);
   * "frame" — both revisions in one shared coordinate frame.
   * Absent means "single": the safe reading of an undeclared need.
   */
  readonly needs?: "both" | "single" | "frame";
};

/** The default export of every built renderer.js bundle. */
export interface RendererBundle {
  /** Contract version this bundle targets. Bump on breaking mount() changes. */
  readonly fhrVersion: 1;
  /** Must match ArtifactHandler.id and the handler name in manifest.toml. */
  readonly handlerId: string;
  readonly extensions: string[];
  /** Content-hash build this bundle was released under (matches binary + wasm). */
  readonly build?: string;
  /**
   * The modes this bundle draws itself (SPEC-RENDERING §2b). Absent means all
   * three, which is what every bundle built before the field meant. A host
   * SHOULD show a mode the bundle does not list with its own viewer: a renderer
   * that only draws diffs leaves a single text file to the host's code view.
   * A bundle mounted in an unlisted `view` anyway shows the file's text, never
   * an empty panel.
   */
  readonly modes?: readonly RendererMode[];
  /**
   * The views this bundle offers, in picker order (#88). Each is one way to
   * show the format that the bundle can open on demand — `MountProps.view`
   * names one, and `RendererEvent.view` reports the viewer switching. Absent
   * means the bundle declares nothing beyond itself: it renders one picture
   * whatever the host asks, and a host that predates the field loses nothing.
   * A view a host cannot honour (its inputs are missing, or its id is unknown
   * to this build) is simply not opened; the bundle's own default stands.
   *
   * This is additive — `fhrVersion` stays 1, and the picker entries are the
   * only observable difference for a host that reads it.
   */
  readonly views?: readonly RendererView[];
  mount(el: HTMLElement, props: MountProps): RendererInstance;
}
