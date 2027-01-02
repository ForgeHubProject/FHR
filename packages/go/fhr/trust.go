package fhr

// The trust index (issue #8, SPEC-RENDERING.md §7b/§7f): a handler build is
// trusted because its signed statement verifies against a key trust/root.json
// vouches for — never because of where it was downloaded from.
//
// The statement shipped beside a released wasm module (see
// scripts/sign-release.sh and trust/README.md) is one line of canonical JSON,
// and the signature is over its exact bytes:
//
//	{"artifact":"forge-handler-csv.fhr1.wasm","build":"21680a6","handler":"csv","schema":"fhr-handler-statement/1","sha256":"<64 hex>"}
//
// so nothing inside it — least of all the sha256 of the bytes that execute —
// can be edited without breaking the signature. Verify fails CLOSED: a
// missing, malformed, unsigned, wrongly signed, revoked, expired or
// hash-mismatched statement all answer Untrusted, and the caller learns why
// only for its own diagnostics. Trusted requires exactly one path: signature
// over the exact statement bytes by an active, unexpired root key, digest
// equal to the artifact's actual bytes, no revocation matching, not expired.
//
// Pins — the transitional rows in trust/root.json — are NOT this path. A pin
// trusts a pre-signing build through its content hash alone (handler id +
// build + sha256 + a hard expiry), because those builds predate signatures;
// it is deliberately narrower than the signature path and cannot be extended
// to trust a location or a name. See trust/README.md.

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"time"
)

// StatementSchema names the signed-statement format; TrustRootSchema the root
// file's. A verifier accepts only these, so a document meant for another
// purpose can never be read as trust data.
const (
	StatementSchema = "fhr-handler-statement/1"
	TrustRootSchema = "fhr-trust-root/1"
	StatementExt    = ".fhr-statement.json"
	SignatureExt    = ".fhr-statement.sig"
)

// Statement is the canonical signed statement over one handler build.
// canonicalStatement writes it back in the exact byte form that was signed —
// keys sorted, no spaces, no trailing newline — and that form is what Verify
// checks the signature against, so a statement file whose bytes differ at all
// from its canonical form is untrusted by construction.
type Statement struct {
	Schema   string `json:"schema"`
	Artifact string `json:"artifact"`
	Handler  string `json:"handler"`
	Build    string `json:"build"`
	SHA256   string `json:"sha256"`
	// NotAfter is optional (RFC 3339). The signature covers it when present,
	// so an expired statement cannot be revived by editing the file.
	NotAfter string `json:"notAfter,omitempty"`
}

// TrustRoot is trust/root.json: the keys the ecosystem trusts, the builds
// revoked out of that trust, and the transitional pins. It is data, checked
// into this repository; a self-hosted instance ships its own copy and may
// append signers to it. See trust/README.md for the schema and the matching
// rule.
type TrustRoot struct {
	Schema      string       `json:"schema"`
	Version     int          `json:"version"`
	Keys        []TrustKey   `json:"keys"`
	Revocations []Revocation `json:"revocations"`
	Pins        []Pin        `json:"pins"`
}

// TrustKey is one ed25519 signing key. Status "revoked" removes it from
// trust; NotAfter (optional) retires it on a date without an edit. Any
// status other than "active" — including one this code has never heard of —
// is distrust.
type TrustKey struct {
	ID           string `json:"id"`
	PublicKeyHex string `json:"public_key_hex"`
	Status       string `json:"status"`
	NotAfter     string `json:"not_after,omitempty"`
}

// Revocation takes one signed statement out of trust, on any fields it sets:
// every field present must equal the statement's, and the fields absent are
// wildcards — {sha256} revokes that build whoever signed it and whatever
// handler it claims; {handler, build} revokes the pair at any digest.
type Revocation struct {
	SHA256  string `json:"sha256,omitempty"`
	Build   string `json:"build,omitempty"`
	Handler string `json:"handler,omitempty"`
	// Artifact too, so a whole artifact name can be revoked; rare, but it
	// costs nothing and keeps the rule uniform.
	Artifact string `json:"artifact,omitempty"`
}

// Pin is the transitional trust of one pre-signing build by content hash
// alone: handler id + build + sha256 + a hard expiry. It exists so the
// official set released before signatures keeps working while releases gain
// them; it is deliberately narrower than the signature path — Build and
// SHA256 are required — and it cannot trust a location or a bare name.
type Pin struct {
	Handler  string `json:"handler"`
	Build    string `json:"build"`
	SHA256   string `json:"sha256"`
	NotAfter string `json:"not_after,omitempty"`
}

// TrustDecision is what Verify answers, and why — the reason is diagnostic;
// every one of them means "not trusted" to a caller.
type TrustDecision struct {
	Trusted bool
	// Why says what failed. It names security-relevant facts only — which
	// check failed, and for key problems the key id from the root, never
	// anything from the untrusted statement beyond what the check needed.
	Why string
}

// LoadTrustRoot parses a trust root file. It fails closed on the shapes that
// would otherwise widen trust: a wrong schema, and any revocation that sets
// no fields at all (an empty revocation revokes the world).
func LoadTrustRoot(data []byte) (*TrustRoot, error) {
	var root TrustRoot
	if err := json.Unmarshal(data, &root); err != nil {
		return nil, fmt.Errorf("trust root: %w", err)
	}
	if root.Schema != TrustRootSchema {
		return nil, fmt.Errorf("trust root: schema is %q, want %q", root.Schema, TrustRootSchema)
	}
	for i, r := range root.Revocations {
		if r.SHA256 == "" && r.Build == "" && r.Handler == "" && r.Artifact == "" {
			return nil, fmt.Errorf("trust root: revocation %d sets no field; it would match everything", i)
		}
	}
	for i, p := range root.Pins {
		if p.Handler == "" || p.Build == "" || p.SHA256 == "" {
			return nil, fmt.Errorf("trust root: pin %d must set handler, build and sha256 (a pin trusts content, never a name or a place)", i)
		}
	}
	return &root, nil
}

// LoadTrustRootFile reads and parses trust/root.json from disk.
func LoadTrustRootFile(path string) (*TrustRoot, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return LoadTrustRoot(data)
}

// Verify attests the artifact at artifactPath against a trust root, reading
// the statement and signature shipped beside it (artifactPath + the
// .fhr-statement extensions). now is the caller's clock; tests pass one,
// callers pass time.Now.
func Verify(root *TrustRoot, artifactPath string, now time.Time) TrustDecision {
	stmtData, err := os.ReadFile(artifactPath + StatementExt)
	if err != nil {
		return TrustDecision{Why: "no signed statement beside the artifact: " + artifactPath + StatementExt}
	}
	sig, err := os.ReadFile(artifactPath + SignatureExt)
	if err != nil {
		return TrustDecision{Why: "no signature beside the artifact: " + artifactPath + SignatureExt}
	}
	artifact, err := os.ReadFile(artifactPath)
	if err != nil {
		return TrustDecision{Why: "cannot read artifact to hash: " + err.Error()}
	}
	return decide(root, artifactName(artifactPath), artifact, stmtData, sig, now)
}

// VerifyBytes is Verify for a caller that already holds the artifact's bytes
// (a host that streamed the module) and its detached statement: the digest is
// computed over what will actually execute, not over whatever re-reading the
// path would find now.
func VerifyBytes(root *TrustRoot, artifactName string, artifact, statement, signature []byte, now time.Time) TrustDecision {
	return decide(root, artifactName, artifact, statement, signature, now)
}

// artifactName is the file name only: the statement's artifact field is
// checked against it, so a statement cannot be replayed onto a build of
// another name even through a path that happens to end differently.
func artifactName(path string) string {
	name := path
	if i := strings.LastIndexByte(name, '/'); i >= 0 {
		name = name[i+1:]
	}
	if i := strings.LastIndexByte(name, '\\'); i >= 0 {
		name = name[i+1:]
	}
	return name
}

// decide is the whole trust decision, in order, each step failing closed:
// the statement parses and is canonical; its artifact field names this
// artifact; the signature verifies over its exact bytes (so the digest inside
// is the one signed); the signer is an active, unexpired root key; the digest
// equals the artifact's actual bytes; no revocation matches; not expired. A
// build that predates signing is trusted, if at all, only by VerifyPinned —
// decide never widens to it.
func decide(root *TrustRoot, artifactName string, artifact, stmtData, sig []byte, now time.Time) TrustDecision {
	var stmt Statement
	if err := json.Unmarshal(stmtData, &stmt); err != nil {
		return TrustDecision{Why: "statement does not parse"}
	}
	if stmt.Schema != StatementSchema {
		return TrustDecision{Why: fmt.Sprintf("statement schema is %q, want %q", stmt.Schema, StatementSchema)}
	}
	canonical, err := canonicalStatement(stmt)
	if err != nil {
		return TrustDecision{Why: "statement fields: " + err.Error()}
	}
	if !bytes.Equal(stmtData, canonical) {
		return TrustDecision{Why: "statement is not in canonical form: the bytes a signature would cover are not the bytes shipped"}
	}
	if stmt.Artifact != artifactName {
		return TrustDecision{Why: fmt.Sprintf("statement names artifact %q, not %q", stmt.Artifact, artifactName)}
	}

	// The detached signature over the statement's exact bytes. Ed25519
	// answers false, never an error, for a wrong signature or a malformed
	// one; both are "untrusted".
	key, ok := signingKey(root, stmtData, sig)
	if !ok {
		return TrustDecision{Why: "signature does not verify against any active key in the trust root"}
	}
	if key.NotAfter != "" {
		exp, err := time.Parse(time.RFC3339, key.NotAfter)
		if err != nil || now.After(exp) {
			return TrustDecision{Why: fmt.Sprintf("signing key %s is expired", key.ID)}
		}
	}

	// The digest, recomputed over the artifact's actual bytes, must equal
	// the signed one. A signature over a digest of bytes that are not these
	// bytes attests something else entirely.
	got := sha256.Sum256(artifact)
	if !strings.EqualFold(stmt.SHA256, hex.EncodeToString(got[:])) {
		return TrustDecision{Why: "artifact bytes do not match the signed sha256 (tampered, truncated, or a different build)"}
	}

	if revocationMatches(root.Revocations, stmt) {
		return TrustDecision{Why: "this build is revoked in the trust root"}
	}
	if stmt.NotAfter != "" {
		exp, err := time.Parse(time.RFC3339, stmt.NotAfter)
		if err != nil {
			return TrustDecision{Why: "statement notAfter does not parse as RFC 3339"}
		}
		if now.After(exp) {
			return TrustDecision{Why: fmt.Sprintf("statement expired at %s", stmt.NotAfter)}
		}
	}
	return TrustDecision{Trusted: true, Why: "signed by " + key.ID}
}

// signingKey finds the active key whose signature verifies over stmtData's
// exact bytes. signature arrives as it ships — base64 — or as raw or hex
// bytes; every envelope that does not decode simply fails to verify.
func signingKey(root *TrustRoot, stmtData, signature []byte) (TrustKey, bool) {
	sig := decodeSignature(signature)
	for _, k := range root.Keys {
		if k.Status != "active" {
			continue
		}
		pub, err := decodePublicKey(k.PublicKeyHex)
		if err != nil {
			continue
		}
		if ed25519.Verify(pub, stmtData, sig) {
			return k, true
		}
	}
	return TrustKey{}, false
}

// decodeSignature unwraps the envelope the signature ships in: raw 64 bytes
// as-is, then base64 (what scripts/sign-release.sh writes), then hex.
func decodeSignature(signature []byte) []byte {
	if len(signature) == ed25519.SignatureSize {
		return signature
	}
	s := strings.TrimSpace(string(signature))
	if b, err := base64.StdEncoding.DecodeString(s); err == nil && len(b) == ed25519.SignatureSize {
		return b
	}
	if b, err := hex.DecodeString(s); err == nil && len(b) == ed25519.SignatureSize {
		return b
	}
	return signature
}

// decodePublicKey parses the raw 32-byte RFC 8032 form the root stores.
func decodePublicKey(hexKey string) (ed25519.PublicKey, error) {
	raw, err := hex.DecodeString(strings.TrimSpace(hexKey))
	if err != nil {
		return nil, err
	}
	if len(raw) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("public key is %d bytes, want %d", len(raw), ed25519.PublicKeySize)
	}
	return ed25519.PublicKey(raw), nil
}

// revocationMatches: every field the entry sets must equal the statement's.
func revocationMatches(revocations []Revocation, stmt Statement) bool {
	for _, r := range revocations {
		if r.SHA256 != "" && !strings.EqualFold(r.SHA256, stmt.SHA256) {
			continue
		}
		if r.Build != "" && r.Build != stmt.Build {
			continue
		}
		if r.Handler != "" && r.Handler != stmt.Handler {
			continue
		}
		if r.Artifact != "" && r.Artifact != stmt.Artifact {
			continue
		}
		return true
	}
	return false
}

// canonicalStatement writes the exact byte form scripts/sign-release.sh
// signs: keys sorted, separators without spaces, no trailing newline, and
// notAfter simply absent when unset. Struct-field order is already the
// sorted order.
func canonicalStatement(stmt Statement) ([]byte, error) {
	for field, v := range map[string]string{
		"artifact": stmt.Artifact,
		"handler":  stmt.Handler,
		"build":    stmt.Build,
		"sha256":   stmt.SHA256,
		"schema":   stmt.Schema,
	} {
		if v == "" {
			return nil, fmt.Errorf("%s is empty", field)
		}
	}
	return json.Marshal(struct {
		Artifact string `json:"artifact"`
		Build    string `json:"build"`
		Handler  string `json:"handler"`
		NotAfter string `json:"notAfter,omitempty"`
		Schema   string `json:"schema"`
		SHA256   string `json:"sha256"`
	}{
		Artifact: stmt.Artifact,
		Build:    stmt.Build,
		Handler:  stmt.Handler,
		NotAfter: stmt.NotAfter,
		Schema:   stmt.Schema,
		SHA256:   stmt.SHA256,
	})
}

// VerifyPinned is the transitional path, deliberately the only way a build
// without a signature can be trusted: the artifact's actual bytes must hash
// to the pin's sha256, and the pin's own expiry must hold. Nothing about a
// pin's handler id, build or hash implies where the artifact came from —
// that is the point: identity plus content, never location.
func VerifyPinned(root *TrustRoot, handlerID, build, artifactPath string, now time.Time) TrustDecision {
	data, err := os.ReadFile(artifactPath)
	if err != nil {
		return TrustDecision{Why: "cannot read artifact to hash: " + err.Error()}
	}
	sum := sha256.Sum256(data)
	return pinnedTrust(root, handlerID, build, hex.EncodeToString(sum[:]), now)
}

// pinnedTrust is VerifyPinned over a digest already computed.
func pinnedTrust(root *TrustRoot, handlerID, build, digestHex string, now time.Time) TrustDecision {
	for _, p := range root.Pins {
		if p.Handler != handlerID || p.Build != build {
			continue
		}
		if !strings.EqualFold(p.SHA256, digestHex) {
			// A pin for this handler+build exists but these bytes are not
			// the pinned ones: untrusted, and it must NOT fall through to
			// any other pin.
			return TrustDecision{Why: "artifact bytes do not match the pin's sha256"}
		}
		if p.NotAfter != "" {
			exp, err := time.Parse(time.RFC3339, p.NotAfter)
			if err != nil || now.After(exp) {
				return TrustDecision{Why: fmt.Sprintf("pin for %s@%s expired at %s", handlerID, build, p.NotAfter)}
			}
		}
		return TrustDecision{Trusted: true, Why: "pinned (transitional): content matches the pin's sha256"}
	}
	return TrustDecision{Why: fmt.Sprintf("no pin for %s@%s, and no signed statement verified", handlerID, build)}
}
