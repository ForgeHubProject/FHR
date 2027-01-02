#!/bin/sh
# Sign one handler build for the fhr-official trust index (issue #8,
# SPEC-RENDERING.md §7b/§7f).
#
# For each wasm module named on the command line this writes
# <module>.fhr-statement.json — the signed statement — and
# <module>.fhr-statement.sig — its detached ed25519 signature, base64. Both
# go to the release next to the artifact they attest.
#
# The statement is one line of canonical JSON: keys sorted, no spaces, and
# crucially NO trailing newline — the verifier hashes exactly these bytes.
# Signing them is what makes the signature cover every field — artifact
# name, handler id, build SHA, the sha256 of the module's bytes and (when
# set) the notAfter expiry — so none can be edited without breaking it. A
# verifier rebuilds this exact form and fails closed on anything else
# (trust.md).
#
# The signing key is ed25519, PKCS#8 PEM:
#   - env FHR_SIGNING_KEY: path to the key (default trust/signing/key.pem)
#   - the release workflow generates the key on first run and prints its
#     public half; key custody beyond that is issue #8's open human decision.
#
# Usage: sign-release.sh <forge-handler-<id>.fhr1.wasm>...
set -eu

key=${FHR_SIGNING_KEY:-trust/signing/key.pem}
if [ ! -f "$key" ]; then
	echo "no signing key at $key" >&2
	echo "generate one with: openssl genpkey -algorithm ed25519 -out $key" >&2
	exit 1
fi

# Not after (RFC 3339) may pin an expiry into the statement. Empty = no
# expiry: the signature stands until the key is revoked in the trust root.
not_after=${FHR_NOT_AFTER:-}

sign_one() {
	wasm=$1
	if [ ! -f "$wasm" ]; then
		echo "not a file: $wasm" >&2
		return 1
	fi
	# forge-handler-<id>.fhr1.wasm → handler id <id>; the artifact field is
	# the file name so a statement cannot be quietly replayed onto another
	# build's file name.
	name=${wasm##*/}
	case $name in
	forge-handler-*.fhr1.wasm) id=${name#forge-handler-}; id=${id%.fhr1.wasm} ;;
	*) echo "$wasm: not a forge-handler-<id>.fhr1.wasm" >&2; return 1 ;;
	esac
	build=${FHR_BUILD_SHA:-$(git rev-parse --short HEAD 2>/dev/null || true)}
	if [ -z "$build" ]; then
		echo "no build SHA: set FHR_BUILD_SHA (outside a git checkout)" >&2
		return 1
	fi
	digest=$(sha256sum "$wasm" | cut -d' ' -f1)
	# Keys sorted; "notAfter" stays out when unset — an absent field and an
	# empty one mean the same to the verifier, and the statement reads
	# better without it.
	if [ -n "$not_after" ]; then
		statement=$(printf '{"artifact":"%s","build":"%s","handler":"%s","notAfter":"%s","schema":"fhr-handler-statement/1","sha256":"%s"}' \
			"$name" "$build" "$id" "$not_after" "$digest")
	else
		statement=$(printf '{"artifact":"%s","build":"%s","handler":"%s","schema":"fhr-handler-statement/1","sha256":"%s"}' \
			"$name" "$build" "$id" "$digest")
	fi
	# Statement file first, then the detached signature over its exact bytes
	# (signing reads the file back, so the bytes signed are the bytes shipped).
	printf '%s' "$statement" > "$wasm.fhr-statement.json"
	openssl pkeyutl -sign -rawin -inkey "$key" \
		-in "$wasm.fhr-statement.json" -out "$wasm.fhr-statement.sig.raw"
	openssl base64 -A -in "$wasm.fhr-statement.sig.raw" -out "$wasm.fhr-statement.sig"
	rm "$wasm.fhr-statement.sig.raw"
	echo "signed $wasm (sha256 $digest, build $build)"
}

status=0
for wasm in "$@"; do
	sign_one "$wasm" || status=1
done
exit $status
