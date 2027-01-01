//go:build linux

package fhr

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// scratchMappings lists this process's mappings of deleted scratch files.
func scratchMappings(t *testing.T) []string {
	t.Helper()
	b, err := os.ReadFile("/proc/self/maps")
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, l := range strings.Split(string(b), "\n") {
		if strings.Contains(l, ".fhr-scratch-") {
			out = append(out, l)
		}
	}
	return out
}

// lowScratchMin lets small data map, and points the user's cache at a test
// directory so nothing lands in the real one.
func lowScratchMin(t *testing.T) {
	old := ScratchMin
	ScratchMin = 1 << 16
	t.Cleanup(func() { ScratchMin = old; releaseScratch() })
	t.Setenv("XDG_CACHE_HOME", diskDir(t))
}

// diskDir is a test directory on disk: t.TempDir() is under /tmp, which may
// be a tmpfs that Scratch passes over.
func diskDir(t *testing.T) string {
	t.Helper()
	if d := t.TempDir(); !inRAM(d) {
		return d
	}
	d, err := os.MkdirTemp(".", "scratch-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(d) })
	abs, _ := filepath.Abs(d)
	return abs
}

func TestSmallScratchIsHeap(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	b := Scratch(1000)
	if len(b) != 1000 || len(scratchMappings(t)) != 0 {
		t.Fatalf("len %d, mappings %v", len(b), scratchMappings(t))
	}
}

func TestLargeScratchIsADeletedFileOnDisk(t *testing.T) {
	lowScratchMin(t)
	dir := diskDir(t)
	t.Setenv("TMPDIR", dir)
	b := Scratch(1 << 20)
	if len(b) != 1<<20 {
		t.Fatalf("len %d", len(b))
	}
	for i := range b {
		if b[i] != 0 {
			t.Fatalf("byte %d is %d, not zero", i, b[i])
		}
	}
	b[0], b[len(b)-1] = 1, 2
	m := scratchMappings(t)
	if len(m) != 1 || !strings.Contains(m[0], dir) || !strings.HasSuffix(m[0], "(deleted)") {
		t.Fatalf("mappings %v, want one deleted file in %s", m, dir)
	}
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Fatalf("%s holds %v", dir, left)
	}
	releaseScratch()
	if m := scratchMappings(t); len(m) != 0 {
		t.Fatalf("still mapped after release: %v", m)
	}
}

// isTmpfs says, without inRAM, whether dir is a tmpfs.
func isTmpfs(dir string) bool {
	var st syscall.Statfs_t
	return syscall.Statfs(dir, &st) == nil && uint32(st.Type) == 0x01021994
}

func TestInRAMKnowsATmpfsFromADisk(t *testing.T) {
	if !isTmpfs("/dev/shm") {
		t.Skip("no tmpfs at /dev/shm")
	}
	if !inRAM("/dev/shm") || inRAM(".") {
		t.Fatalf("inRAM(/dev/shm) = %v, inRAM(.) = %v", inRAM("/dev/shm"), inRAM("."))
	}
}

func TestScratchAvoidsATmpHeldInRAM(t *testing.T) {
	if !isTmpfs("/dev/shm") {
		t.Skip("no tmpfs at /dev/shm")
	}
	lowScratchMin(t)
	cache := diskDir(t)
	t.Setenv("TMPDIR", "/dev/shm")
	t.Setenv("XDG_CACHE_HOME", cache)
	Scratch(1 << 20)
	if m := scratchMappings(t); len(m) != 1 || !strings.Contains(m[0], cache) {
		t.Fatalf("mappings %v, want one in the cache %s", m, cache)
	}
}

func TestScratchMakesTheCacheDirectoryItNeeds(t *testing.T) {
	lowScratchMin(t)
	t.Setenv("TMPDIR", "/dev/shm") // passed over where it is RAM; else used, which is fine too
	cache := diskDir(t) + "/new/cache"
	t.Setenv("XDG_CACHE_HOME", cache)
	Scratch(1 << 20)
	m := scratchMappings(t)
	if isTmpfs("/dev/shm") && (len(m) != 1 || !strings.Contains(m[0], cache)) {
		t.Fatalf("mappings %v, want one in the new cache %s", m, cache)
	}
}

func TestScratchWithNowhereToMapIsHeap(t *testing.T) {
	lowScratchMin(t)
	notADir := diskDir(t) + "/file"
	if err := os.WriteFile(notADir, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", notADir+"/tmp")
	t.Setenv("XDG_CACHE_HOME", notADir+"/cache")
	b := Scratch(1 << 20)
	b[len(b)-1] = 1
	if len(b) != 1<<20 || len(scratchMappings(t)) != 0 {
		t.Fatalf("len %d, mappings %v", len(b), scratchMappings(t))
	}
}

// scratchStub previews through Scratch, as the 3D handlers do.
type scratchStub struct{ *stub }

func (scratchStub) PreviewMediaType() string { return MediaTypeGLB }
func (scratchStub) Preview(b Blob) (Blob, error) {
	out := Scratch(1 << 20)
	copy(out, b)
	return out, nil
}

func TestACallReleasesItsScratchAfterWritingTheAnswer(t *testing.T) {
	lowScratchMin(t)
	dir := diskDir(t)
	t.Setenv("TMPDIR", dir)
	in, out := dir+"/in", dir+"/out"
	if err := os.WriteFile(in, []byte("model"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, _, stdout, _ := callFilesT(t, scratchStub{&stub{}}, map[string]any{"op": "preview", "files": []string{in}, "out": out})
	got, _ := os.ReadFile(out)
	if code != 0 || len(got) != 1<<20 || string(got[:5]) != "model" {
		t.Fatalf("code %d, %d bytes written, answer %s", code, len(got), stdout)
	}
	if m := scratchMappings(t); len(m) != 0 {
		t.Fatalf("still mapped after the call: %v", m)
	}
}
