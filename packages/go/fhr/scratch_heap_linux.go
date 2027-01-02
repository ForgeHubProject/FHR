//go:build linux

package fhr

import (
	"os"
	"strconv"
	"strings"
)

// scratchReadFile is what the headroom readers open files with. It is a
// variable so tests can point it at fake /proc and cgroup trees; it reads the
// same way os.ReadFile does.
var scratchReadFile = os.ReadFile

// scratchHeadroomOS is the Linux reading of scratchHeadroom.
func scratchHeadroomOS() headroom {
	data, err := scratchReadFile("/proc/meminfo")
	if err != nil {
		return cgroupHeadroom()
	}
	return lessHeadroom(parseMemAvailable(data), cgroupHeadroom())
}

// parseMemAvailable scans the content of /proc/meminfo for the MemAvailable
// line and returns it in bytes. ok is false when it cannot be found or parsed.
func parseMemAvailable(data []byte) headroom {
	if data == nil {
		return headroom{}
	}
	for _, line := range strings.Split(string(data), "\n") {
		if !strings.HasPrefix(line, "MemAvailable:") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			return headroom{}
		}
		kb, err := strconv.ParseInt(fields[1], 10, 64)
		if err != nil || kb < 0 {
			return headroom{}
		}
		return headroom{bytes: kb << 10, ok: true} // meminfo reports kB
	}
	return headroom{}
}

// cgroupHeadroom is memory.max − memory.current, taken over this process's
// cgroup and every ancestor of it: a limit on a parent binds the child too, so
// the smallest headroom on the way up is the one that counts. A level without
// a readable memory.max (no limit there) does not stop the walk — a limit
// further up may still bind.
func cgroupHeadroom() headroom {
	room := headroom{}
	for _, path := range cgroupPaths() {
		max, maxOK := cgroupValue(path, "memory.max")
		if !maxOK {
			continue // no limit at this level; an ancestor's may still bind
		}
		// "max" is the literal written for no limit.
		if max == cgroupMax {
			continue
		}
		maxBytes, err := strconv.ParseInt(max, 10, 64)
		if err != nil {
			continue
		}
		current, currentOK := cgroupValue(path, "memory.current")
		if !currentOK {
			continue
		}
		currentBytes, err := strconv.ParseInt(current, 10, 64)
		if err != nil {
			continue
		}
		if maxBytes < currentBytes {
			continue // current beyond max: this cgroup is already spent
		}
		room = lessHeadroom(room, headroom{bytes: maxBytes - currentBytes, ok: true})
	}
	return room
}

// cgroupMax is what memory.max holds when the cgroup has no limit.
const cgroupMax = "max"

// cgroupValue reads one file of a cgroup directory.
func cgroupValue(dir, file string) (string, bool) {
	b, err := scratchReadFile(dir + "/" + file)
	if err != nil {
		return "", false
	}
	s := strings.TrimSpace(string(b))
	if s == "" {
		return "", false
	}
	return s, true
}

// cgroupPaths lists the cgroup v2 directories that bind this process: its own
// and, nearest first, every ancestor. Under cgroup v2 a process can sit in
// several cgroups (one per controller); the memory controller's is the one in
// the "0::" line of /proc/self/cgroup, the single hierarchy v2 has. Paths are
// read under cgroupRoot, /sys/fs/cgroup.
func cgroupPaths() []string {
	b, err := scratchReadFile("/proc/self/cgroup")
	if err != nil {
		return nil
	}
	for _, line := range strings.Split(string(b), "\n") {
		// "0::/user.slice/…": the v2 hierarchy is the one with no controller
		// names between the colons.
		parts := strings.SplitN(line, ":", 3)
		if len(parts) == 3 && parts[0] == "0" && parts[1] == "" && parts[2] != "" {
			return cgroupAncestors(cgroupRoot, parts[2])
		}
	}
	return nil
}

// cgroupRoot is where cgroup v2 is mounted.
var cgroupRoot = "/sys/fs/cgroup"

// cgroupAncestors turns a cgroup path into the directories to read, nearest
// first: /sys/fs/cgroup + "/user.slice/user@1000.service/…" and each parent up
// to the root.
func cgroupAncestors(root, path string) []string {
	clean := strings.Trim(path, "/")
	if clean == "" {
		return []string{root}
	}
	var out []string
	for {
		out = append(out, root+"/"+clean)
		i := strings.LastIndex(clean, "/")
		if i < 0 {
			break
		}
		clean = clean[:i]
	}
	return append(out, root)
}
