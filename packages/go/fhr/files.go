package fhr

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"runtime/debug"
)

// The files transport (protocol 1.1, SPEC.md §7): `forge-handler-<name> call`
// answers one fhr-wasm-1 call whose blobs are files rather than bytes. The
// request on stdin is the fhr-wasm-1 header with "files" in place of "blobs":
//
//	{"op": "diff", "files": ["/repo/.git/forge/tmp/base", "/repo/model.glb"]}
//	{"op": "merge", "files": [base, ours, theirs], "out": "/repo/.git/forge/tmp/merged"}
//
// and the answer on stdout is the fhr-wasm-1 response header. A call whose
// result carries a file writes it to "out" and gives its length in "blobs".
//
// It exists because the 1.0 subcommands carry files as base64 inside one JSON
// message: the host encodes both files, the handler holds the message, its
// decoded strings and the decoded bytes, all at once. The host already has the
// files on disk, so it says where they are instead.

// callFiles answers one files-transport request, returning the response line
// and the exit code. Every failure — a malformed request, a missing file, a
// call the handler does not make, a panic, a mapped file that shrank under the
// handler — is answered as {"error": …}, like Call.
func callFiles(h Handler, info Info, stdin io.Reader) (resp []byte, code int) {
	fail := func(err error) ([]byte, int) {
		b, _ := json.Marshal(callResponse{Error: err.Error()})
		return b, 1
	}
	var r callRequest
	if err := json.NewDecoder(stdin).Decode(&r); err != nil {
		return fail(fmt.Errorf("request: %w", err))
	}
	if len(r.Blobs) > 0 {
		return fail(fmt.Errorf(`call takes "files", not "blobs": the bytes stay in the files`))
	}

	blobs := make([]Blob, 0, len(r.Files))
	var release []func()
	defer func() {
		for _, f := range release {
			f()
		}
	}()
	// After the answer is written (deferred calls run last-in, first-out, so
	// this before the inputs): a result may live in a scratch mapping.
	defer releaseScratch()
	for _, path := range r.Files {
		b, done, err := readFile(path)
		if err != nil {
			return fail(err)
		}
		blobs = append(blobs, b)
		release = append(release, done)
	}

	// A mapped file that is truncated while the handler reads it faults rather
	// than reading short; this turns the fault into a panic answered below.
	defer debug.SetPanicOnFault(debug.SetPanicOnFault(true))
	defer func() {
		if p := recover(); p != nil {
			resp, code = fail(fmt.Errorf("handler panicked: %v", p))
		}
	}()

	result, out, err := dispatch(h, info, r, blobs)
	if err != nil {
		return fail(err)
	}
	var lens []int
	if len(out) > 0 {
		if r.Out == "" {
			return fail(fmt.Errorf(`%s answers with a file: name where it goes in "out"`, r.Op))
		}
		if err := os.WriteFile(r.Out, out[0], 0o666); err != nil {
			return fail(fmt.Errorf("writing %s: %w", r.Op, err))
		}
		lens = []int{len(out[0])}
	}
	// Encoded here, before the deferred unmapping: a result may still point
	// into an input file.
	b, err := json.Marshal(callResponse{Result: result, Blobs: lens})
	if err != nil {
		return fail(fmt.Errorf("encoding the response: %w", err))
	}
	return b, 0
}

// readFile gives a request file's bytes, and what to call once the call no
// longer needs them. An empty path is an empty blob — the side of a diff that
// has no such file — so a host needs no file for it.
func readFile(path string) (Blob, func(), error) {
	if path == "" {
		return Blob{}, func() {}, nil
	}
	b, done, err := mapFile(path)
	if err != nil {
		return nil, nil, fmt.Errorf("reading %s: %w", path, err)
	}
	return b, done, nil
}

// readWhole is mapFile where files are not mapped, and for anything that is
// not a regular file.
func readWhole(path string) (Blob, func(), error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	if b == nil {
		b = Blob{}
	}
	return b, func() {}, nil
}
