package fhr

// The trust decision's security tests (issue #8). Every way trust can fail
// must fail CLOSED: no statement, a wrong key, a tampered artifact, a
// tampered statement, a revoked build, an expired statement, an expired key,
// a non-canonical statement — and the transitional pin path, which must
// reject a hash mismatch and an expired pin just as hard.

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Two fixed ed25519 keys (seeds 1 and 2), so the tests' signatures are
// deterministic: the first is the root's trusted signer, the second signs
// the wrong-key cases.
var (
	trustPriv  = ed25519.NewKeyFromSeed(seedN(1))
	otherPriv  = ed25519.NewKeyFromSeed(seedN(2))
	trustPub   = trustPriv.Public().(ed25519.PublicKey)
	trustKeyID = "test-key-1"
)

func seedN(b byte) []byte {
	s := make([]byte, 32)
	for i := range s {
		s[i] = b
	}
	return s
}

// now is the tests' clock. Valid statements are dated long after it, so a
// test that sees expiry exercised the expiry check, not date arithmetic.
var now = time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)

func statement(artifact, handler, build, digest string) Statement {
	return Statement{
		Schema:   StatementSchema,
		Artifact: artifact,
		Handler:  handler,
		Build:    build,
		SHA256:   digest,
	}
}

// signCanonical signs s's canonical byte form — exactly what
// scripts/sign-release.sh does — and returns (statement bytes, base64
// signature), the pair a release ships.
func signCanonical(t *testing.T, s Statement, priv ed25519.PrivateKey) ([]byte, []byte) {
	t.Helper()
	canonical, err := canonicalStatement(s)
	if err != nil {
		t.Fatal(err)
	}
	sig := ed25519.Sign(priv, canonical)
	b64 := []byte(base64.StdEncoding.EncodeToString(sig))
	return canonical, b64
}

// writeArtifact lays out what a release ships: the artifact plus its signed
// statement and detached signature beside it. It returns Verify's answer
// against the minimal healthy root.
func writeArtifact(t *testing.T, dir, name string, content, stmtData, sig []byte) TrustDecision {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, content, 0o666); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+StatementExt, stmtData, 0o666); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+SignatureExt, sig, 0o666); err != nil {
		t.Fatal(err)
	}
	return Verify(rootWithKeys(), path, now)
}

// rootWithKeys: the minimal healthy root — one active key, nothing revoked,
// no pins.
func rootWithKeys() *TrustRoot {
	return &TrustRoot{
		Schema: TrustRootSchema,
		Keys: []TrustKey{{
			ID:           trustKeyID,
			PublicKeyHex: hex.EncodeToString(trustPub),
			Status:       "active",
		}},
	}
}

func artifact(wasm string) []byte { return []byte(wasm) }

func digestOf(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// The happy path: a statement signed by a trusted key over these exact
// bytes verifies — and only then.
func TestVerifyHappyPath(t *testing.T) {
	content := artifact("fake wasm bytes")
	s := statement("forge-handler-csv.fhr1.wasm", "csv", "21680a6", digestOf(content))
	stmtData, sig := signCanonical(t, s, trustPriv)
	if d := writeArtifact(t, t.TempDir(), "forge-handler-csv.fhr1.wasm", content, stmtData, sig); !d.Trusted {
		t.Fatalf("a correctly signed build must be trusted: %s", d.Why)
	}
}

// A signature from a key the root does not vouch for — same statement bytes,
// different private key — must not trust the build.
func TestVerifyWrongKey(t *testing.T) {
	content := artifact("fake wasm bytes")
	s := statement("forge-handler-csv.fhr1.wasm", "csv", "21680a6", digestOf(content))
	stmtData, sig := signCanonical(t, s, otherPriv)
	if d := writeArtifact(t, t.TempDir(), "forge-handler-csv.fhr1.wasm", content, stmtData, sig); d.Trusted {
		t.Fatal("a build signed by an unknown key must NOT be trusted")
	} else if want := "signature does not verify"; !strings.Contains(d.Why, want) {
		t.Fatalf("wrong key: Why = %q, want it to mention %q", d.Why, want)
	}
}

// The attack the whole scheme exists for: flip one byte of the executing
// bytes after signing. The signature still verifies, and the build must
// still NOT be trusted — the digest check is what stops it.
func TestVerifyTamperedArtifact(t *testing.T) {
	content := artifact("fake wasm bytes")
	s := statement("forge-handler-csv.fhr1.wasm", "csv", "21680a6", digestOf(content))
	stmtData, sig := signCanonical(t, s, trustPriv)
	tampered := artifact("fake wasm bytEs") // one byte flipped
	if d := writeArtifact(t, t.TempDir(), "forge-handler-csv.fhr1.wasm", tampered, stmtData, sig); d.Trusted {
		t.Fatal("a tampered artifact must NOT be trusted, signature or not")
	} else if want := "do not match the signed sha256"; !strings.Contains(d.Why, want) {
		t.Fatalf("tampered artifact: Why = %q, want it to mention %q", d.Why, want)
	}
}

// No statement beside the artifact — or a statement without its signature:
// untrusted, whatever the artifact is.
func TestVerifyMissingStatementOrSignature(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "forge-handler-csv.fhr1.wasm")
	if err := os.WriteFile(path, artifact("fake wasm bytes"), 0o666); err != nil {
		t.Fatal(err)
	}
	d := Verify(rootWithKeys(), path, now)
	if d.Trusted {
		t.Fatal("an artifact with no signed statement must NOT be trusted")
	}
	if want := "no signed statement"; !strings.Contains(d.Why, want) {
		t.Fatalf("missing statement: Why = %q, want it to mention %q", d.Why, want)
	}

	if err := os.WriteFile(path+StatementExt, []byte(`{"schema":"`+StatementSchema+`"}`), 0o666); err != nil {
		t.Fatal(err)
	}
	d = Verify(rootWithKeys(), path, now)
	if d.Trusted {
		t.Fatal("an artifact with no signature must NOT be trusted")
	}
	if want := "no signature"; !strings.Contains(d.Why, want) {
		t.Fatalf("missing signature: Why = %q, want it to mention %q", d.Why, want)
	}
}

// A statement whose notAfter has passed is untrusted — and because the
// expiry is inside the signed bytes, editing it back breaks the signature.
func TestVerifyExpiredStatement(t *testing.T) {
	content := artifact("fake wasm bytes")
	s := statement("forge-handler-csv.fhr1.wasm", "csv", "21680a6", digestOf(content))
	s.NotAfter = "2026-06-01T00:00:00Z" // before the tests' now
	stmtData, sig := signCanonical(t, s, trustPriv)
	dir := t.TempDir()
	if d := writeArtifact(t, dir, "forge-handler-csv.fhr1.wasm", content, stmtData, sig); d.Trusted {
		t.Fatal("an expired statement must NOT be trusted")
	} else if want := "expired"; !strings.Contains(d.Why, want) {
		t.Fatalf("expired statement: Why = %q, want it to mention %q", d.Why, want)
	}

	// The revive-it-by-editing attack: move the expiry forward, keep the
	// old signature. The bytes no longer match what was signed.
	path := filepath.Join(dir, "forge-handler-csv.fhr1.wasm")
	revived := strings.Replace(string(stmtData), "2026-06-01", "2099-06-01", 1)
	if err := os.WriteFile(path+StatementExt, []byte(revived), 0o666); err != nil {
		t.Fatal(err)
	}
	if d := Verify(rootWithKeys(), path, now); d.Trusted {
		t.Fatal("editing an expired statement's notAfter must NOT revive trust")
	}
}

// A statement whose signed digest names different bytes than the file beside
// it — one build's statement replayed onto another — is untrusted.
func TestVerifyStatementForAnotherArtifact(t *testing.T) {
	content := artifact("fake wasm bytes")
	other := artifact("different build")
	s := statement("forge-handler-csv.fhr1.wasm", "csv", "21680a6", digestOf(other))
	stmtData, sig := signCanonical(t, s, trustPriv)
	if d := writeArtifact(t, t.TempDir(), "forge-handler-csv.fhr1.wasm", content, stmtData, sig); d.Trusted {
		t.Fatal("another build's statement must NOT trust this artifact")
	}
}

// A revocation takes an otherwise-valid signature out of trust — matched on
// the digest alone, whoever signed it, whatever the handler claims. A
// rebuild the revocation does not name stays trusted.
func TestVerifyRevokedDigest(t *testing.T) {
	content := artifact("fake wasm bytes")
	s := statement("forge-handler-csv.fhr1.wasm", "csv", "21680a6", digestOf(content))
	stmtData, sig := signCanonical(t, s, trustPriv)
	root := rootWithKeys()
	root.Revocations = []Revocation{{SHA256: digestOf(content)}}
	dir := t.TempDir()
	path := filepath.Join(dir, "forge-handler-csv.fhr1.wasm")
	if err := os.WriteFile(path, content, 0o666); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+StatementExt, stmtData, 0o666); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+SignatureExt, sig, 0o666); err != nil {
		t.Fatal(err)
	}
	d := Verify(root, path, now)
	if d.Trusted {
		t.Fatal("a revoked build must NOT be trusted")
	}
	if want := "revoked"; !strings.Contains(d.Why, want) {
		t.Fatalf("revoked: Why = %q, want it to mention %q", d.Why, want)
	}

	rebuilt := artifact("rebuilt bytes")
	s2 := statement("forge-handler-csv.fhr1.wasm", "csv", "21680a6", digestOf(rebuilt))
	stmt2, sig2 := signCanonical(t, s2, trustPriv)
	if err := os.WriteFile(path, rebuilt, 0o666); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+StatementExt, stmt2, 0o666); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+SignatureExt, sig2, 0o666); err != nil {
		t.Fatal(err)
	}
	if d := Verify(root, path, now); !d.Trusted {
		t.Fatalf("a rebuild not named by the revocation stays trusted: %s", d.Why)
	}
}

// A handler+build revocation stops trusting the pair at ANY digest.
func TestVerifyRevokedHandlerBuild(t *testing.T) {
	content := artifact("fake wasm bytes")
	s := statement("forge-handler-blend.fhr1.wasm", "blend", "b196a39", digestOf(content))
	stmtData, sig := signCanonical(t, s, trustPriv)
	root := rootWithKeys()
	root.Revocations = []Revocation{{Handler: "blend", Build: "b196a39"}}
	dir := t.TempDir()
	path := filepath.Join(dir, "forge-handler-blend.fhr1.wasm")
	if err := os.WriteFile(path, content, 0o666); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+StatementExt, stmtData, 0o666); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+SignatureExt, sig, 0o666); err != nil {
		t.Fatal(err)
	}
	if d := Verify(root, path, now); d.Trusted {
		t.Fatal("a revoked handler+build must NOT be trusted")
	}
}

// The signature is over the canonical bytes, so anything else — a reordered
// field, added whitespace, a trailing newline — is a different document that
// was never signed.
func TestVerifyNonCanonicalStatement(t *testing.T) {
	content := artifact("fake wasm bytes")
	s := statement("forge-handler-csv.fhr1.wasm", "csv", "21680a6", digestOf(content))
	stmtData, sig := signCanonical(t, s, trustPriv)

	rewrite := func(t *testing.T, mangle func(map[string]any) string) TrustDecision {
		t.Helper()
		var fields map[string]any
		if err := json.Unmarshal(stmtData, &fields); err != nil {
			t.Fatal(err)
		}
		other, err := json.Marshal(mangle(fields))
		if err != nil {
			t.Fatal(err)
		}
		// The signature is NOT recomputed: whatever these bytes are, they
		// were not signed.
		return writeArtifact(t, t.TempDir(), "forge-handler-csv.fhr1.wasm", content, other, sig)
	}

	if d := rewrite(t, func(f map[string]any) string {
		b, _ := json.Marshal(map[string]any{
			"sha256": f["sha256"], "schema": f["schema"], "handler": f["handler"],
			"build": f["build"], "artifact": f["artifact"],
		})
		return string(b)
	}); d.Trusted {
		t.Fatal("a reordered statement must NOT be trusted: its bytes were not signed")
	}

	if d := rewrite(t, func(f map[string]any) string {
		b, _ := json.Marshal(f)
		return string(b) + "\n"
	}); d.Trusted {
		t.Fatal("a statement with a trailing newline must NOT be trusted: its bytes were not signed")
	}
}

// A wrong-schema document must never be read as trust data — neither a
// statement of another schema, nor a root of another schema.
func TestVerifyRejectsForeignSchema(t *testing.T) {
	content := artifact("fake wasm bytes")
	s := statement("forge-handler-csv.fhr1.wasm", "csv", "21680a6", digestOf(content))
	s.Schema = StatementSchema + "-other"
	stmtData, sig := signCanonical(t, s, trustPriv)
	if d := writeArtifact(t, t.TempDir(), "forge-handler-csv.fhr1.wasm", content, stmtData, sig); d.Trusted {
		t.Fatal("a statement of another schema must NOT be trusted")
	}

	bad, err := json.Marshal(rootWithKeys())
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(bad, &m); err != nil {
		t.Fatal(err)
	}
	m["schema"] = TrustRootSchema + "-other"
	bad, _ = json.Marshal(m)
	if _, err := LoadTrustRoot(bad); err == nil {
		t.Fatal("a trust root of another schema must refuse to load")
	}
}

// A key whose status is not "active" — revoked, or any word this code has
// never heard of — must not verify signatures.
func TestVerifyInactiveOrUnknownKeyStatus(t *testing.T) {
	content := artifact("fake wasm bytes")
	s := statement("forge-handler-csv.fhr1.wasm", "csv", "21680a6", digestOf(content))
	stmtData, sig := signCanonical(t, s, trustPriv)
	for _, status := range []string{"revoked", "compromised", "ACTIVE", ""} {
		root := rootWithKeys()
		root.Keys[0].Status = status
		path := filepath.Join(t.TempDir(), "forge-handler-csv.fhr1.wasm")
		if err := os.WriteFile(path, content, 0o666); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path+StatementExt, stmtData, 0o666); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path+SignatureExt, sig, 0o666); err != nil {
			t.Fatal(err)
		}
		if d := Verify(root, path, now); d.Trusted {
			t.Fatalf("key status %q must NOT verify signatures", status)
		}
	}
}

// An expired signing key retires everything it signed, without an edit; the
// same key inside its window still verifies.
func TestVerifyExpiredSigningKey(t *testing.T) {
	content := artifact("fake wasm bytes")
	s := statement("forge-handler-csv.fhr1.wasm", "csv", "21680a6", digestOf(content))
	stmtData, sig := signCanonical(t, s, trustPriv)
	root := rootWithKeys()
	root.Keys[0].NotAfter = "2026-12-31T00:00:00Z" // just before the tests' now
	if d := VerifyBytes(root, "forge-handler-csv.fhr1.wasm", content, stmtData, sig, now); d.Trusted {
		t.Fatal("an expired signing key must NOT verify signatures")
	} else if want := "expired"; !strings.Contains(d.Why, want) {
		t.Fatalf("expired key: Why = %q, want it to mention %q", d.Why, want)
	}
	root.Keys[0].NotAfter = "2027-01-02T00:00:00Z"
	if d := VerifyBytes(root, "forge-handler-csv.fhr1.wasm", content, stmtData, sig, now); !d.Trusted {
		t.Fatalf("the same key inside its window verifies: %s", d.Why)
	}
}

// A malformed signature — empty, truncated, or neither base64 nor hex nor
// raw — fails closed.
func TestVerifyMalformedSignature(t *testing.T) {
	content := artifact("fake wasm bytes")
	s := statement("forge-handler-csv.fhr1.wasm", "csv", "21680a6", digestOf(content))
	stmtData, sig := signCanonical(t, s, trustPriv)
	for name, bad := range map[string][]byte{
		"empty":   {},
		"short":   sig[:20],
		"garbage": []byte("not a signature at all"),
		"bad b64": []byte("!!!not-base64!!!"),
	} {
		if d := writeArtifact(t, t.TempDir(), "forge-handler-csv.fhr1.wasm", content, stmtData, bad); d.Trusted {
			t.Fatalf("%s signature must NOT be trusted", name)
		}
	}
}

// The pin path: a pre-signing build trusted by content hash alone, rejected
// the moment its bytes, its expiry or its identity disagree.
func TestVerifyPinnedBuild(t *testing.T) {
	content := artifact("pre-signing wasm bytes")
	root := &TrustRoot{
		Schema: TrustRootSchema,
		Pins: []Pin{{
			Handler:  "blend",
			Build:    "b196a39",
			SHA256:   digestOf(content),
			NotAfter: "2027-07-01T00:00:00Z",
		}},
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "forge-handler-blend.fhr1.wasm")
	if err := os.WriteFile(path, content, 0o666); err != nil {
		t.Fatal(err)
	}
	if d := VerifyPinned(root, "blend", "b196a39", path, now); !d.Trusted {
		t.Fatalf("the pinned bytes must verify through the pin: %s", d.Why)
	}

	// One byte off the pinned digest: untrusted.
	tampered := artifact("pre-signing wasm bytEz")
	if err := os.WriteFile(path, tampered, 0o666); err != nil {
		t.Fatal(err)
	}
	if d := VerifyPinned(root, "blend", "b196a39", path, now); d.Trusted {
		t.Fatal("bytes that do not match the pin's sha256 must NOT be trusted")
	}

	// Restored bytes, expired pin: untrusted.
	if err := os.WriteFile(path, content, 0o666); err != nil {
		t.Fatal(err)
	}
	if d := VerifyPinned(root, "blend", "b196a39", path, time.Date(2027, 8, 1, 0, 0, 0, 0, time.UTC)); d.Trusted {
		t.Fatal("an expired pin must NOT trust anything")
	}

	// No pin for this handler+build: untrusted.
	if d := VerifyPinned(root, "blend", "fffffff", path, now); d.Trusted {
		t.Fatal("a handler+build with no pin must NOT be trusted")
	}
}

// The pin path never consults signatures, and the signature path never
// consults pins: twoVerifier crossings that would widen either.
func TestVerifyPinAndSignaturePathsDoNotCross(t *testing.T) {
	content := artifact("fake wasm bytes")

	// A build whose pin matches but whose signed statement is absent is
	// trusted through the pin — that is its purpose — and a build with no
	// pin is NOT trusted by a signature alone when the caller asks the pin
	// question about different bytes.
	root := rootWithKeys()
	root.Pins = []Pin{{Handler: "blend", Build: "b196a39", SHA256: digestOf(content)}}
	dir := t.TempDir()
	path := filepath.Join(dir, "forge-handler-blend.fhr1.wasm")
	if err := os.WriteFile(path, content, 0o666); err != nil {
		t.Fatal(err)
	}
	if d := VerifyPinned(root, "blend", "b196a39", path, now); !d.Trusted {
		t.Fatalf("pin path answers on its own: %s", d.Why)
	}
	// ...while Verify (the signature path) still wants a statement.
	if d := Verify(root, path, now); d.Trusted {
		t.Fatal("the signature path must not trust a pin: no statement, no trust")
	}

	// And a signed statement does not rescue bytes a pin has already
	// rejected as different.
	s := statement("forge-handler-blend.fhr1.wasm", "blend", "b196a39", digestOf(content))
	stmtData, sig := signCanonical(t, s, trustPriv)
	tampered := artifact("tampered bytes")
	if err := os.WriteFile(path, tampered, 0o666); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+StatementExt, stmtData, 0o666); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+SignatureExt, sig, 0o666); err != nil {
		t.Fatal(err)
	}
	if d := VerifyPinned(root, "blend", "b196a39", path, now); d.Trusted {
		t.Fatal("a pin must not trust bytes that do not match it, signature or not")
	}
}

// Loading the trust root fails closed on shapes that would widen trust: an
// empty revocation matches everything, and a pin without a digest would
// trust a name.
func TestLoadTrustRootRejectsShapesThatWidenTrust(t *testing.T) {
	root := rootWithKeys()

	root.Revocations = []Revocation{{}}
	if b, err := json.Marshal(root); err != nil {
		t.Fatal(err)
	} else if _, err := LoadTrustRoot(b); err == nil {
		t.Fatal("an empty revocation matches everything and must refuse to load")
	}

	root.Revocations = nil
	root.Pins = []Pin{{Handler: "blend"}} // no build, no sha256
	if b, err := json.Marshal(root); err != nil {
		t.Fatal(err)
	} else if _, err := LoadTrustRoot(b); err == nil {
		t.Fatal("a pin without build+sha256 must refuse to load: it must never trust a name")
	}

	// The committed root itself parses.
	if _, err := LoadTrustRootFile("../../../trust/root.json"); err != nil {
		t.Fatalf("the committed trust root must parse: %v", err)
	}
}

// Location independence — the issue's title: the SAME signed bytes verify
// wherever the artifact sits. Nothing in the decision is a path, a URL or a
// package name except the artifact's own file name, and that is inside the
// signature.
func TestVerifyIsLocationIndependent(t *testing.T) {
	content := artifact("fake wasm bytes")
	s := statement("forge-handler-csv.fhr1.wasm", "csv", "21680a6", digestOf(content))
	stmtData, sig := signCanonical(t, s, trustPriv)

	for _, dir := range []string{"releases/download/csv-latest", "someone-elses-server/fhr", "third-party-registry"} {
		where := filepath.Join(t.TempDir(), dir)
		if err := os.MkdirAll(where, 0o777); err != nil {
			t.Fatal(err)
		}
		if d := writeArtifact(t, where, "forge-handler-csv.fhr1.wasm", content, stmtData, sig); !d.Trusted {
			t.Fatalf("signed bytes from %q must verify: the host plays no part", dir)
		}
	}
}

// A self-hosted instance's own signer: appending a second active key to the
// root lets builds it signed verify too, without weakening the first.
func TestVerifyAcceptsSecondSelfHostedSigner(t *testing.T) {
	content := artifact("self-hosted wasm bytes")
	s := statement("forge-handler-ply.fhr1.wasm", "ply", "b196a39", digestOf(content))
	stmtData, sig := signCanonical(t, s, otherPriv) // signed by the OTHER key

	// The stock root does not know it.
	if d := writeArtifact(t, t.TempDir(), "forge-handler-ply.fhr1.wasm", content, stmtData, sig); d.Trusted {
		t.Fatal("a key not in the root must NOT verify")
	}

	// A self-hosted root that appends it trusts both signers.
	root := rootWithKeys()
	root.Keys = append(root.Keys, TrustKey{
		ID:           "acme-self-hosted",
		PublicKeyHex: hex.EncodeToString(otherPriv.Public().(ed25519.PublicKey)),
		Status:       "active",
	})
	path := filepath.Join(t.TempDir(), "forge-handler-ply.fhr1.wasm")
	if err := os.WriteFile(path, content, 0o666); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+StatementExt, stmtData, 0o666); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+SignatureExt, sig, 0o666); err != nil {
		t.Fatal(err)
	}
	if d := Verify(root, path, now); !d.Trusted {
		t.Fatalf("a root with the self-hosted signer appended verifies its builds: %s", d.Why)
	}

	// Revoking the digest still wins, over every signer.
	root.Revocations = []Revocation{{SHA256: digestOf(content)}}
	if d := Verify(root, path, now); d.Trusted {
		t.Fatal("revocation outranks every signer")
	}
}
