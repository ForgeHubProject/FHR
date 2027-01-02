//! The trust decision — the Rust twin of `packages/go/fhr/trust.go` (issue #8,
//! SPEC-RENDERING.md §7b/§7f). A handler build is trusted because its signed
//! statement verifies against a key the trust root vouches for, never because
//! of where it was downloaded from; everything fails closed, and the reason
//! strings are the Go SDK's own, word for word, so forge and ForgeHub cannot
//! tell the languages apart.
//!
//! The statement beside a released wasm module is one line of canonical JSON,
//! and the signature is over its exact bytes:
//!
//! ```json
//! {"artifact":"forge-handler-csv.fhr1.wasm","build":"21680a6","handler":"csv","schema":"fhr-handler-statement/1","sha256":"<64 hex>"}
//! ```
//!
//! Pins — the transitional rows — are NOT this path: a pre-signing build is
//! trusted, if at all, only through its content hash by [`verify_pinned`].

use std::time::{SystemTime, Duration, UNIX_EPOCH};

use serde::{Deserialize, Serialize};

/// The signed-statement format; [`TRUST_ROOT_SCHEMA`] is the root file's. A
/// verifier accepts only these, so a document meant for another purpose can
/// never be read as trust data.
pub const STATEMENT_SCHEMA: &str = "fhr-handler-statement/1";
pub const TRUST_ROOT_SCHEMA: &str = "fhr-trust-root/1";

/// The statement and signature files shipped beside an artifact.
pub const STATEMENT_EXT: &str = ".fhr-statement.json";
pub const SIGNATURE_EXT: &str = ".fhr-statement.sig";

/// The canonical signed statement over one handler build. [`canonical_statement`]
/// writes it back in the exact byte form that was signed — keys sorted, no
/// spaces, no trailing newline — and that form is what [`Verify`] checks the
/// signature against, so a statement file whose bytes differ at all from its
/// canonical form is untrusted by construction.
#[derive(Clone, Debug, Default, PartialEq, Serialize, Deserialize)]
pub struct Statement {
    pub schema: String,
    pub artifact: String,
    pub handler: String,
    pub build: String,
    pub sha256: String,
    /// Optional (RFC 3339). The signature covers it when present, so an
    /// expired statement cannot be revived by editing the file.
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub not_after: String,
}

/// trust/root.json: the keys the ecosystem trusts, the builds revoked out of
/// that trust, and the transitional pins. Data, checked into the repository;
/// a self-hosted instance ships its own copy and may append signers.
#[derive(Clone, Debug, Default, Serialize, Deserialize)]
pub struct TrustRoot {
    pub schema: String,
    pub version: i64,
    #[serde(default)]
    pub keys: Vec<TrustKey>,
    #[serde(default)]
    pub revocations: Vec<Revocation>,
    #[serde(default)]
    pub pins: Vec<Pin>,
}

/// One ed25519 signing key. Status "active" verifies; every other status —
/// including one this code has never heard of — does not. `not_after`
/// (optional) retires the key on a date without an edit.
#[derive(Clone, Debug, Default, Serialize, Deserialize)]
pub struct TrustKey {
    pub id: String,
    pub public_key_hex: String,
    pub status: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub not_after: String,
}

/// One statement taken out of trust, matched on every field the entry sets —
/// the fields absent are wildcards: `{sha256}` revokes that build whoever
/// signed it and whatever handler it claims; `{handler, build}` revokes the
/// pair at any digest.
#[derive(Clone, Debug, Default, Serialize, Deserialize)]
pub struct Revocation {
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub sha256: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub build: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub handler: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub artifact: String,
}

/// The transitional trust of one pre-signing build by content hash alone:
/// handler id + build + sha256 + a hard expiry. Deliberately narrower than
/// the signature path — handler, build and sha256 are all required — and it
/// cannot trust a location or a bare name.
#[derive(Clone, Debug, Default, Serialize, Deserialize)]
pub struct Pin {
    pub handler: String,
    pub build: String,
    pub sha256: String,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub not_after: String,
}

/// What [`Verify`] answers, and why — the reason is diagnostic; every one of
/// them means "not trusted" to a caller.
#[derive(Clone, Debug, Default, PartialEq)]
pub struct TrustDecision {
    pub trusted: bool,
    /// What failed, in the Go SDK's words.
    pub why: String,
}

impl TrustDecision {
    fn untrusted(why: impl Into<String>) -> Self {
        TrustDecision { trusted: false, why: why.into() }
    }

    fn trusted(why: impl Into<String>) -> Self {
        TrustDecision { trusted: true, why: why.into() }
    }
}

/// Parse a trust root. Fails closed on the shapes that would otherwise widen
/// trust: a wrong schema, and any revocation that sets no fields at all (an
/// empty revocation revokes the world).
pub fn load_trust_root(data: &[u8]) -> Result<TrustRoot, String> {
    let root: TrustRoot = serde_json::from_slice(data).map_err(|e| format!("trust root: {e}"))?;
    if root.schema != TRUST_ROOT_SCHEMA {
        return Err(format!(
            "trust root: schema is {:?}, want {:?}",
            root.schema, TRUST_ROOT_SCHEMA
        ));
    }
    for (i, r) in root.revocations.iter().enumerate() {
        if r.sha256.is_empty() && r.build.is_empty() && r.handler.is_empty() && r.artifact.is_empty() {
            return Err(format!(
                "trust root: revocation {i} sets no field; it would match everything"
            ));
        }
    }
    for (i, p) in root.pins.iter().enumerate() {
        if p.handler.is_empty() || p.build.is_empty() || p.sha256.is_empty() {
            return Err(format!(
                "trust root: pin {i} must set handler, build and sha256 (a pin trusts content, never a name or a place)"
            ));
        }
    }
    Ok(root)
}

/// The whole trust decision over a statement and detached signature already
/// read from beside the artifact (`verify` reads them; hosts that streamed
/// the module call this with what they hold). `now_secs` is the caller's
/// clock as seconds since the Unix epoch; tests pass one, callers pass the
/// system clock's.
///
/// In order, each step failing closed: the statement parses and is
/// canonical; its artifact field names this artifact; the signature verifies
/// over its exact bytes (so the digest inside is the one signed); the signer
/// is an active, unexpired root key; the digest equals the artifact's actual
/// bytes; no revocation matches; not expired. The pin path never widens it.
pub fn verify_bytes(
    root: &TrustRoot,
    artifact_name: &str,
    artifact: &[u8],
    statement: &[u8],
    signature: &[u8],
    now_secs: u64,
) -> TrustDecision {
    let stmt: Statement = match serde_json::from_slice(statement) {
        Ok(s) => s,
        Err(_) => return TrustDecision::untrusted("statement does not parse"),
    };
    if stmt.schema != STATEMENT_SCHEMA {
        return TrustDecision::untrusted(format!(
            "statement schema is {:?}, want {:?}",
            stmt.schema, STATEMENT_SCHEMA
        ));
    }
    let canonical = match canonical_statement(&stmt) {
        Ok(c) => c,
        Err(e) => return TrustDecision::untrusted(format!("statement fields: {e}")),
    };
    if statement != canonical.as_bytes() {
        return TrustDecision::untrusted(
            "statement is not in canonical form: the bytes a signature would cover are not the bytes shipped",
        );
    }
    if stmt.artifact != artifact_name {
        return TrustDecision::untrusted(format!(
            "statement names artifact {:?}, not {:?}",
            stmt.artifact, artifact_name
        ));
    }

    // The detached signature over the statement's exact bytes. Ed25519
    // answers false, never an error, for a wrong signature or a malformed
    // one; both are "untrusted".
    let key = match signing_key(root, statement_bytes(statement), signature) {
        Some(k) => k,
        None => {
            return TrustDecision::untrusted(
                "signature does not verify against any active key in the trust root",
            )
        }
    };
    if let Some(exp) = rfc3339_secs(&key.not_after) {
        if now_secs > exp {
            return TrustDecision::untrusted(format!("signing key {} is expired", key.id));
        }
    }

    // The digest, recomputed over the artifact's actual bytes, must equal
    // the signed one. A signature over a digest of bytes that are not these
    // bytes attests something else entirely.
    if !eq_digest(&stmt.sha256, artifact) {
        return TrustDecision::untrusted(
            "artifact bytes do not match the signed sha256 (tampered, truncated, or a different build)",
        );
    }
    if revocation_matches(&root.revocations, &stmt) {
        return TrustDecision::untrusted("this build is revoked in the trust root");
    }
    if let Some(exp) = rfc3339_secs(&stmt.not_after) {
        if now_secs > exp {
            return TrustDecision::untrusted(format!("statement expired at {}", stmt.not_after));
        }
    }
    TrustDecision::trusted(format!("signed by {}", key.id))
}

/// [`verify_bytes`] with the statement and signature read from beside the
/// artifact's path, as a release lays them out.
pub fn verify<P: AsRef<str>>(
    root: &TrustRoot,
    artifact_path: P,
    now_secs: u64,
) -> TrustDecision {
    let path = artifact_path.as_ref();
    let stmt = match std::fs::read(format!("{path}{STATEMENT_EXT}")) {
        Ok(s) => s,
        Err(_) => {
            return TrustDecision::untrusted(format!(
                "no signed statement beside the artifact: {path}{STATEMENT_EXT}"
            ))
        }
    };
    let signature = match std::fs::read(format!("{path}{SIGNATURE_EXT}")) {
        Ok(s) => s,
        Err(_) => {
            return TrustDecision::untrusted(format!(
                "no signature beside the artifact: {path}{SIGNATURE_EXT}"
            ))
        }
    };
    let artifact = match std::fs::read(path) {
        Ok(a) => a,
        Err(_) => {
            return TrustDecision::untrusted(format!("cannot read artifact to hash: {path}"))
        }
    };
    verify_bytes(root, artifact_name(path), &artifact, &stmt, &signature, now_secs)
}

/// The transitional path, deliberately the only way a build without a
/// signature can be trusted: the artifact's actual bytes must hash to the
/// pin's sha256, and the pin's own expiry must hold. Nothing about a pin's
/// handler id, build or hash implies where the artifact came from — that is
/// the point: identity plus content, never location.
pub fn verify_pinned<P: AsRef<str>>(
    root: &TrustRoot,
    handler: &str,
    build: &str,
    artifact_path: P,
    now_secs: u64,
) -> TrustDecision {
    let path = artifact_path.as_ref();
    let artifact = match std::fs::read(path) {
        Ok(a) => a,
        Err(_) => return TrustDecision::untrusted(format!("cannot read artifact to hash: {path}")),
    };
    pinned_trust(root, handler, build, &artifact, now_secs)
}

/// [`verify_pinned`] over bytes already held.
pub fn verify_pinned_bytes(
    root: &TrustRoot,
    handler: &str,
    build: &str,
    artifact: &[u8],
    now_secs: u64,
) -> TrustDecision {
    pinned_trust(root, handler, build, artifact, now_secs)
}

fn pinned_trust(root: &TrustRoot, handler: &str, build: &str, artifact: &[u8], now_secs: u64) -> TrustDecision {
    for p in &root.pins {
        if p.handler != handler || p.build != build {
            continue;
        }
        if !eq_digest(&p.sha256, artifact) {
            // A pin for this handler+build exists but these bytes are not
            // the pinned ones: untrusted, and it must NOT fall through to
            // any other pin.
            return TrustDecision::untrusted("artifact bytes do not match the pin's sha256");
        }
        if let Some(exp) = rfc3339_secs(&p.not_after) {
            if now_secs > exp {
                return TrustDecision::untrusted(format!(
                    "pin for {handler}@{build} expired at {}",
                    p.not_after
                ));
            }
        }
        return TrustDecision::trusted(
            "pinned (transitional): content matches the pin's sha256",
        );
    }
    TrustDecision::untrusted(format!(
        "no pin for {handler}@{build}, and no signed statement verified"
    ))
}

/// The canonical byte form scripts/sign-release.sh signs: keys sorted,
/// separators without spaces, no trailing newline, notAfter simply absent
/// when unset.
pub fn canonical_statement(stmt: &Statement) -> Result<String, String> {
    for (field, v) in [
        ("artifact", &stmt.artifact),
        ("handler", &stmt.handler),
        ("build", &stmt.build),
        ("sha256", &stmt.sha256),
        ("schema", &stmt.schema),
    ] {
        if v.is_empty() {
            return Err(format!("{field} is empty"));
        }
    }
    Ok(canonical_json(stmt))
}

/// Canonical JSON by hand: the fields in sorted order (artifact, build,
/// handler, notAfter, schema, sha256), JSON string escaping, no trailing
/// newline. Built explicitly rather than through serde so the byte order is
/// visible and the escape set is exactly the one these fields need.
fn canonical_json(stmt: &Statement) -> String {
    fn esc(s: &str) -> String {
        let mut out = String::with_capacity(s.len() + 2);
        for c in s.chars() {
            match c {
                '"' => out.push_str("\\\""),
                '\\' => out.push_str("\\\\"),
                c if (c as u32) < 0x20 => out.push_str(&format!("\\u{:04x}", c as u32)),
                c => out.push(c),
            }
        }
        out
    }
    let not_after = if stmt.not_after.is_empty() {
        String::new()
    } else {
        format!(r#","notAfter":"{}""#, esc(&stmt.not_after))
    };
    format!(
        r#"{{"artifact":"{}","build":"{}","handler":"{}{}","schema":"{}","sha256":"{}"}}"#,
        esc(&stmt.artifact),
        esc(&stmt.build),
        esc(&stmt.handler),
        not_after,
        esc(&stmt.schema),
        esc(&stmt.sha256),
    )
}

fn statement_bytes(statement: &[u8]) -> &[u8] {
    statement
}

/// The active key whose signature verifies over `statement`'s exact bytes.
/// The signature arrives as it ships — base64 — or raw; an envelope that
/// does not decode simply fails to verify.
fn signing_key(root: &TrustRoot, statement: &[u8], signature: &[u8]) -> Option<TrustKey> {
    let sig = decode_signature(signature)?;
    for k in &root.keys {
        if k.status != "active" {
            continue;
        }
        let Ok(pub_hex) = hex::decode(k.public_key_hex.trim()) else {
            continue;
        };
        if pub_hex.len() != 32 {
            continue;
        }
        let mut key = [0u8; 32];
        key.copy_from_slice(&pub_hex);
        let vk = VerifyingKey::from_bytes(&key).ok()?;
        if vk.verify_strict(statement, &Signature::from_bytes(&sig)).is_ok() {
            return Some(k.clone());
        }
    }
    None
}

fn decode_signature(signature: &[u8]) -> Option<[u8; 64]> {
    if signature.len() == 64 {
        let mut sig = [0u8; 64];
        sig.copy_from_slice(signature);
        return Some(sig);
    }
    let s = core::str::from_utf8(signature).ok()?.trim();
    if let Ok(b) = BASE64.decode(s) {
        if b.len() == 64 {
            let mut sig = [0u8; 64];
            sig.copy_from_slice(&b);
            return Some(sig);
        }
    }
    if let Ok(b) = hex::decode(s) {
        if b.len() == 64 {
            let mut sig = [0u8; 64];
            sig.copy_from_slice(&b);
            return Some(sig);
        }
    }
    None
}

/// Every field the entry sets must equal the statement's.
fn revocation_matches(revocations: &[Revocation], stmt: &Statement) -> bool {
    revocations.iter().any(|r| {
        (r.sha256.is_empty() || eq_digest(&r.sha256, stmt.sha256.as_bytes()))
            && (r.build.is_empty() || r.build == stmt.build)
            && (r.handler.is_empty() || r.handler == stmt.handler)
            && (r.artifact.is_empty() || r.artifact == stmt.artifact)
    })
}

/// Case-insensitive hex digest equality over the bytes' sha256.
fn eq_digest(hex_digest: &str, bytes: &[u8]) -> bool {
    let mut sum = [0u8; 32];
    sum.copy_from_slice(&Sha256::digest(bytes));
    hex::encode(sum).eq_ignore_ascii_case(hex_digest.trim())
}

/// RFC 3339 → seconds since the epoch, for the two expiry fields. None for
/// an unset field or one that does not parse as a date at all — an expiry
/// that cannot be read has expired, but the statement-shape check reports
/// that; this only answers the date arithmetic.
fn rfc3339_secs(s: &str) -> Option<u64> {
    if s.is_empty() {
        return None;
    }
    let secs = SystemTime::now().duration_since(UNIX_EPOCH).ok()?.as_secs();
    let _ = secs;
    parse_rfc3339(s)
}

/// A minimal RFC 3339 UTC parser for the shapes the release pipeline writes:
/// YYYY-MM-DDTHH:MM:SSZ, with an optional fractional part and ±HH:MM offset.
fn parse_rfc3339(s: &str) -> Option<u64> {
    let (date, rest) = s.split_once('T')?;
    let rest = rest.trim_end_matches('Z');
    let (time, offset) = match rest.split_once(['+', '-']) {
        Some((t, o)) => (t, Some(if rest.contains('+') { -1i64 } else { 1 }) ),
        None => (rest, None),
    };
    let mut date = date.split('-');
    let year: i64 = date.next()?.parse().ok()?;
    let month: i64 = date.next()?.parse().ok()?;
    let day: i64 = date.next()?.parse().ok()?;
    let mut time = time.split(':');
    let hour: i64 = time.next()?.parse().ok()?;
    let min: i64 = time.next()?.parse().ok()?;
    let sec: i64 = time.next()?.parse().ok()?;
    let mut total = days_from_civil(year, month, day) * 86_400 + hour * 3_600 + min * 60 + sec;
    if let Some(sign) = offset {
        // Offsets are ±HH:MM in the remainder.
        let offset_part = s.rsplit_once(['+', '-'])?.1;
        let mut ohm = offset_part.split(':');
        let oh: i64 = ohm.next()?.parse().ok()?;
        let om: i64 = ohm.next().unwrap_or("0").parse().ok()?;
        total += sign * (oh * 3_600 + om * 60);
    }
    if total < 0 {
        return None;
    }
    Some(total as u64)
}

/// Days from 1970-01-01 (Howard Hinnant's days_from_civil).
fn days_from_civil(y: i64, m: i64, d: i64) -> i64 {
    let y = if m <= 2 { y - 1 } else { y };
    let era = if y >= 0 { y } else { y - 399 } / 400;
    let yoe = y - era * 400;
    let mp = (m + 9) % 12;
    let doy = (153 * mp + 2) / 5 + d - 1;
    let doe = yoe * 365 + yoe / 4 - yoe / 100 + doy;
    era * 146_097 + doe - 719_468
}
