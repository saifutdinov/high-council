package council

import (
	"context"
	"errors"
	"io/fs"
	"math"
	"os"
	"os/exec"
	"path"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

// ReadDarwinMemory reports only free pages as available. Sample outside the
// dispatcher and pass fresh readings to WithDarwinMemory.
func ReadDarwinMemory(ctx context.Context) (HostMemory, error) {
	if err := ctx.Err(); err != nil {
		return HostMemory{}, err
	}
	if runtime.GOOS != "darwin" {
		return HostMemory{}, errors.New("native Darwin memory unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	total, err := darwinReading(ctx, "memory", "/usr/sbin/sysctl", "-n", "hw.memsize")
	if err != nil {
		return HostMemory{}, err
	}
	stats, err := darwinReading(ctx, "memory", "/usr/bin/vm_stat")
	if err != nil {
		return HostMemory{}, err
	}
	return parseDarwinMemory(total, stats)
}

func darwinReading(ctx context.Context, resource, binary string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, binary, args...)
	cmd.Env = []string{"LC_ALL=C"}
	data, err := cmd.Output()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if err != nil {
		return "", errors.New(path.Base(binary) + " " + resource + " reading failed")
	}
	return string(data), nil
}

func parseDarwinMemory(total, stats string) (HostMemory, error) {
	invalid := errors.New("invalid Darwin memory reading")
	size, err := strconv.ParseUint(strings.TrimSpace(total), 10, 64)
	if err != nil || size == 0 {
		return HostMemory{}, invalid
	}
	header, lines, ok := strings.Cut(stats, "\n")
	if !ok {
		return HostMemory{}, invalid
	}
	page, ok := strings.CutPrefix(header, "Mach Virtual Memory Statistics: (page size of ")
	if !ok {
		return HostMemory{}, invalid
	}
	page, ok = strings.CutSuffix(page, " bytes)")
	bytes, err := strconv.ParseUint(page, 10, 64)
	if !ok || err != nil || bytes == 0 {
		return HostMemory{}, invalid
	}
	var h HostMemory
	for line := range strings.SplitSeq(lines, "\n") {
		raw, found := strings.CutPrefix(line, "Pages free:")
		if !found {
			continue
		}
		count, err := strconv.ParseUint(strings.TrimSuffix(strings.TrimSpace(raw), "."), 10, 64)
		if h.Known || err != nil || count > size/bytes {
			return HostMemory{}, invalid
		}
		h = HostMemory{Total: size, Available: count * bytes, Known: true}
	}
	if !h.Known {
		return HostMemory{}, invalid
	}
	return h, nil
}

// ReadLinuxMemory requires a trusted local inference PID and a fully visible
// unified cgroup v2 hierarchy at /sys/fs/cgroup. Errors discard all readings.
func ReadLinuxMemory(pid int) (HostMemory, []CgroupMemory, error) {
	return linuxSources(pid, readLinuxMemory)
}

func linuxSources[H, G any](pid int, read func(fs.FS, fs.FS, fs.FS) (H, []G, error)) (host H, limits []G, err error) {
	var zero H
	if runtime.GOOS != "linux" || pid <= 0 {
		return zero, nil, errors.New("local Linux inference PID required")
	}
	process, err := os.OpenRoot("/proc/" + strconv.Itoa(pid))
	if err != nil {
		return zero, nil, errors.New("inference process unavailable")
	}
	defer func() {
		if process.Close() != nil {
			host, limits, err = zero, nil, errors.New("closing process source failed")
		}
	}()
	groups, err := os.OpenRoot("/sys/fs/cgroup")
	if err != nil {
		return zero, nil, errors.New("cgroup source unavailable")
	}
	defer func() {
		if groups.Close() != nil {
			host, limits, err = zero, nil, errors.New("closing cgroup source failed")
		}
	}()
	return read(os.DirFS("/proc"), process.FS(), groups.FS())
}

func linuxHost(proc fs.FS) (HostMemory, error) {
	invalid := errors.New("invalid or inaccessible meminfo")
	raw, err := fs.ReadFile(proc, "meminfo")
	if err != nil {
		return HostMemory{}, invalid
	}
	values := make(map[string]uint64, 2)
	for line := range strings.SplitSeq(string(raw), "\n") {
		name, text, _ := strings.Cut(line, ":")
		if name != "MemTotal" && name != "MemAvailable" {
			continue
		}
		fields := strings.Fields(text)
		if _, seen := values[name]; seen || len(fields) != 2 || fields[1] != "kB" {
			return HostMemory{}, invalid
		}
		kib, err := strconv.ParseUint(fields[0], 10, 64)
		if err != nil || kib > math.MaxUint64/1024 {
			return HostMemory{}, invalid
		}
		values[name] = kib * 1024
	}
	total, available := values["MemTotal"], values["MemAvailable"]
	if len(values) != 2 || total == 0 || available > total {
		return HostMemory{}, invalid
	}
	return HostMemory{Total: total, Available: available, Known: true}, nil
}

func fullHierarchy(proc, groups fs.FS, controller string) bool {
	raw, err := fs.ReadFile(proc, "self/mountinfo")
	if err != nil {
		return false
	}
	found := false
	for line := range strings.SplitSeq(string(raw), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 5 {
			continue
		}
		if strings.HasPrefix(fields[4], "/sys/fs/cgroup/") {
			return false
		}
		if fields[4] != "/sys/fs/cgroup" {
			continue
		}
		_, after, _ := strings.Cut(line, " - ")
		if found || fields[3] != "/" || !strings.HasPrefix(after, "cgroup2 ") {
			return false
		}
		found = true
	}
	controllers, err := fs.ReadFile(groups, "cgroup.controllers")
	if !found || err != nil || !slices.Contains(strings.Fields(string(controllers)), controller) {
		return false
	}
	// A namespace-relative mount can show "/" while hiding ancestor limits.
	_, err = fs.Stat(groups, controller+".max")
	return errors.Is(err, fs.ErrNotExist)
}

func membership(process fs.FS) (string, error) {
	raw, err := fs.ReadFile(process, "cgroup")
	dir, ok := strings.CutPrefix(strings.TrimSuffix(string(raw), "\n"), "0::")
	if err != nil || !ok || !strings.HasPrefix(dir, "/") || strings.ContainsAny(dir, "\r\n\x00") || path.Clean(dir) != dir {
		return "", errors.New("incomplete or unsupported cgroup membership")
	}
	return dir, nil
}

func readLinuxMemory(proc, process, groups fs.FS) (HostMemory, []CgroupMemory, error) {
	host, err := linuxHost(proc)
	if err != nil {
		return HostMemory{}, nil, err
	}
	if !fullHierarchy(proc, groups, "memory") {
		return HostMemory{}, nil, errors.New("full cgroup v2 memory hierarchy unavailable")
	}
	leaf, err := membership(process)
	if err != nil {
		return HostMemory{}, nil, err
	}
	limits := []CgroupMemory{}
	for dir := leaf; dir != "/"; dir = path.Dir(dir) {
		prefix := strings.TrimPrefix(dir, "/") + "/memory."
		raw, err := fs.ReadFile(groups, prefix+"max")
		if err != nil {
			return HostMemory{}, nil, errors.New("cgroup limit unavailable")
		}
		maxText := strings.TrimSpace(string(raw))
		if maxText == "max" {
			continue
		}
		limit, err := strconv.ParseUint(maxText, 10, 64)
		if err != nil {
			return HostMemory{}, nil, errors.New("invalid cgroup limit")
		}
		raw, err = fs.ReadFile(groups, prefix+"current")
		if err != nil {
			return HostMemory{}, nil, errors.New("cgroup usage unavailable")
		}
		current, err := strconv.ParseUint(strings.TrimSpace(string(raw)), 10, 64)
		if err != nil {
			return HostMemory{}, nil, errors.New("invalid cgroup usage")
		}
		limits = append(limits, CgroupMemory{Limit: limit, Current: current, Known: true})
	}
	if now, err := membership(process); err != nil || now != leaf {
		return HostMemory{}, nil, errors.New("unstable cgroup membership")
	}
	return host, limits, nil
}
