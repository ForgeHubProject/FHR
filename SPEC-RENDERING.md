# FHR Rendering & Compute Tiers Specification

**Status: DRAFT — for discussion.** Companion to [SPEC.md](./SPEC.md). This
document extends §8 (Frontend Renderer Contract) with a distribution and
serving model, adds WASM handler builds as a platform asset, and defines a
tiered model for *where* diffs are computed and rendered. Where this document
and SPEC.md §11 disagree on versioning, the content-hash rolling-release
scheme (FHR#4, forge#21/#23) is authoritative.

Implementation is intentionally out of scope; see the tracking issues:

- FHR: renderer distribution + WASM builds (this repo)
- forge: `forge diff --web` local renderer serving
- ForgeHub: tiered rendering + client-side render toggle

---

## 1. Motivation

Three observations from project review:

1. **The FHR → ForgeHub renderer handover is too direct.** ForgeHub is the
   only consumer of renderers, so the renderer contract never has to be truly
   consumer-agnostic, and forge — the tool that actually computes semantic
   diffs — has the weakest way to display them (terminal text).
2. **Forge should expose renderers itself.** The `git difftool` analogy:
   when a GUI is wanted, forge should serve the format's renderer to a local
   browser instead of expecting a desktop differ. Renderers are TS/JS; the
   browser is their natural runtime, and forge already owns the distribution
   pipeline (manifest → assets → `~/.forge/`).
3. **Server cost and client capability pull in opposite directions.**
   Client-side compute reduces server load but forces full blob downloads
   and repeats work on every viewer's machine — including weak ones.
   Server-side compute is cacheable and canonical but can be slow or costly.
   Neither should be hardwired.

Design goal: **where computation and rendering happen becomes a deployment /
runtime decision, not an architecture decision.** The enabler is a renderer
contract that consumes a `StructuredDiff` without caring who computed it.

## 2. Renderer bundle distribution

### 2a. Authoring floor (unchanged)

Handler authors keep writing the SPEC.md §8 floor: three React/TypeScript
components (`SnapshotRenderer`, `DiffRenderer`, `MergeResolver`) exported via
an `FHRManifest` object.

### 2b. Build output: self-contained ESM with a `mount()` wrapper

The package build step wraps the React floor in a framework-agnostic entry
point and inlines all dependencies (React, three.js, etc.):

```ts
// renderer.js — generated wrapper, single self-contained ESM file
export default {
  fhrVersion: 1,
  handlerId: "gltf-scene",
  build: "20260709-f1dd134",          // same content-hash build as the binaries
  modes: ["view", "diff"],            // optional: the modes it draws (absent = all three)
  mount(el: HTMLElement, props: MountProps): { update(p: MountProps): void; unmount(): void };
};

type MountProps = {
  mode: "view" | "diff" | "merge";
  diff?: StructuredDiff;              // computed by ANY tier (§4)
  blobs?: { base?: BlobRef; head?: BlobRef; ours?: BlobRef; theirs?: BlobRef };
  theme?: "light" | "dark";
  selectedChangePath?: string | null; // host-driven selection, keyed on
                                      // DiffChange.path (see below)
  capabilities?: HandlerCapabilities; // what the handler that produced `diff`
                                      // declares about itself (§2e)
  onEvent?: (e: RendererEvent) => void;   // e.g. merge resolution produced
};

type BlobRef = { url: string; size: number };  // consumer-served, same-origin
```

**Selection is a round trip.** A renderer reports what the viewer picked with
`onEvent({type: "select", changePath})`; a host that keeps its own selection
state pushes the same key back in through `selectedChangePath`. The key is a
`DiffChange.path` exactly as the handler wrote it — fully qualified and
"/"-separated, with `%` and `/` percent-escaped inside a segment
(`nodes/Cube.001/translation`). `undefined` means "the host isn't driving
selection"; `null` means "nothing selected".

**`modes` says what the bundle draws.** A renderer built for diffs, such as a
change tree for a text format, has nothing better to show for a single file than
the host's own viewer, which already has syntax highlighting, line links and
blame. It lists `modes: ["diff"]`, and a host SHOULD then show that file with its
own viewer rather than mount the bundle in `view`. Absent means all three, which
is what every bundle built before the field meant, so older bundles keep working
unchanged. The field is additive; `fhrVersion` stays 1. A host that predates it
still mounts `view`; bundles built with `@fhr/renderer-sdk` answer an unlisted
`view` with the file's text, never an empty panel. An unlisted `diff` or `merge`
still reaches the renderer, which always has a diff to draw.

**`update()` is allowed to be cheap.** The lifecycle a renderer gets from
`@fhr/renderer-sdk`'s `defineRenderer` tears down and redraws on every prop push
by default, which is correct but expensive: for a 3D renderer it destroys the
WebGL context, re-fetches and re-parses the model blobs and resets the camera. A
renderer MAY implement the SDK's optional `update(container, props, prev)` hook
to patch in place instead, and MUST return `false` from it for any push it cannot
patch (new blobs, a new diff) so the teardown path runs for that push. Hosts see
no difference in the contract: `RendererInstance.update` has the same signature
and the same meaning either way.

Rationale:

- **Framework-agnostic consumers.** forge's local shell page (§3b) must not
  need to be a React app; ForgeHub must not be pinned to the React version a
  bundle was built against. Only the wrapper boundary is standardized.
- **Self-contained = no runtime network.** The bundle makes no external
  fetches; blobs and diff JSON are provided by the consumer. This is what
  makes the same bundle work on ForgeHub, on `localhost` from forge, and
  offline.
- Bundle size is the accepted cost. Guidance: warn in CI above 3 MB gzipped;
  three.js-class dependencies are expected for 3D formats.

### 2c. Manifest schema additions

Two additions to the §4 manifest, both following the post-FHR#4 flat shape:

```toml
# WASM build of the backend handler — one more platform key, same table.
[assets.handlers."gltf-scene"]
"linux-amd64" = "https://github.com/forgehubproject/fhr/releases/download/gltf-scene-latest/forge-handler-gltf-scene-linux-amd64"
# ... existing platforms ...
"wasm-fhr1"   = "https://github.com/forgehubproject/fhr/releases/download/gltf-scene-latest/forge-handler-gltf-scene.fhr1.wasm"

# Renderer bundle — not platform-keyed; one ESM target.
[assets.renderers]
"gltf-scene" = "https://github.com/forgehubproject/fhr/releases/download/gltf-scene-latest/renderer-gltf-scene.js"
```

The existing rolling-release workflow builds and attaches both artifacts on
every push to the handler package; the `update-manifest` job stamps the same
build SHA into binaries, WASM, and renderer. **Backend, WASM, and renderer
are always released together under one content-hash build** — this preserves
the "no version skew between StructuredDiff producer and consumer" guarantee
of SPEC.md §11 without semver.

The WASM build is the handler's `fhr-wasm-1` module (SPEC.md §7), built from
the same source: `GOOS=wasip1 GOARCH=wasm -buildmode=c-shared` for Go, the
`wasm32-unknown-unknown` library for Rust. (It was a Go-only `GOOS=js` build
under a `wasm` key until #126 retired it.) A handler package MAY omit the
`wasm-fhr1` key; consumers then simply cannot offer in-browser compute for that
format (§4, Tier B).

### 2d. Installation and pinning

`forge formats add <ext>` additionally downloads the renderer bundle to
`~/.forge/renderers/<handlerID>.js` (+ `.json` sidecar meta, mirroring
`~/.forge/plugins/`). The per-repo `.forge/handlers` lockfile entry pins one
build for binary + WASM + renderer jointly — no separate renderer pin.

### 2e. Presentation modes

Entity-level diff assumes structure is stable between revisions. That holds for
authored artifacts and fails wholesale when topology is **regenerated** —
re-tessellated exports, re-meshed sculpts, the same source exported by two
tools. A structural diff of those reports *"everything changed"*: true, and
useless.

Two different reviewer needs sit behind this, and only one is served by a change
list. **Discover** — "what changed?" — is what structural answers, better than
looking ever could. **Verify** — "show me, I want to see it myself" — structural
never answers, *however good it is*. An approver who does not trust the
algorithm wants to look before signing off, and that need exists even when the
diff is perfect.

So a renderer MAY offer several **presentations** of the same
`mode: "diff"` view. These are not host modes: nothing here changes `mount()`,
and a host implements nothing. The vocabulary is shared so that renderer authors
converge on the same affordances instead of each inventing a toggle:

| presentation | answers | needs |
|---|---|---|
| **structural** | what changed — a change list, click to frame | a `StructuredDiff` with meaningful paths |
| **overlay** | where, and by how much | a shared coordinate frame |
| **side-by-side** | see for yourself | nothing beyond the two blobs |
| **blink** | what moved — hold to swap the versions in place | both revisions resident |
| **wipe** | see for yourself, precisely | a *fixed* image plane |

**Blink is held, not selected.** It exploits change blindness, and the effect
depends on the two versions landing in the same pixels with no blank or slow
intermediate frame. A renderer that offers it SHOULD make it available inside
every presentation where both revisions are resident, rather than as a toggle
position a reviewer has to leave their place to reach.

**"Show changes" is a layer too.** A renderer that paints the diff onto the
model SHOULD let the reviewer take the paint off and see the model in its own
materials, inside every presentation rather than as one of them. It SHOULD open
with the paint off when the diff has only one version (a file added or deleted,
or the file view), where everything would be painted the same colour, and on
otherwise. Selecting a change keeps working with the paint off: it is the
selection, not the colour, that says which part is meant. `renderer-gltf-scene`
does this (FHR#87).

**Wipe is for renderers whose image plane is fixed** — 2D, raster, page
diffs — where a parked boundary keeps meaning what it meant. It is deliberately
**not** offered by `renderer-gltf-scene`: a wipe line lives in screen space and
the model lives in world space, so parking the boundary somewhere meaningful and
then orbiting ten degrees leaves it cutting through something unrelated. The
ladder is format-agnostic even where a rung is not. (The 3D-correct form of the
same affordance is a world-space clipping plane, which survives orbiting because
it is part of the scene. Noted, not scheduled.)

**Raster images: `@fhr/renderer-sdk/image`.** The png, jpeg and gif renderers
each bundle the SDK's image compare — one renderer per format, sharing a
library, the way the 3D renderers share `renderer-gltf-scene`'s viewport. It
draws three presentations: **Image** (the new image alone), **Slider** (a wipe)
and **Side by side**; and two layers, both off by default: **Show differences**
(an overlay tinting every changed pixel, with a jump to them) and **Show
metadata** (the structural change tree the handler wrote). Images open at their
true size, one image pixel to one CSS pixel; two of different sizes compare
top-left aligned. It departs from the defaults here on purpose:

- It opens on **Image**, whatever `capabilities` says. An image's structure —
  dimensions, colour model, byte size — is rarely what its reviewer came for;
  the picture is.
- The differences paint starts **off** even with two versions, so the first
  thing seen is the image as it is; the tint covers what it marks.
- Side by side zooms and pans **each pane on its own**. A flat image has no
  parallax to lie with (the reason 3D splits lock their cameras), and a reviewer
  following something that moved needs two places at once. The slider is the
  locked view.

Switching presentation keeps the reviewer's place, per the chrome convention
below: the new windows open on the image point and zoom of the window last
moved. An animated format hands the compare a frame decoder (`decodeAnimation`):
its diff gains a frame strip that marks which frames changed — pixels or timing
— plays the animation, and draws every presentation, and the differences, for
the frame on screen. An added or deleted file is just its image.

#### Choosing the default: `capabilities`

`HandlerCapabilities.semanticCompare` already existed on `ArtifactHandler` — the
*handler's* declaration — but was not on `MountProps`, so the renderer never saw
it. `capabilities` surfaces it, and that is the whole contract addition:

- `semanticCompare: true`, or `capabilities` absent → open on a **structural**
  presentation.
- `semanticCompare: false` → open on **side-by-side** (or whichever
  see-for-yourself presentation the renderer has), because a structural view of
  a regenerated topology says "everything changed" instead of pretending.

`capabilities` is optional, and a renderer MUST have a sensible default without
it: a host that has not plumbed the handler's declaration through is not an
error. This is additive — `fhrVersion` stays `1`, and a bundle that ignores the
field behaves exactly as before.

The *chosen* presentation is deliberately **not** in the contract. A
`presentation` hint on `MountProps` would let a host deep-link or persist a
preference, and is worth adding the day a host concretely wants to; until then
it would be a third contract addition with no consumer. Keep the toggle as
renderer-internal state.

#### Chrome convention

A renderer with several presentations SHOULD keep one chrome across all of them
and change only the picture. Switching presentation must not cost the reviewer
their place — the selection, the camera, and the layout all survive the switch.

The arrangement `renderer-gltf-scene` implements, and the one other 3D-ish
renderers should reach for first, is three regions:

```
┌──────────┬─────────────────────────────┬──────────────┐
│          │  file info    view options  │              │
│ structure├─────────────────────────────┤   change     │
│   tree   │          VIEWPORT           │   queue      │
└──────────┴─────────────────────────────┴──────────────┘
```

- **Left is structure, right is change, and they are not the same list.** The
  left tree is the whole artifact, including the parts that did *not* change, so
  a reviewer can reach one for context; the right stays short and scannable.
  Where the change list is the only navigation, it ends up padded with
  structural wrappers just to stay usable. A row's change mark MUST account for
  changes that reach the node *indirectly* — in glTF, an edit to a mesh or a
  material, which the viewport paints on every node carrying it. A tree built
  from the node-level changes alone marks that geometry unchanged beside a
  picture that has it highlighted, and whichever region the reviewer believes,
  one of them lied to them.
- **The right region is a worklist, not a properties panel.** This is the
  divergence from the authoring tools whose outliner/viewport/properties layout
  this borrows: a review tool's job is sequencing — get me through N changes,
  let me judge each, tell me when I am done — so the region is an ordered list
  *with a position in it*, and selection follows the queue.
- **Both side regions collapse**, and collapse automatically below a width
  threshold, the tree first. That is what lets one layout serve both a
  full-window local view (§3b) and a narrow column on a host's review page,
  instead of the two diverging.
- **One WebGL context.** A presentation that shows two viewports MUST scissor
  one renderer rather than opening a second canvas: browsers cap live contexts,
  and a page showing several diffs would start losing the older ones. Cameras in
  such a split MUST be locked — ideally by being literally one rig — or every
  apparent difference could be parallax, and the view is worse than useless
  because it *looks* authoritative.

## 3. Consumers

### 3a. ForgeHub web

Dynamically imports the renderer bundle for a file's handler (URL from the
repo's pinned build, cached by content hash) and calls `mount()`. Over time
this **replaces the hardcoded viewers** in `apps/web`; the built-in gltf/text
viewers become the first two published bundles. Sandboxing for community
(non-official) bundles remains an open question (§7, SPEC.md open question 5).

### 3b. forge local web UI — `forge diff --web`

```
forge diff --web [<base>..<head>] [--] <file>
forge show --web <rev> [--] <file>
```

Revisions come before the path, as in git, and `--` marks what follows as a
path: it lets a path start with `-`, and lets forge read a path the working
tree doesn't have. With no range, `forge diff` compares the working tree
against `HEAD`. `forge show` compares one commit with its first parent, and
a repository's first commit with nothing, so every file in it reads as new
(forge 1.1 and later). `--web` takes exactly one path.

1. Resolves the handler + renderer for the file (per-repo scope via
   `.forge/formats`, pinned build via `.forge/handlers`).
2. Computes the `StructuredDiff` via the installed subprocess handler.
3. Starts a loopback-only HTTP server serving: a minimal static shell page,
   the renderer bundle from `~/.forge/renderers/`, the diff JSON, and blob
   endpoints backed by the git object database / working tree.
4. Opens the default browser; exits on Ctrl-C.

No blob ever leaves the machine; no network access is required. A later
`forge mergetool --web` reuses the same shell with `mode: "merge"`, writing
the resolution back through the existing mergetool path.

## 4. Compute tiers

| Tier | Diff computed by | Crosses the wire | Role |
|---|---|---|---|
| **S — Server** (default) | ForgeHub API handler, cached in `diffCache` | small `StructuredDiff` JSON | **Canonical.** The record for review/approval. Works on any client. |
| **B — Browser** (opt-in) | WASM handler build in the viewer's browser | both raw blobs + wasm + renderer | Offloads server CPU. Viewing convenience only. |
| **L — Local** (opt-in) | Local forge binary via `forge diff --web` | nothing (blobs already in the clone) | Cheapest for large assets; zero server involvement. |

Invariants:

- **Tier S remains canonical.** Client-computed diffs are a viewing
  convenience; anything review-shaped (approvals, merge decisions recorded by
  the server) refers to the server-computed diff.
- **Build pinning gives consistency.** Tiers B and L use the build pinned in
  the repo's `.forge/handlers`. If the executing build differs from the
  server's, the UI must say so rather than silently render a different diff.
- **Tier availability is capability-detected**, never assumed: Tier B
  requires a `wasm` asset in the manifest and acceptable blob sizes; Tier L
  requires a local clone.
- **Which tier is even *allowed* is trust-gated (§7):** the server (Tier S)
  runs *official* handlers only; *community* handlers are never computed
  server-side and must fall to a sandboxed client tier.

## 5. Mode selection UX (ForgeHub)

- **Quiet by default.** A small mode indicator on the diff/merge header
  ("rendered on server · switch"). No machinery until there is friction.
- **Reactive nudge.** If the Tier-S request exceeds a latency threshold (or
  the payload is known-large up front), replace the spinner with an offer:
  "taking longer than usual — render on your machine instead?"
- **Honest costs.** The Tier-B option displays the download it implies
  ("Render in browser — downloads 2 × 84 MB"); it is hidden entirely when
  capability detection fails. Tier L is offered as **"Open in forge"** — a
  copyable `forge diff --web <base>..<head> -- <file>` command (§3b; deep
  link protocol optional, later). A renamed file is compared at its new
  path, where it reads as a new file. A file in a repository's first commit
  has no base revision to name, so it gets `forge show --web <sha> -- <file>`
  instead. forge 1.2 and later also take `--embed <page>`: the command the
  panel gives carries the ForgeHub page's address, and forge shows the
  finished diff on that page (an iframe of forge's loopback page, whose
  address rides in the URL fragment, so the server never sees forge's
  one-time token — §6). The flag comes right after `--web`, before the
  revisions and the `--`: after `--`, forge reads every word as a path.

  ```
  forge diff --web --embed <page> <base>..<head> -- <file>
  forge show --web --embed <page> <sha> -- <file>
  ```

  When forge opens the page, the card for the file it names opens on Tier L
  and frames forge's page; every other card is as it was. The "too large
  for the server" card gives the same `--embed` command.
- **Sticky preference.** The chosen mode persists per format (and optionally
  per repo/device); a global "prefer client-side rendering" lives in user
  settings. Toggle usage is itself a signal of where Tier S is too slow.
- **Merge is phased separately.** Client-side merge *resolution* uploads a
  resolved blob for server validation — a bigger contract than read-only
  diff viewing. Not in the first iteration.

## 6. Security model

- **Tier L inline (forge --embed).** forge's loopback page answers only under
  a one-time token path and only to its own loopback host name (DNS
  rebinding refused); it frames for no one by default, and with `--embed` for
  the named page's origin alone (`frame-ancestors`). ForgeHub frames it in a
  sandboxed iframe (`allow-scripts allow-same-origin`), so the two origins
  stay separate: ForgeHub can neither read the model nor the diff, and
  forge's ready message names ForgeHub's origin and no other.
  `allow-same-origin` keeps forge's page in its own origin
  (`127.0.0.1:<port>`); without it the page is the opaque `null` origin, its
  own module imports and fetches become cross-origin and fail, and its ready
  message arrives from `null`. It grants nothing towards ForgeHub, whose
  origin is not forge's. The frame also carries
  `allow="loopback-network; local-network-access"`, so a browser that asks
  before a public page frames a loopback one (Chrome's Local Network
  Access) can ask; where the browser refuses (Safari blocks loopback inside
  HTTPS), the page links to forge's own tab.

- Renderer bundles and WASM builds ride the **same trust chain as handler
  binaries** (already executed natively today): content-hash builds, hashes
  recorded in installed metadata, pinned per-repo via `.forge/handlers`.
- Bundles are self-contained; the forge local shell serves everything from
  loopback and sets a CSP that blocks all external requests, so a bundle
  cannot exfiltrate blob data.
- ForgeHub executing *official* bundles is equivalent to today's vendored
  viewers. Community bundles run only client-side, sandboxed and consented —
  the full model is §7, which also promotes SPEC.md open question 5 (the
  iframe/postMessage sandbox) from an open question to a concrete requirement.

## 7. Trust & execution model

The organizing principle: **who executes a handler is decided by who bears the
risk, and the marker of trust is a *signature*, not a *location*.** This is the
security backbone under the compute tiers (§4) — the tier a handler is allowed
to run in follows directly from whether it is trusted.

### 7a. The invariant

- **Official (signed) handler → the server runs it**, in-origin, no per-user
  consent. ForgeHub vouches for it.
- **Community (unsigned) handler → the client runs it**, in a sandboxed,
  consented browser context (§7e) or locally via forge. The server never
  fetches or executes it.
- The signature *is* the boundary: one bit — signed or not — decides
  server-vs-client execution. Everything else follows.

### 7b. "Official" is a property, not a place

- **Bootstrap (shipped, ForgeHubProject/ForgeHub#59):** official = an explicit
  format→handler map plus a pinned official release base URL. A *location*
  allowlist. Correct and shippable as v0.
- **Target:** official = the build carries a **signature that verifies against
  a key ForgeHub trusts**. Location-independent — a signed handler can live in
  any repo, release, or third-party registry and still be server-runnable. FHR
  becomes a *trust index* (signing keys + attested hashes), not necessarily the
  *host*; registry federation falls out for free.
- **What is signed: the content hash of the wasm build** — the exact bytes that
  execute, not just a manifest line. This reuses forge's content-hash-per-build
  model (forge#21/#23): a new build is a new hash is a new signature, i.e.
  re-vetting per build, which is the correct granularity. It also hardens the
  #59 bootstrap, which today trusts "whatever the release URL serves" — with a
  signature the server runs the wasm only if `sha256(bytes)` matches the
  attested, signed hash, defeating a compromised host or MITM swap.
- **Revocable:** the trust list (keys / attested hashes) is updatable; a handler
  that turns out malicious loses trust with no code change.

### 7c. Promotion lifecycle

```
community  ──published──▶  client-sandboxed + consented
    │
    └── vetted by maintainers ──▶ signed ──▶ official (server-run, no consent)
```

Same artifact throughout; the signature is the graduation certificate.
Demotion is just revoking the signature/hash from the trust list. This gives
the ecosystem a healthy path: anyone can ship a handler (client-only), and the
good ones graduate to first-class server execution.

### 7d. Server-side execution (official only)

- Verify **signature + content hash** before instantiating a handler's wasm.
  (#59 shipped the wasm runner and the location-map bootstrap; signature
  verification *replaces* the map.)
- Run sandboxed — wasm with a minimal fs stub, no host filesystem/network —
  and size-capped. Hardening targets: **worker-thread isolation + an execution
  timeout** (a synchronous wasm call cannot be interrupted from JS, so even a
  trusted handler on crafted input is a DoS risk).
- **Never** read a repo's `.forge/handlers` source URLs or any
  `~/.forge/sources.list`. The repo declares *which extensions* it wants
  handled (`.forge/formats`); the server maps those to *official* handlers
  only. A repo cannot redirect the server to a community source.

### 7e. Client-side execution (community — sandboxed + consented)

The concrete form of the iframe sandbox previously left open (SPEC.md open
question 5).

- **Isolation:** the community handler's wasm (compute) and renderer bundle
  (display) run inside an **iframe on a separate origin** (a sandboxed
  subdomain, or a `sandbox`-attributed frame with a null origin) — never
  ForgeHub's main origin. Untrusted code at the main origin could read the
  viewer's session token and act as them (XSS-class); a separate origin denies
  it ForgeHub's cookies and storage.
- **Protocol:** the host passes `{ mode, diff?, blobs }` in and receives
  rendered output / a `resolved` blob back over `postMessage`. Inside the
  frame, CSP is `connect-src 'none'` — the frame gets the repo's own blob bytes
  from the host and can reach nothing else (no auth token, no network).
- **Consent:** first use of a community handler for a repo prompts the viewer —
  *"This repo uses community handler X from source Y. Run it in your browser?"*
  — a sticky, revocable, per-source decision. This mirrors forge's local model,
  where the user themselves chose to `forge source add`.
- **No server involvement:** the server neither fetches nor proxies community
  handlers/renderers; the client fetches them from the community source and
  runs them sandboxed. The official `/renderers` proxy and the server wasm
  runner stay official-only, permanently.
- **Optional local path:** a viewer who already installed the handler via forge
  can "Open in forge" (Tier L) instead — zero in-browser execution. A
  power-user shortcut, not a requirement.

### 7f. Key management (the hard part, design before building)

Signature systems live or die on key handling: who holds the signing key, how
it reaches self-hosted instances, rotation, revocation. Prior art to borrow:
**Sigstore** (keyless, OIDC-identity signing + a transparency log) and **TUF**
(signed, role-separated, revocable trust roots). Design targets: a self-hosted
instance ships with the fhr-official trust root and may add its own trusted
signers; per-build signatures over wasm content hashes; a published revocation
list. This is the piece to design deliberately first — the #59 map bootstrap
lets ForgeHub deliver value while it is designed.

## 8. Phasing

1. **P1 — Contract + first artifacts (landed):** `mount()` contract types in
   `@fhr/types`; `@fhr/renderer-sdk`; a reference `renderer-gltf-scene` bundle
   shipping the lite DOM change-tree view; a `wasm` build of the handler
   (`syscall/js`, exposing `diff`/`merge`/`info`; replaced by the fhr-wasm-1
   module, #126); manifest §2c keys; release
   workflow builds + attaches the wasm build and renderer bundle. **Deferred
   within P1:** the interactive three.js viewport (`view` mode) — ported from
   ForgeHub's `GltfSceneView` — drops in behind the same `mount()` contract
   later without a contract change.
2. **P2 — forge (landed):** `forge formats add` installs renderers;
   `forge diff --web`.
3. **P3 — ForgeHub adoption (landed):** web app loads FHR bundles instead of
   hardcoded viewers; server computes diffs with the official wasm handler
   (ForgeHubProject/ForgeHub#59, the location-map bootstrap of §7b).
4. **P4 — Signature trust (§7b, §7f):** sign per-build wasm hashes + a trust
   root/revocation list in FHR; ForgeHub verifies signature + hash before
   server execution, replacing the #59 location map. Hardening: worker-thread
   isolation + timeout for the server wasm.
5. **P5 — Community sandbox (§7e):** the consented, cross-origin iframe for
   client-side community handler compute + render; per-source consent UI.
6. **P6 — Tier B (official):** in-browser WASM compute for official handlers
   behind the §5 toggle (perf/cost, not trust).
7. **P7 — Merge:** `forge mergetool --web` and ForgeHub client-side merge
   resolution.

## 9. Open questions

1. ~~`mount()` wrapper generation: hand-written per package vs. a small
   `@fhr/renderer-sdk` build helper.~~ **Resolved:** shipped `@fhr/renderer-sdk`
   with `defineRenderer({ handlerId, extensions, render })`. The `render`
   callback is `(container, props) => cleanup?` — framework-agnostic, so a
   pure-DOM renderer and a React renderer (`createRoot(container).render(…)`
   returning `() => root.unmount()`) are both wrapped by the same SDK. The SDK
   also provides pure helpers (`flattenDiff`, `diffSummary`, `formatValue`) and
   a self-contained `renderDiffTree` DOM view.
2. Go `wasm` binary size: the standard-Go build of `handler-gltf-scene` is
   ~3.7 MB uncompressed (~1 MB gzipped over the wire). Acceptable for P1;
   revisit TinyGo only if Tier B adoption makes the download a real cost.
3. ~~Blob-size ceiling for offering Tier B at all (proposal: hide above
   200 MB combined).~~ **Resolved:** 100 MiB per revision (the proposed 200 MB
   combined), measured in #74 and ForgeHub#329. The glTF handler needs about four
   times its two files in memory and diffs a 100 MB pair in ~2-5 s, inside the
   browser's 15 s timeout. The server's own limit is separate and lower (32 MiB
   by default, `FORGEHUB_HANDLER_MAX_BYTES`); above Tier B's, Tier L
   (`forge diff --web`) has none. Both are per handler since the manifest's
   `[limits]` (SPEC.md §4, #74): a handler given less than glTF's 32 MiB gets
   proportionally less in the browser too, and none gets more than 100 MiB.
4. Deep-link protocol (`forge://…`) vs. copyable command for "Open in forge"
   (proposal: copyable command first; protocol handlers are per-OS pain).
5. ~~Does ForgeHub server ever adopt the WASM builds itself (ForgeHub#59
   Option B)?~~ **Resolved:** yes — shipped. ForgeHub runs the official wasm
   handler server-side (the location-map bootstrap of §7b); the diff now
   matches forge's output exactly.
6. **Signing scheme specifics (§7f):** Sigstore-style keyless vs. a static TUF
   trust root for self-hosted instances; what identity signs fhr-official
   builds. Design item for P4.
7. **Community sandbox origin (§7e):** dedicated sandbox subdomain vs. a
   `sandbox`-attributed null-origin frame — the former needs deploy/DNS
   support, the latter is self-contained but more restricted. Design item for
   P5.
