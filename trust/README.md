# The trust root — "official" is a signature, not a location

Issue #8. [SPEC-RENDERING.md §7b/§7f](../SPEC-RENDERING.md). Everything in
this directory is **data, not code**: the keys FHR's ecosystem trusts, the
builds revoked out of that trust, and — only until the first production key
exists — a transitional pin. The verifiers that read it live in the SDKs
(`packages/go/fhr/trust.go`, `packages/rust/fhr/src/trust.rs`) and fail
closed: a handler build is trusted **only** when its statement verifies
against a key below (or, transitionally, matches a pin). Where the build was
downloaded from plays no part.

## Files

| File | Committed | What it is |
|---|---|---|
| `root.json` | yes | The trust root itself (schema below). Self-hosted instances ship this file and may append their own signers. |
| `signing/` | pub only | The fhr-official release signing key. `signing/key.pem` is gitignored and must never be committed; `signing/pub.txt` (raw 32-byte public key, hex) is what `root.json`'s key entry carries. |
| `signing/README.md` | yes | Key custody notes — the human decisions still open (issue #8). |

## `root.json` — schema `fhr-trust-root/1`

```jsonc
{
  "schema":  "fhr-trust-root/1",
  "version": 1,                      // bump on every edit; consumers refuse to go backwards
  "keys": [                          // ed25519 signing keys the ecosystem trusts
    {
      "id":              "fhr-official-2027",           // any stable label; statements never reference it
      "public_key_hex":  "<64 hex chars, raw RFC 8032 public key>",
      "status":          "active",                       // active | revoked
      "not_after":       "2028-01-01T00:00:00Z"          // optional; absent = the key does not expire
    }
  ],
  "revocations": [                   // statements that no longer hold, matched on ANY present field
    { "sha256": "<digest>" },        // this build, from any signer, any handler
    { "handler": "blend", "build": "b196a39" }          // this handler+build combination
  ],
  "pins": [                          // TRANSITIONAL, see below
    { "handler": "gltf-scene", "build": "b196a39", "sha256": "<digest>",
      "not_after": "2027-07-01T00:00:00Z" }
  ]
}
```

Matching rule for `revocations` and `pins`: an entry matches a statement when
**every field the entry sets** equals the statement's field for it — an entry
with only `sha256` revokes that build whoever signed it and whatever handler
it claims; an entry with `handler` and `build` revokes that pair at any
digest. An entry that sets no fields at all matches everything and is
rejected by the verifiers (it would revoke — or worse, pin — the world).

## What is signed: the statement

The release workflow signs **per build**, over the wasm bytes people actually
execute (`forge-handler-<id>.fhr1.wasm`), never a manifest line:

```
forge-handler-csv.fhr1.wasm                     ← the artifact
forge-handler-csv.fhr1.wasm.fhr-statement.json  ← canonical statement (signed bytes)
forge-handler-csv.fhr1.wasm.fhr-statement.sig   ← detached ed25519 signature, base64
```

The statement is one line of canonical JSON — keys sorted, no spaces, **no
trailing newline**:

```json
{"artifact":"forge-handler-csv.fhr1.wasm","build":"21680a6","handler":"csv","schema":"fhr-handler-statement/1","sha256":"<64 hex>"}
```

`notAfter` (optional, RFC 3339) pins an expiry into the signature itself, so
an expired statement cannot be revived by editing the file — editing anything
breaks the signature. The signature is over these exact bytes, so the digest
cannot be swapped, the handler id cannot be renamed, and the artifact name
cannot be replayed onto another build: every field is inside the signed
material. Signing script: `scripts/sign-release.sh`.

## The verifier's contract (both SDKs)

`Verify(root, artifactPath)` returns trusted/untrusted, never an error that
could be mistaken for a pass. It fails closed — **untrusted** on:

1. a missing, malformed, or wrong-`schema` statement or signature;
2. a signature that does not verify over the statement's exact bytes;
3. a statement whose `sha256` does not match the artifact's actual bytes;
4. a signer that is not an **active, unexpired** key in `root.json`;
5. a statement matched by any `revocations` entry;
6. an expired `notAfter`;
7. the transitional path: a pin match whose `sha256` does not match, or
   whose own `not_after` has passed, or a pin whose entry omits `sha256`.

Trusted on exactly one path: **statement verifies against an active key, no
revocation matches, not expired**. The pin branch is separate and narrower —
see below.

## Migration: pins are scaffolding, not a second trust path

Every handler released so far predates signing, so `trust/root.json` may
carry **pins**: `(handler, build, sha256, not_after)` rows copied from the
released artifacts' actual digests. A pinned build verifies **only** through
its content hash — identity plus bytes, with a hard expiry that forces the
real fix — and never through its name or download URL. Pins exist so the
existing official set keeps working while releases gain signatures; each
release that ships a statement makes that handler's pin redundant, and pins
whose `not_after` has passed stop trusting anything without anyone editing
code. The end state — the only trust path, everywhere — is signatures.
