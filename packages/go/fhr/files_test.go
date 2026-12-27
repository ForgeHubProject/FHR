package fhr

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// write puts content in a new file under dir and returns its path.
func write(t *testing.T, dir, name, content string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

// callFilesT runs the files transport in-process with one request.
func callFilesT(t *testing.T, h Handler, req any) (code int, resp map[string]any, stdout, stderr string) {
	t.Helper()
	body, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	var o, e bytes.Buffer
	code = RunCLI(h, stubInfo, []string{"call"}, bytes.NewReader(body), &o, &e)
	if !strings.HasSuffix(o.String(), "\n") || strings.Count(o.String(), "\n") != 1 {
		t.Fatalf("stdout is not one line: %q", o.String())
	}
	if err := json.Unmarshal(o.Bytes(), &resp); err != nil {
		t.Fatalf("stdout is not JSON: %q", o.String())
	}
	return code, resp, o.String(), e.String()
}

func TestCallDiffReadsTheFilesItIsGiven(t *testing.T) {
	dir := t.TempDir()
	s := &stub{}
	code, _, stdout, stderr := callFilesT(t, s, map[string]any{
		"op": "diff", "files": []string{write(t, dir, "base", "old"), write(t, dir, "head", "new")},
	})
	if code != 0 || stderr != "" {
		t.Fatalf("code=%d stderr=%q stdout=%q", code, stderr, stdout)
	}
	if string(s.gotBase) != "old" || string(s.gotHead) != "new" {
		t.Fatalf("handler got %q, %q", s.gotBase, s.gotHead)
	}
	// The Rust SDK's tests pin the same line.
	want := `{"result":{"version":"1.0","format":"stub","changes":[{"path":"a/b","kind":"renamed","label":"b","before":"x","after":"b"}]}}` + "\n"
	if stdout != want {
		t.Fatalf("response\n got %s\nwant %s", stdout, want)
	}
}

func TestCallTakesAnEmptyPathAsAnEmptyBlob(t *testing.T) {
	s := &stub{}
	code, resp, _, _ := callFilesT(t, s, map[string]any{
		"op": "diff", "files": []string{"", write(t, t.TempDir(), "head", "new")},
	})
	if code != 0 || resp["error"] != nil {
		t.Fatalf("code=%d resp=%v", code, resp)
	}
	if s.gotBase == nil || len(s.gotBase) != 0 || string(s.gotHead) != "new" {
		t.Fatalf("handler got %q (nil %v), %q", s.gotBase, s.gotBase == nil, s.gotHead)
	}
}

func TestCallReadsAnEmptyFileAsAnEmptyBlob(t *testing.T) {
	dir := t.TempDir()
	s := &stub{}
	code, resp, _, _ := callFilesT(t, s, map[string]any{
		"op": "diff", "files": []string{write(t, dir, "base", ""), write(t, dir, "head", "new")},
	})
	if code != 0 || resp["error"] != nil || s.gotBase == nil || len(s.gotBase) != 0 {
		t.Fatalf("code=%d resp=%v base=%q", code, resp, s.gotBase)
	}
}

func TestCallMergeWritesTheResultToOut(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "merged")
	s := &stub{conflicts: &ConflictInfo{Conflicts: []SemanticConflict{{Path: "x", Ours: 1, Theirs: 2}}}}
	code, resp, stdout, _ := callFilesT(t, s, map[string]any{
		"op":    "merge",
		"files": []string{write(t, dir, "b", "B"), write(t, dir, "o", "OO"), write(t, dir, "t", "TTT")},
		"out":   out,
	})
	if code != 0 {
		t.Fatalf("code=%d resp=%v", code, resp)
	}
	got, err := os.ReadFile(out)
	if err != nil || string(got) != "BOOTTT" {
		t.Fatalf("out = %q, %v", got, err)
	}
	if want := `{"result":{"conflicts":[{"path":"x","ours":1,"theirs":2}]},"blobs":[6]}` + "\n"; stdout != want {
		t.Fatalf("response\n got %s\nwant %s", stdout, want)
	}
}

func TestCallReplacesAnExistingOut(t *testing.T) {
	dir := t.TempDir()
	out := write(t, dir, "merged", "something much longer than the result")
	code, _, _, _ := callFilesT(t, &stub{}, map[string]any{
		"op": "merge", "files": []string{write(t, dir, "b", "B"), "", ""}, "out": out,
	})
	if got, _ := os.ReadFile(out); code != 0 || string(got) != "B" {
		t.Fatalf("code=%d out=%q", code, got)
	}
}

func TestCallRefusals(t *testing.T) {
	dir := t.TempDir()
	base := write(t, dir, "base", "old")
	for _, tc := range []struct {
		name string
		req  any
		want string
	}{
		{"no out for a file", map[string]any{"op": "merge", "files": []string{base, base, base}}, `merge answers with a file: name where it goes in "out"`},
		{"missing file", map[string]any{"op": "diff", "files": []string{base, filepath.Join(dir, "gone")}}, "reading " + filepath.Join(dir, "gone") + ": "},
		{"blobs instead of files", map[string]any{"op": "diff", "blobs": []int{3, 3}}, `call takes "files", not "blobs"`},
		{"wrong count", map[string]any{"op": "diff", "files": []string{base}}, "diff takes 2 blob(s) ([base head]), got 1"},
		{"unknown op", map[string]any{"op": "bogus"}, `unknown call "bogus"`},
		{"not JSON", "{", "request: "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var code int
			var resp map[string]any
			if s, ok := tc.req.(string); ok {
				var o, e bytes.Buffer
				code = RunCLI(&stub{}, stubInfo, []string{"call"}, strings.NewReader(s), &o, &e)
				_ = json.Unmarshal(o.Bytes(), &resp)
			} else {
				code, resp, _, _ = callFilesT(t, &stub{}, tc.req)
			}
			msg, _ := resp["error"].(string)
			if code != 1 || !strings.Contains(msg, tc.want) || resp["result"] != nil {
				t.Fatalf("code=%d resp=%v, want error containing %q", code, resp, tc.want)
			}
		})
	}
}

// sink keeps a read the compiler would otherwise drop.
var sink byte

// panicky panics in Diff; truncating truncates its base file first, so the
// mapping under the handler loses its pages.
type panicky struct {
	stub
	truncate string
}

func (p *panicky) Diff(base, head Blob) (StructuredDiff, error) {
	if p.truncate != "" {
		if err := os.Truncate(p.truncate, 0); err != nil {
			panic(err)
		}
		sink = base[len(base)-1] // past the end of the file now
		return StructuredDiff{Version: "1.0", Format: "stub"}, nil
	}
	panic("boom")
}

func TestCallAnswersAHandlerPanic(t *testing.T) {
	dir := t.TempDir()
	code, resp, _, _ := callFilesT(t, &panicky{}, map[string]any{
		"op": "diff", "files": []string{write(t, dir, "b", "x"), write(t, dir, "h", "y")},
	})
	if code != 1 || resp["error"] != "handler panicked: boom" {
		t.Fatalf("code=%d resp=%v", code, resp)
	}
}

func TestCallAnswersAFileTruncatedUnderTheHandler(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("files are mapped only on unix")
	}
	dir := t.TempDir()
	base := write(t, dir, "b", strings.Repeat("x", 1<<20))
	code, resp, _, _ := callFilesT(t, &panicky{truncate: base}, map[string]any{
		"op": "diff", "files": []string{base, write(t, dir, "h", "y")},
	})
	msg, _ := resp["error"].(string)
	if code != 1 || !strings.HasPrefix(msg, "handler panicked: ") {
		t.Fatalf("code=%d resp=%v", code, resp)
	}
}

// scribbler edits its inputs in place, as a handler may.
type scribbler struct{ stub }

func (s *scribbler) Diff(base, head Blob) (StructuredDiff, error) {
	for i := range base {
		base[i] = 'X'
	}
	s.gotBase = append([]byte(nil), base...)
	return StructuredDiff{Version: "1.0", Format: "stub"}, nil
}

func TestCallLeavesTheFilesAsTheyWere(t *testing.T) {
	dir := t.TempDir()
	base := write(t, dir, "b", strings.Repeat("abc", 5000))
	s := &scribbler{}
	code, resp, _, _ := callFilesT(t, s, map[string]any{"op": "diff", "files": []string{base, write(t, dir, "h", "y")}})
	if code != 0 || resp["error"] != nil {
		t.Fatalf("code=%d resp=%v", code, resp)
	}
	if string(s.gotBase) != strings.Repeat("X", 15000) {
		t.Fatal("the handler's own copy did not take its edit")
	}
	if got, _ := os.ReadFile(base); string(got) != strings.Repeat("abc", 5000) {
		t.Fatal("the handler's edit reached the file")
	}
}

func TestCallInfoAndMatchNeedNoFiles(t *testing.T) {
	code, resp, _, _ := callFilesT(t, &stub{}, map[string]any{"op": "info"})
	if code != 0 || resp["result"].(map[string]any)["protocol"] != "1.1" {
		t.Fatalf("info: code=%d resp=%v", code, resp)
	}
	code, resp, _, _ = callFilesT(t, &stub{}, map[string]any{"op": "match", "path": "a.stub"})
	if code != 0 || resp["result"] != true {
		t.Fatalf("match: code=%d resp=%v", code, resp)
	}
}

func TestWasmCallRefusesFiles(t *testing.T) {
	req, _ := EncodeRequest("diff", map[string]any{"files": []string{"/etc/passwd", "/etc/passwd"}})
	_, _, err := DecodeResponse(Call(&stub{}, stubInfo, req))
	if err == nil || !strings.Contains(err.Error(), `fhr-wasm-1 carries blobs, not "files"`) {
		t.Fatalf("err = %v", err)
	}
}
