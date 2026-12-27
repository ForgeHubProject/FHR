//! The files transport (protocol 1.1, SPEC.md §7): `forge-handler-<name> call`
//! answers one fhr-wasm-1 call whose blobs are files rather than bytes. The
//! request on stdin is the fhr-wasm-1 header with `"files"` in place of
//! `"blobs"`; a call whose result carries a file writes it to `"out"` and gives
//! its length in `"blobs"`. The answer on stdout is the fhr-wasm-1 response
//! header, exit code 0 with a result and 1 with an error — what the Go SDK's
//! files.go does.

use std::io::Read;
use std::panic::{catch_unwind, AssertUnwindSafe};

use serde_json::{Map, Value};

use crate::call::{dispatch, panic_message, Request};
use crate::Handler;

/// Answer one files-transport request: the response line, and the exit code.
pub(crate) fn call_files<H: Handler + ?Sized>(h: &H, stdin: &mut dyn Read) -> (Vec<u8>, i32) {
    let answer = catch_unwind(AssertUnwindSafe(|| answer(h, stdin)))
        .unwrap_or_else(|panic| Err(format!("handler panicked: {}", panic_message(&panic))));
    let mut header = Map::new();
    let code = match answer {
        Ok((result, lens)) => {
            header.insert("result".into(), result);
            if !lens.is_empty() {
                header.insert(
                    "blobs".into(),
                    Value::Array(lens.into_iter().map(Value::from).collect()),
                );
            }
            0
        }
        Err(e) => {
            header.insert("error".into(), Value::String(e));
            1
        }
    };
    let resp = serde_json::to_vec(&Value::Object(header))
        .unwrap_or_else(|_| br#"{"error":"encoding the response"}"#.to_vec());
    (resp, code)
}

fn answer<H: Handler + ?Sized>(h: &H, stdin: &mut dyn Read) -> Result<(Value, Vec<usize>), String> {
    let r: Request = serde_json::from_reader(stdin).map_err(|e| format!("request: {e}"))?;
    if !r.blobs.is_empty() {
        return Err(r#"call takes "files", not "blobs": the bytes stay in the files"#.into());
    }
    let files = r
        .files
        .iter()
        .map(|p| read_file(p))
        .collect::<Result<Vec<_>, _>>()?;
    let blobs: Vec<&[u8]> = files.iter().map(Vec::as_slice).collect();
    let (result, out) = dispatch(h, &r, &blobs)?;
    let Some(blob) = out.first() else {
        return Ok((result, vec![]));
    };
    if r.out.is_empty() {
        return Err(format!(
            r#"{} answers with a file: name where it goes in "out""#,
            r.op
        ));
    }
    std::fs::write(&r.out, blob).map_err(|e| format!("writing {}: {e}", r.op))?;
    Ok((result, vec![blob.len()]))
}

/// A request file's bytes. An empty path is an empty blob — the side of a
/// diff that has no such file — so a host needs no file for it.
fn read_file(path: &str) -> Result<Vec<u8>, String> {
    if path.is_empty() {
        return Ok(Vec::new());
    }
    std::fs::read(path).map_err(|e| format!("reading {path}: {e}"))
}
