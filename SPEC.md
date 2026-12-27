# FHR — Forge Handler Repository Specification

> Version: 1.3 · Status: Draft

This document is the authoritative specification for the FHR ecosystem. It covers the full contract between Forge (the CLI), ForgeHub (the web platform), and FHR packages (format handler + renderer bundles).

---

## Table of Contents

1. [Overview](#1-overview)
2. [Ecosystem Architecture](#2-ecosystem-architecture)
3. [FHR Package Structure](#3-fhr-package-structure)
4. [Source Manifest Schema](#4-source-manifest-schema)
5. [`.forge-formats` File Format](#5-forge-formats-file-format)
6. [Forge CLI — Source & Format Commands](#6-forge-cli--source--format-commands)
7. [Backend Handler Contract](#7-backend-handler-contract)
8. [Frontend Renderer Contract](#8-frontend-renderer-contract)
9. [FHRManifest & ForgeHub Loading](#9-fhrmanifest--forgehub-loading)
10. [Handler Loading at Runtime](#10-handler-loading-at-runtime)
11. [Versioning Scheme](#11-versioning-scheme)
12. [fhr-official Bootstrap & Migration](#12-fhr-official-bootstrap--migration)
13. [Publishing a New Handler](#13-publishing-a-new-handler)
14. [Open Questions](#14-open-questions)

---

## 1. Overview

FHR (Forge Handler Repository) is the package registry layer of the Forge ecosystem. It plays the same role that npm registries play for JavaScript packages, or Homebrew taps play for macOS tools — but for **format handlers**: the code that teaches Forge and ForgeHub how to semantically diff, merge, and render hardware artifacts.

The three-repo ecosystem:

| Repo | Role | Analogy |
|------|------|-------- |
| **Forge** | CLI version control tool | git |
| **ForgeHub** | Web collaboration platform | GitHub |
| **FHR** | Handler + renderer registry | npm registry / Homebrew tap |

The pipeline:

```
FHR ──────────────────▶ Forge ──────────────────▶ ForgeHub
(package registry)      (git-like VCS,             (web showcase,
                         pulls + runs FHR            displays what
                         handlers)                   Forge produced)
```

An FHR is an HTTP endpoint that publishes a source manifest listing which file extensions it supports and which handler versions are available. Any server that serves this manifest is a valid FHR — including a GitHub repo with a static TOML file and release assets.

### What is NOT in scope

- **Domain groupings** — there is no domain abstraction. Extensions map directly to handlers. Predefined extension sets will be addressed as user-facing **presets** in a future version (a named `.forge-formats` template applied in one command).
- **`.forge/handlers`** — deprecated before implementation. `.forge-formats` is the single per-repo format declaration file.
- **`forge domain` commands** — removed. `forge source` and `forge formats` cover all use cases.

---

## 2. Ecosystem Architecture

```
┌──────────────────────────────────────────────────────────────────┐
│  Repository                                                      │
│  .forge-formats  ←── which extensions this repo cares about     │
└────────────────────────────┬─────────────────────────────────────┘
                             │
            ┌────────────────▼────────────────────┐
            │            Forge CLI                 │
            │   forge source · forge formats       │
            └──────┬──────────────────┬────────────┘
                   │                  │
       reads       │                  │  fetches manifests
                   ▼                  ▼
            sources.list        FHR endpoints
            (~/.forge/          (HTTP servers serving
            sources.list)        manifest.toml)
                   │
       ┌───────────▼──────────────────────────┐
       │         Handler Registry              │
       │  extension → handler binary/WASM      │
       │  downloads on first use, caches       │
       └──────────────────────────────────────┘

┌──────────────────────────────────────────────────────────────────┐
│  ForgeHub (web)                                                  │
│  loads FHRManifest (JS/ESM) → mounts SnapshotRenderer,          │
│  DiffRenderer, MergeResolver per file extension                  │
└──────────────────────────────────────────────────────────────────┘
```

**Built-in handler:** `plain-text` is compiled into Forge and is always available as the catch-all fallback. It never needs to be fetched from FHR.

---

## 3. FHR Package Structure

An FHR author publishes **two artifacts** per handler release:

### 3a. Backend handler

Used by the Forge CLI and ForgeHub API. Distributed as:
- **Native binaries** (`forge-handler-<name>_<os>-<arch>`) for the Forge CLI subprocess protocol
- A **WASM module** (`forge-handler-<name>.wasm`) for ForgeHub API server-side execution

Both implement the same stdin/stdout JSON protocol (§7). The backend can be written in **any language**.

### 3b. Frontend renderer

Used by ForgeHub web. Distributed as:
- An **ES module bundle** (`renderer.js`) exporting an `FHRManifest` object (§9)

Must be TypeScript + React — it runs in the browser.

### 3c. Source manifest

A TOML file served at a stable URL, listing extensions and asset download paths (§4).

**Minimal FHR layout:**

```
my-fhr/
├── manifest.toml
├── handlers/
│   └── gltf-scene/1.0.0/
│       ├── forge-handler-gltf-scene_linux-amd64
│       ├── forge-handler-gltf-scene_darwin-arm64
│       ├── forge-handler-gltf-scene_windows-amd64.exe
│       └── forge-handler-gltf-scene.wasm
└── renderers/
    └── gltf-scene/1.0.0/
        └── renderer.js
```

---

## 4. Source Manifest Schema

Forge fetches and caches this on `forge source update` (or on first use of `--source <url>`).

```toml
# Required
name    = "fhr-official"
url     = "https://fhr.forge.io"   # base URL; asset paths are relative to this
version = "1.0"

# Optional
description = "Official Forge Handler Repository"
maintainer  = "ForgeHub Project"

# Flat extension → handler mapping. No domain groupings.
[formats]
".gltf"  = { handler = "gltf-scene", version = "1.0.0" }
".glb"   = { handler = "gltf-scene", version = "1.0.0" }
".obj"   = { handler = "obj-scene",  version = "1.0.0" }
".blend" = { handler = "blender",    version = "1.0.0" }
# plain-text extensions are not listed here — handled by Forge's built-in.

# Asset download paths (relative to `url`).
[assets.handlers."gltf-scene"."1.0.0"]
"linux-amd64"   = "handlers/gltf-scene/1.0.0/forge-handler-gltf-scene_linux-amd64"
"darwin-amd64"  = "handlers/gltf-scene/1.0.0/forge-handler-gltf-scene_darwin-amd64"
"darwin-arm64"  = "handlers/gltf-scene/1.0.0/forge-handler-gltf-scene_darwin-arm64"
"windows-amd64" = "handlers/gltf-scene/1.0.0/forge-handler-gltf-scene_windows-amd64.exe"
"wasm-fhr1"     = "handlers/gltf-scene/1.0.0/forge-handler-gltf-scene.fhr1.wasm"

[assets.renderers."gltf-scene"."1.0.0"]
"esm" = "renderers/gltf-scene/1.0.0/renderer.js"
```

**Rules:**
- Extensions map directly to handlers — flat, no hierarchy.
- If two sources claim the same extension, Forge warns and requires `--source` or `forge formats pin` to resolve.
- `plain-text` is never listed; it is built into Forge.

---

## 5. `.forge-formats` File Format

`.forge-formats` is committed to the repo root. It is the single declaration of which extensions Forge applies semantic handling to.

```toml
# .forge-formats

[include]
# Resolve a handler from the default source (fhr-official).
".gltf"  = {}
".glb"   = {}
# Pinned to a specific source name.
".blend" = { source = "fhr-official" }
# Pinned to a raw source URL (uncommon — prefer a named source).
".hip"   = { source = "https://forge.sidefx.com/manifest.toml" }

[ignore]
# Track as opaque blob — no handler, no prompt, blob view only.
".tif"   = {}
".tmp"   = {}
```

### Classification rules

| State | Tracked by Git | Handler resolved | Prompt shown |
|-------|---------------|------------------|--------------|
| `[include]` | yes | yes | no |
| `[ignore]` | yes | no | no |
| unregistered | yes | no | yes — classify or skip |

- **Text-based files** are handled by the built-in `plain-text` handler — no entry needed.
- **Unregistered binary files** prompt: `[a]dd to include / [i]gnore / [s]kip`.
- `[include]` with no handler found → warning at `forge formats status`, blob view fallback.
- Two sources, no pin → conflict warning until resolved.

### Presets (future)

Predefined named templates (e.g. a "3D repo starter") will be introduced as **presets** in a future version. A preset expands to explicit extension entries in `.forge-formats`. This replaces the domain shorthand concept while keeping the file flat and readable.

---

## 6. Forge CLI — Source & Format Commands

### `forge source` — manages `~/.forge/sources.list`

```
forge source add <url> [--name <name>]
```
Fetches the manifest at `<url>`, validates it, and appends it to `sources.list`.
- `--name <name>` — override the source name from the manifest. Useful when the manifest's `name` field would conflict with an existing source, or when you want a shorter local alias.
- If omitted, the name is taken from the manifest's `name` field.
- Warns immediately if any extension in the new source conflicts with an already-configured source.

```
forge source remove <name>
```
Removes the named source. Does not uninstall already-downloaded handlers.

```
forge source list
```
Prints all configured sources with their URL, last-fetched timestamp, and advertised extensions.

```
forge source update [--source <name>]
```
Re-fetches source manifests and updates the local cache. Does not download handler binaries.
- `--source <name>` — update only the named source. If omitted, updates all.

**`~/.forge/sources.list` format:**
```toml
[[source]]
name = "fhr-official"
url  = "https://fhr.forge.io/manifest.toml"

[[source]]
name = "community-blend"
url  = "https://handlers.blendercommunity.org/manifest.toml"
```

---

### `forge formats` — manages `.forge-formats` in the current repo

```
forge formats add <extension> [--source <name-or-url>]
```
Adds the extension to `[include]` in `.forge-formats`.
- `--source <name>` — resolve the handler from this named source (must be in `sources.list`). Written as `source = "<name>"` in `.forge-formats`.
- `--source <url>` — resolve from a raw manifest URL. Forge fetches the manifest on the fly (without permanently adding it to `sources.list`), finds the handler, and writes `source = "<url>"` in `.forge-formats`. Other users who clone the repo and run `forge formats status` will see the URL and can add it to their own `sources.list` if they want.
- If `--source` is omitted, Forge resolves from `fhr-official` by default. If `fhr-official` is not configured, Forge errors with an install hint.
- Warns if two sources both claim the extension and no `--source` flag was given.

```bash
# Examples
forge formats add .gltf                                  # from fhr-official (default)
forge formats add .blend --source fhr-official           # explicit source name
forge formats add .blend --source community-blend        # another registered source
forge formats add .hip   --source https://forge.sidefx.com/manifest.toml  # raw URL
```

```
forge formats ignore <extension>
```
Adds the extension to `[ignore]`.

```
forge formats pin <extension> --source <name-or-url>
```
Sets (or updates) the `source` field on an existing `[include]` entry. Use this to resolve a conflict after the fact, or to switch a pinned extension to a different source.
- `--source` is required for `pin`.
- Errors if the extension is not already in `[include]` or if the given source does not claim it.

```
forge formats remove <extension>
```
Removes the extension from whichever section it is in (`[include]` or `[ignore]`). Does not uninstall the handler binary.

```
forge formats status
```
Prints every extension detected in the working tree and its resolution state:

```
Extension   State           Handler              Source
─────────────────────────────────────────────────────────────────────
.gltf       resolved        gltf-scene@1.0.0     fhr-official
.blend      resolved        blender@1.0.0        fhr-official  [pinned]
.hip        resolved        houdini@2.1.0        https://forge.sidefx.com/manifest.toml  [pinned]
.fbx        warning         —                    —  (no handler in any source)
.tif        ignored
.llm        unregistered                              (run: forge formats add .llm)
```

**Augmented `forge status` output when warnings exist:**
```
Warnings:
  .blend  → 2 sources claim this extension (fhr-official, community-blend)
             run: forge formats pin .blend --source <name>
  .fbx    → in [include] but no handler found in any source
             run: forge source update  or  forge source add <url>
```

---

## 7. Backend Handler Contract

All backend handlers implement the same contract regardless of language. Expressed as TypeScript for ForgeHub API (direct import or WASM) and as a stdin/stdout JSON protocol for the Forge CLI.

### TypeScript interface (ForgeHub API)

```ts
type IngestInput = {
  repoId: string;
  sourceFile: string;
  utf8Text: string;
  label: string | null;
  gitCommitSha: string | null;
};

type MergeResult = {
  blob: Buffer;
  conflicts?: ConflictInfo;
};

type ConflictInfo = {
  conflicts: SemanticConflict[];
};

type SemanticConflict = {
  path: string;   // e.g. "nodes/Cube.001/translation" — see "Change paths" below
  ours: unknown;
  theirs: unknown;
};

interface ArtifactHandler {
  readonly id: string;   // matches handler name in manifest.toml
  readonly capabilities: { semanticCompare: boolean; semanticMerge: boolean };
  matchesPath(path: string): boolean;
  ingestFromUtf8Text(input: IngestInput): Promise<string>;
  diff(base: Buffer, head: Buffer): Promise<StructuredDiff>;
  merge?(base: Buffer, ours: Buffer, theirs: Buffer): Promise<MergeResult>;
}
```

### `StructuredDiff` wire format

```ts
type DiffChange = {
  path: string;
  kind: "added" | "removed" | "modified" | "renamed" | "reparented";
  label?: string;
  before?: unknown;
  after?: unknown;
  children?: DiffChange[];
};

type StructuredDiff = {
  version: "1.0";
  format: string;   // handler id, e.g. "gltf-scene"
  changes: DiffChange[];
};
```

**`renamed`** — one entity that kept its identity and changed its name. `path` and `label` use the entity's **new** name (a consumer selecting by path is always addressing the file in front of it); `before` is the bare old name and `after` the new name plus the evidence the handler matched on, e.g. `Fender (matched by content, ~91% similar)`. Anything else that changed at the same time hangs off it as a child, so a rename plus a move is one change with the move under it.

**`reparented`** — one node that kept its identity and moved to a different parent (#42). `path` and `label` use the node's own (head) key; `before` is the old parent's **key** in the base file and `after` the new parent's key in the head file, plus the pairing evidence when the pair was made by a non-trivial tier (the same parenthetical convention as `renamed`, e.g. `Door_L (matched by structure)`) — parent keys, not bare names, matching what the existing `parent` child row prints. It **wraps** that row rather than replacing it: the `nodes/X/parent` child (kind `modified`, before/after = old/new parent key) stays underneath, so a consumer that predates the kind still sees the move. Precedence follows `renamed`'s rule that a rename plus a move is one change: when the pair is also a rename, the node-level kind stays `renamed` and the parent row hangs under it — `reparented` is emitted only when the name did not change. Any other simultaneous property changes hang under the `reparented` row as children. Nodes only: materials, meshes and animations have no parent.

**`path` identifies one change.** No two changes in a diff share a path, and a consumer may key on it. Renames make that worth stating, because they break the assumption that a name identifies an element across a pair of revisions: the previous version's `Wheel` can be deleted while an unrelated element is renamed *to* `Wheel`, which is two changes about two different objects that a name-keyed consumer would merge — losing the deletion. A handler whose two sides collide on a key disambiguates the **base-side** one (`nodes/Wheel#1`, the same `#` disambiguator duplicate names take) and leaves `label` as the element's key in its own file, so a label still resolves against the revision its change is about.

`ChangeKind` is an **open** union in practice: it may gain members without a `version` or `fhrVersion` bump, and consumers must carry a kind they do not recognise rather than drop it (count it in summaries, render it with a neutral marker). The `@fhr/renderer-sdk` change tree does exactly this, which is why `renamed` needed no SDK change to appear in a summary bar.

### Change paths — the `/`-separated scheme

Every `DiffChange.path` and `SemanticConflict.path` is one string naming the thing that changed, fully qualified from the document root down to the changed property. The reference handler (`packages/handler-gltf-scene`) writes them as segments joined by `/`:

```
nodes/Mirror_L/translation
materials/Paint/baseColorTexture
animations/Spin/channels/0/output
```

A segment is a **human-meaningful key**, not an offset into a parse tree: a collection name (`nodes`), then an element's key in the *head* document — its name (`Mirror_L`), the `#`-disambiguated form when two elements share one (`Wheel#1`), or a synthetic index key when the element has no name at all (`node[3]`) — then a property, or a positional index where the format itself is positional (`channels/0`, `primitives/0`).

**Escaping is minimal by design.** Within a segment exactly two characters are percent-escaped — `%` → `%25` and `/` → `%2F` — and nothing else. `.` in particular is left alone, and that is the point: glTF names are free-form UTF-8 in which a dot is ubiquitous (Blender emits `Cube.001`), so the `.` separator this handler started with made the commonest name in the wild unparseable (#41). A name that genuinely contains a slash survives as `nodes/rig%2Fhand`, and `%` is escaped only because it is the escape character. The path is the machine key; `label` always carries the raw, unescaped name, so no UI ever displays an escaped form.

**A path is an opaque, stable identifier — not a parseable tree.** It has exactly two jobs: it identifies one change within one diff (above), and it is the selection key in both directions across the renderer boundary — `RendererEvent.select` outbound, `MountProps.selectedChangePath` inbound ([SPEC-RENDERING §2](./SPEC-RENDERING.md)). Hierarchy on the wire is carried by `children`, never by the path string, so a **generic** consumer groups and keys on paths and must not split them: `@fhr/renderer-sdk`'s change tree treats a path as an opaque string and takes its shape from `children` alone. A renderer MAY read structure out of a path when it ships *with* the handler that wrote it — backend and frontend are versioned together per release (§11), which makes the scheme an internal detail of that one pair rather than a cross-handler contract. `renderer-gltf-scene`'s `change-path.ts` does exactly that, to turn a picked 3D node back into the same selection key the handler emitted.

**Flat dotted paths stay conformant.** A simple structured-data handler (json, yaml, toml) that emits `servers.0.port` conforms and needs no migration: its key space is flat, its keys cannot contain the separator, and nothing walks the string. The requirements on any scheme are only the ones above — unique within a diff, stable across runs over the same pair of blobs, and the same key the paired renderer selects on. Handlers for **hierarchical formats, or for any format whose names are free-form**, SHOULD use the `/`-scheme: it is the one that survives a name containing the separator, and it is what a reviewer reads in a change list.

### Stable entity identity — the `fhr_uid` convention

Resolves [#47](https://github.com/ForgeHubProject/FHR/issues/47).

Many artifact formats have **no identity mechanism**: elements are addressed by array index, and a `name` is optional, non-unique, and routinely rewritten by pipeline tools. Matching purely on name means the commonest edit in a review — renaming something — reads as one element deleted and an unrelated one added. glTF is the case in hand: Khronos acknowledges the gap ([glTF#2337](https://github.com/KhronosGroup/glTF/issues/2337), [#1713](https://github.com/KhronosGroup/glTF/issues/1713)), and the glTF 2.1 proposal ([#2585](https://github.com/KhronosGroup/glTF/issues/2585)) lists an unshipped "Unique IDs" explainer.

**The convention.** An entity may carry an opaque, stable identifier under its format's free-form annotation slot. For glTF that is `extras`:

```json
{ "name": "Fender", "mesh": 2, "extras": { "fhr_uid": "b6f1c2e4-8a1d-4c93-9f0e-2d7a5c1b8e30" } }
```

| | |
|---|---|
| **Key** | `fhr_uid`, directly under `extras`. Applies to nodes, meshes and materials today; animations are the same idea and follow. |
| **Value** | An opaque non-empty string. A UUIDv4 is the recommended shape, but nothing reads into it — handlers compare for equality and nothing else. Anything that is not a non-empty string is not an id (`extras` is author data, and a number under this key is someone else's field that happens to collide). |
| **Lifecycle** | Written **once**, when the entity is created, and never regenerated on edit — that is the whole property. Renaming, moving, re-parenting, re-meshing, re-exporting must all leave it alone. A clone must get a **new** id; reusing one is the documented BIM failure mode. |
| **Who writes it** | Authoring tools and stamping utilities, not FHR handlers. A handler **reads** ids and never invents, rewrites or removes one — a diff must not mutate the thing it is comparing. Blender round-trips custom properties through glTF `extras` on both export and import, so an authored id survives the standard pipeline with no exporter changes. |
| **Scope** | Unique within one file. Ids are not expected to be globally unique or to survive a re-author from scratch. |

**How it is used.** Ids are the first tier of a cascade, strongest evidence first: **id → name → exact content → scored content → structure → array position**. Same id + different name is a rename, never a delete plus an add. Nothing depends on ids being present: a document with none matches on name, and then on content. The name tier applies only to elements that *have* a name — a synthetic index key (`node[3]`) is a position, not a name, and matching on it is what made one insertion falsely “modify” every unnamed element after it (#42). Unnamed leftovers pair instead on content: exactly, when two elements’ full stated signatures are identical and the pairing is unique on both sides (ambiguity never pairs, and a signature containing an unverifiable index-derived reference is disqualified outright); then by the scored signature match, open to unnamed and mixed named/unnamed pairs; then — for node trees — by structure, GumTree-style: an identical subtree (names, stated content and shape, hashed and then verified by a walk) anchors whole when the match is unique on both sides, and a container whose descendants already paired follows them when at least two of them agree, the Dice score clears 50%, the two sides do not state *different* meshes (a swapped mesh stays a removal plus an addition, whatever the descendants say), and the match is the strict mutual best; a subtree still unmatched under an already-paired parent pairs with its counterpart when the whole subtree is content-identical and unique among that parent's leftover children on each side (the parent's identity disambiguates twin subtrees that are identical file-wide) — evidence stated as `matched by structure[, ~N% of descendants shared]`; and as a last resort two unnamed leftovers at the *same* array index are assumed to be the same element, which keeps an element edited in place reporting under its own index. **Unnamed elements pair, but are never labeled `renamed`**: when both sides are unnamed there is no name to have changed, so the pairing is reported as a modification — a name present on one side only is a real edit and is reported as the rename it is. Geometry content is compared in a canonical quantized form for *matching only* (vertex order and sub-precision float jitter from a re-export are noise there); the diff’s own geometry rows keep exact byte hashes and still report such jitter.

**Degradation.** An id duplicated on one side is untrusted past its first occurrence — the same rule this spec's handlers already apply to duplicated names — and the rest of the claimants fall through to the weaker tiers. A rename that a duplicated id produced says so in its `after` value, so the guess is visible rather than silent. Absent, empty and non-string ids are simply not ids.

**Relation to glTF 2.1 and to names.** [The position put by @aaronfranke on #47](https://github.com/ForgeHubProject/FHR/issues/47#issuecomment-5106755096) is that the forthcoming `uid` property has a fallback rule: an object with no `uid` whose `name` is file-unique against all other names and ids, and which avoids the reserved characters `"` `#` `*` `.` `:` `|` `?` `@` `<` `>` `{` `}` `[` `]` `/` `\` `%` and controls, *is* identified by that name — so unique ids can be used today with no new property at all. FHR adopts that where it costs nothing: the cascade's second tier **is** the name, so a document that writes identity-bearing names matches exactly with no `extras` at all, and tools that cannot write `extras` should prefer names that satisfy those rules. (FHR's own duplicate-name disambiguator uses `#`, a reserved character, so a generated key can never collide with a uid-conformant name.)

FHR keeps `fhr_uid` as the first tier anyway, for one reason: a name is the thing the user edits. It is displayed, typed, and changed constantly — which is precisely the event this whole mechanism exists to survive — and pipeline tools rewrite or drop names as a matter of course (`gltf-transform`'s `dedup()` merges same-content elements regardless of name by default). An identifier that doubles as the display name cannot be stable and human-editable at the same time. So: `fhr_uid` when it is there, a unique name when it is not.

`extras` is preferred over `KHR_xmp_json_ld` (per-node XMP with `xmpMM:DocumentID`/`InstanceID`) for v1 on simplicity and round-tripping alone; XMP remains the standards-blessed carrier for anyone who needs it. When glTF 2.1 ships `uid`, it becomes tier 0 ahead of `fhr_uid` and this convention becomes the legacy carrier — a strictly additive migration, since both are read-only equality checks.

### Forge CLI subprocess protocol

Forge discovers external handlers as executables named `forge-handler-<name>` in:
1. `~/.forge/plugins/` (installed via `forge source`)
2. Anywhere on `$PATH`
3. Built-in: `plain-text` (always available)

**`forge-handler-<name> match <filepath>`**
```
stdout: "true" or "false"
exit:   0 always
```

**`forge-handler-<name> diff`**
```
stdin:  { "base": "<base64>", "head": "<base64>" }
stdout: StructuredDiff JSON
exit:   0 on success, 1 on error
```

**`forge-handler-<name> merge`**
```
stdin:  { "base": "<base64>", "ours": "<base64>", "theirs": "<base64>" }
stdout: { "blob": "<base64>", "conflicts": [ SemanticConflict, … ] }
exit:   0 on success
        1 with { "error": "not supported" } if merge is not implemented
           → Forge falls back to blob-pick, same as plain git
```

**`forge-handler-<name> preview`** *(optional — only handlers that declare `preview` in `info`)*
```
stdin:  { "blob": "<base64>" }
stdout: { "mediaType": "model/gltf-binary", "blob": "<base64>" }
exit:   0 on success, 1 with { "error": "…" } on failure
```

A format the browser cannot draw from its own bytes converts one blob into one
it can. The preview is derived data: a host computes it on demand and may cache
it keyed by blob id and handler build, and never stores it beside the source
file — the file in the repository stays the only source of truth.

For the 3D family the preview is a GLB, and the handler that produces it
computes its diff over the *same* glTF document (packages/go/scene
`DiffDocuments`). The element names in the preview are therefore exactly the
names the diff's change paths address (`nodes/Sensor#1` is the second node named
`Sensor` in the preview, by the engine's duplicate-name rule), so the gltf-scene
viewer can mount any member's preview with no per-format mapping.

**`forge-handler-<name> import`** and **`export`** *(optional — handlers that declare `capabilities.import` / `capabilities.export`)*
```
import  stdin:  { "blob": "<base64>" }                       (the handler's own format)
        stdout: { "mediaType": "model/gltf-binary", "blob": "<base64>" }
export  stdin:  { "blob": "<base64 GLB>", "format": ".obj" }
        stdout: { "blob": "<base64>" }                       (the handler's format)
exit:   0 on success, 1 with { "error": "…" } on failure
```

Transcoding for the 3D family pivots through binary glTF: convert **X → Y** by
`import` with X's handler, then `export` with Y's. Every 3D format therefore
needs one importer and one exporter, not a converter per pair. `import` is
faithful — it is the document the handler's diff runs over, with nothing dressed
for display (that is `preview`'s job). `export` is lossy exactly where the
target is: OBJ has no transform hierarchy, so its exporter bakes world
transforms into vertices and keeps a material's name only; cameras, lights,
skins, animation and morph targets are dropped.

`format` is the target extension and must be one of the handler's `info.formats`;
it may be omitted only by a handler with a single format. A handler that cannot
produce what the glTF holds says so with an error — never a silently different
file. A `.gltf` source must be self-contained (embedded buffers) to be imported,
since one blob cannot bring its `.bin` files.

**`forge-handler-<name> apply-choices`** *(optional — handlers that declare `capabilities.applyChoices`)*
```
stdin:  { "merged": "<base64>", "theirs": "<base64>", "take": ["nodes/Leg_BR", "mtllib"] }
stdout: { "blob": "<base64>" }
exit:   0 on success, 1 with { "error": "…" } on failure
```

Resolves the conflicts a `merge` left. `merged` is the merge's own result, which
holds ours at every conflict. `take` lists the conflict paths (exactly as `merge`
reported them) where the resolver chose theirs instead. `forge mergetool` calls
it after the reviewer has decided each conflict. A handler must refuse, with an
error naming the path, any choice it cannot apply faithfully; a choice silently
skipped would read as resolved.

**`forge-handler-<name> info`** *(optional but recommended)*
```
stdout: { "id": "obj", "formats": [".obj"], "protocol": "1.1",
          "capabilities": { "semanticCompare": true, "semanticMerge": false },
          "preview": "model/gltf-binary" }
exit:   0 always
```

`capabilities` and `preview` are optional. `preview` is the media type the
`preview` call produces, and `capabilities.applyChoices` says the handler answers
`apply-choices`; both appear only for handlers that implement them.

`protocol` is the revision of this contract the handler speaks. **1.0** is the
subcommands above, which carry every blob base64-encoded inside one JSON
message. **1.1** adds `call`, below. A 1.1 handler still answers the 1.0
subcommands, so a host that predates `call` keeps working. A host uses `call`
only with a handler whose `info` says 1.1 or later, and the 1.0 subcommands
otherwise; a missing or unreadable `protocol` is 1.0.

**`forge-handler-<name> call`** *(protocol 1.1: the files transport)*
```
stdin:  { "op": "diff",  "files": ["/repo/.git/forge/tmp/base", "/repo/model.glb"] }
        { "op": "merge", "files": [<base>, <ours>, <theirs>], "out": "/repo/.git/forge/tmp/merged" }
stdout: { "result": <StructuredDiff> }                                   exit 0
        { "result": { "conflicts": [ … ] }, "blobs": [<merged length>] } exit 0, the merged file in "out"
        { "error": "…" }                                                 exit 1
```

One fhr-wasm-1 call (the table below) whose blobs are files the host names,
instead of bytes it sends. The request is the fhr-wasm-1 request header with
`files` in place of `blobs`: the same `op` names (`applyChoices`, not
`apply-choices`) and the same other fields (`path`, `format`, `take`). The
answer is the fhr-wasm-1 response header, as one line on stdout whatever
happened; stderr is for diagnostics only.

- `files` lists the call's input blobs in the table's order, as paths the
  handler can open. An empty string is an empty blob (the side of a diff that
  has no such file), so a host needs no file for it.
- `out` is where a call whose answer carries a blob (`merge`, `preview`,
  `applyChoices`, `import`, `export`) writes it. The handler creates or replaces
  the file and gives its length in `blobs`. Such a call without `out` is an
  error, and a host deletes `out` after any error.
- The handler never changes the input files. It may map them into memory rather
  than read them, so the host must not change them until the call returns. The
  Go SDK maps them privately (an edit in place stays the handler's own) and
  answers a file that shrank under it with an error; the Rust SDK reads them.

It exists for large files. The 1.0 subcommands make the host hold each file,
its base64 and the JSON message at once, and the handler the message, the
decoded strings and the bytes; the host already has the files on disk.

In the 1.0 subcommands blobs are base64-encoded to keep the transport pure JSON.
`call` sends none.

**WASM: `fhr-wasm-1`, the contract for every language.** A host — ForgeHub's
server, a browser tab — runs a handler as a WebAssembly module, and every
module is called the same way whatever language built it. The module exports:

| export | does |
|---|---|
| `memory` | its linear memory |
| `fhr_alloc(size: i32) -> i32` | a buffer of `size` bytes for the host to write a request into |
| `fhr_free(ptr: i32, size: i32)` | releases a request or response buffer |
| `fhr_call(ptr: i32, size: i32) -> i64` | answers one request; returns `(ptr << 32) \| len` of the response |
| `_initialize()` *(optional)* | the host calls it once, before anything else |

A request and a response are both `[u32 header length, little-endian][JSON header][blobs, back to back]`:

```
request:  {"op": "diff", "blobs": [<base length>, <head length>]}           + base bytes + head bytes
response: {"result": <StructuredDiff>}                                       (no blobs)
          {"result": {"conflicts": [...]}, "blobs": [<merged length>]}       + merged bytes   (merge)
          {"error": "…"}                                                     (any call that failed)
```

| `op` | blobs in | other request fields | `result` | blobs out |
|---|---|---|---|---|
| `info` | — | | the `info` object above | — |
| `match` | — | `path` | `true` / `false` | — |
| `diff` | base, head | | a `StructuredDiff` | — |
| `merge` | base, ours, theirs | | `{ "conflicts"?: […] }` | the merged blob |
| `preview` | blob | | `{ "mediaType": "…" }` | the preview |
| `applyChoices` | merged, theirs | `take` | `{}` | the resolved blob |
| `import` | blob | | `{ "mediaType": "model/gltf-binary" }` | the GLB |
| `export` | glb | `format` (optional, as above) | `{}` | the file |

The calls and their JSON are exactly the subprocess protocol's; only the
transport differs, and blobs never pass through base64. A call the handler
doesn't implement, a malformed request and a crash inside the handler all
answer `{"error": …}`, and the module stays usable afterwards.

A module may import nothing, or a sandboxed **WASI preview 1**
(`wasi_snapshot_preview1`), which hosts provide with no files (no preopened
directories), no network, an empty environment and no arguments: clocks,
randomness and stdout/stderr for diagnostics, every other function answering
`ENOSYS`. Go's runtime needs that much; a plain Rust module needs nothing. A
host refuses a module that imports anything else.

The manifest lists the module as the handler's `"wasm-fhr1"` asset, beside the
platform binaries. `packages/wasm-host` is the reference host (Node 20+ and
browsers alike), and Go handlers get the module for free: built with
`GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared` (Go 1.24 or newer),
`packages/go/fhr` serves the same `Handler` through `fhr_call`, running the
handler's `main` once on the first call so its `fhr.Run` line registers it.

**Retired: the Go-only `GOOS=js` build.** Handlers used to ship a second wasm
build as the manifest's `"wasm"` asset: a Go `GOOS=js` binary registering a
`__forgeHandler…` global, which a host could start only with Go's own
`wasm_exec` glue. Hosts load `fhr-wasm-1` alone now, and no handler ships the
old build (#126).

---

## 8. Frontend Renderer Contract

> **See also:** [SPEC-RENDERING.md](./SPEC-RENDERING.md) (draft) extends this
> section with the distribution model (self-contained ESM bundles with a
> framework-agnostic `mount()` wrapper), WASM handler builds, local serving
> via `forge diff --web`, and the server/browser/local compute-tier model.

Every FHR renderer must implement three React components (the **floor**). Always TypeScript + React regardless of the backend language.

### Supporting types

```ts
type Snapshot = {
  id: string;
  commitSha: string;
  filePath: string;
  content: string;    // raw file, base64-encoded
  entities: unknown;  // parsed IR from ingestFromUtf8Text
};
```

### Floor (all three required)

```ts
// 1. Single-file viewer — blob page, commit page
type SnapshotRendererProps = { snapshot: Snapshot };

// 2. Diff view — compare page, PR diff
type DiffRendererProps = {
  baseSnapshot: Snapshot;
  targetSnapshot: Snapshot;
  diffResult: StructuredDiff;
  selectedChangeId?: string;
  onSelectChange: (id: string | null) => void;
};

// 3. Conflict resolution UI — PR merge page
type MergeResolverProps = {
  baseSnapshot: Snapshot;
  oursSnapshot: Snapshot;
  theirsSnapshot: Snapshot;
  diffResult: StructuredDiff;
  onResolve: (entityId: string, field: string | null, side: "base" | "incoming") => void;
};
```

### Ceiling (optional — extended full-page routes)

```ts
type ExtendedRouteProps = {
  token: string;   // caller's auth token for ForgeHub API calls
  repo: { owner: string; name: string };
  currentRef: string;
  filePath: string;
};

type ExtendedRoute = {
  path: string;    // relative to /:owner/:repo/, e.g. "3d-workspace/:ref/*filePath"
  component: React.ComponentType<ExtendedRouteProps>;
  label?: string;
};
```

---

## 9. FHRManifest & ForgeHub Loading

```ts
interface FHRManifest {
  handlerId: string;   // must match ArtifactHandler.id and manifest.toml handler name
  extensions: string[];
  renderers: {
    snapshot: React.ComponentType<SnapshotRendererProps>;
    diff: React.ComponentType<DiffRendererProps>;
    mergeResolver: React.ComponentType<MergeResolverProps>;
  };
  routes?: ExtendedRoute[];
}

// renderer.js default export
export default {
  handlerId: "gltf-scene",
  extensions: [".gltf", ".glb"],
  renderers: { snapshot: GltfSnapshotRenderer, diff: GltfDiffRenderer, mergeResolver: GltfMergeResolver },
  routes: [{ path: "3d-workspace/:ref/*filePath", component: GltfWorkspace, label: "3D Workspace" }],
} satisfies FHRManifest;
```

### Loading mechanism

- **Official / operator-trusted sources**: **Module Federation** — full React context sharing, shared deps.
- **Untrusted community sources**: **`<iframe>` + postMessage** — sandboxed, cannot access ForgeHub's DOM or auth tokens.

Trust boundary configuration is a **[HUMAN DECISION]** — see §14.

---

## 10. Handler Loading at Runtime

| Context | Format | Notes |
|---------|--------|-------|
| Forge CLI | Native binary | Subprocess protocol; any language |
| ForgeHub API | WASM module | Same protocol; sandboxed |
| ForgeHub web | ES module | React/TS; runs in browser |

**CLI discovery order:**
1. `~/.forge/plugins/` (downloaded by `forge source`)
2. `$PATH`
3. Built-in `plain-text`

**WASM caching:** modules cached at `$FORGE_HANDLER_CACHE` (default `~/.forge/wasm-cache/`) keyed by `{handler-id}/{version}.wasm`.

---

## 11. Versioning Scheme

Backend and frontend are **versioned together** per release. One semver covers both the binary/WASM and the renderer bundle. Eliminates version skew between `StructuredDiff` producer and consumer.

- `MAJOR` — breaking change to `StructuredDiff` schema or renderer props
- `MINOR` — new capabilities, backwards compatible
- `PATCH` — bug fixes

Exact version pinning only in v1 (no ranges).

---

## 12. fhr-official Bootstrap & Migration

`plain-text` stays compiled into Forge as the built-in catch-all — not an FHR package.

`gltf-scene` is the first handler to migrate.

### Migration plan

**Phase 1 — glTF into FHR (current)**
1. Move `gltf.go` from `forgehubproject/forge` into `packages/handler-gltf-scene/`, wrapped in the subprocess protocol.
2. Add `.gltf`/`.glb` entries to `manifest.toml` with asset download URLs.
3. Wire Forge to read `sources.list`, fetch `manifest.toml`, download `forge-handler-gltf-scene`, invoke via subprocess.
4. Remove the built-in glTF handler from Forge.
5. End-to-end test: `forge source add <fhr-url>` → `forge formats add .gltf` → `forge diff model.glb`.

**Phase 2 — ForgeHub loads from FHR**
6. Replace ForgeHub API's direct TS import of gltf-scene with WASM invocation.
7. ForgeHub web loads `renderer.js` via Module Federation instead of a static import.

**Phase 3 — Community onboarding**
8. Publish `@fhr/types` and `example-handler-native` as the reference for third-party authors.
9. Announce the registry spec.

---

## 13. Publishing a New Handler

### Step 1 — Backend (any language)

Implement the subprocess protocol and the `fhr-wasm-1` module (§7). The SDKs
provide both from one handler: `packages/go/fhr` in Go, `packages/rust/fhr` in
Rust (`packages/example-handler-rust` is a complete one). See
`packages/example-handler-native/` for a Go skeleton without an SDK.

```bash
# Native binaries
GOOS=linux   GOARCH=amd64 go build -o forge-handler-myformat_linux-amd64 .
GOOS=darwin  GOARCH=arm64 go build -o forge-handler-myformat_darwin-arm64 .
GOOS=windows GOARCH=amd64 go build -o forge-handler-myformat_windows-amd64.exe .
# WASM: the fhr-wasm-1 module (Go 1.24+)
GOOS=wasip1 GOARCH=wasm go build -buildmode=c-shared -o forge-handler-myformat.fhr1.wasm .

# Rust: the binary and the fhr-wasm-1 module
cargo build --release -p my-handler
cargo build --release -p my-handler --lib --target wasm32-unknown-unknown
```

### Step 2 — Frontend renderer (TypeScript + React)

```ts
import type { FHRManifest } from '@fhr/types';
export default {
  handlerId: 'my-format',
  extensions: ['.myext'],
  renderers: { snapshot: MySnapshotRenderer, diff: MyDiffRenderer, mergeResolver: MyMergeResolver },
} satisfies FHRManifest;
```

Build to `renderer.js` (single ESM bundle).

### Step 3 — Host and write `manifest.toml`

Host binaries and `renderer.js` at stable URLs. Write `manifest.toml` following §4.

### Step 4 — Open a PR or self-host

To list in `fhr-official`: open a PR here (see `CONTRIBUTING.md`).

To self-host:
```bash
forge source add https://your-fhr.example.io/manifest.toml --name my-org
forge formats add .myext --source my-org
```

---

## 14. Open Questions

### Resolved

| Question | Resolution |
|----------|------------|
| Domain abstraction | Removed. Flat extension → handler mapping. Presets as future UX sugar. |
| `.forge/handlers` | Deprecated before implementation. |
| `forge domain` commands | Removed. Superseded by `forge source` / `forge formats`. |
| `--source` flag | `forge formats add .ext --source <name-or-url>`. Default: `fhr-official`. Raw URL resolves on the fly without permanently adding to `sources.list`. |
| `--name` flag on `forge source add` | Overrides the source name from the manifest for a local alias. |
| Backend language | Any language via subprocess / WASM |
| Frontend language | TypeScript + React |
| Backend + frontend versioned | Locked together per release |
| Official FHR loading | Module Federation |
| Community FHR loading | `<iframe>` + postMessage |
| `plain-text` | Built into Forge; not an FHR package |
| First migration | `gltf-scene` (Phase 1) |
| Stable entity identity for formats with none (#47) | Resolved. `extras.fhr_uid`: an opaque, write-once string, read (never written) by handlers, first tier of an id → name → content cascade, duplicates untrusted past the first occurrence. See [§7](#7-backend-handler-contract). Names stay the second tier, which is also the glTF 2.1 explainer's own name-as-uid fallback; migrates to glTF 2.1 `uid` additively when it ships. |

### Still open **[HUMAN DECISION]**

1. **Trust boundary** — who configures which sources use Module Federation vs iframe? Recommendation: operator-level for self-hosted; hosted product trusts only `fhr-official` by default.

2. **Auto-download on `forge formats add`** — should adding an extension automatically download the handler binary, or should that be an explicit separate step? Auto-download is more ergonomic; explicit is more transparent for security.

3. **Raw `--source <url>` and `sources.list`** — when a raw URL is used, should Forge prompt to permanently add it to `sources.list`, or always treat it as one-shot? One-shot is safer; prompting is more convenient for teams.

4. **Semantic merge correctness** — for complex formats (skeletal animation, shader graphs), what is the canonical correct merge when both sides modify the same property? Handler authors define their own strategies; Forge falls back to blob-pick.

5. **iframe postMessage protocol** — the typed message contract between ForgeHub and sandboxed community renderers. Now specified in principle by [SPEC-RENDERING.md §7e](./SPEC-RENDERING.md) (the trust & execution model: official→server, community→consented cross-origin iframe); the exact message schema is the remaining detail, tracked for the P5 community-sandbox phase.
