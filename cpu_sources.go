package council

import (
	"context"
	"errors"
	"io/fs"
	"math"
	"math/bits"
	"path"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

// ReadDarwinCPU measures one interval outside the dispatcher. Used includes
// engine work and can conservatively overstate competing load.
func ReadDarwinCPU(ctx context.Context) (HostCPU, error) {
	if err := ctx.Err(); err != nil {
		return HostCPU{}, err
	}
	if runtime.GOOS != "darwin" {
		return HostCPU{}, errors.New("native Darwin CPU unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	count := func() (string, error) { return darwinReading(ctx, "CPU", "/usr/sbin/sysctl", "-n", "hw.logicalcpu") }
	before, err := count()
	if err != nil {
		return HostCPU{}, err
	}
	stats, err := darwinReading(ctx, "CPU", "/usr/bin/top", "-l", "2", "-s", "1", "-n", "0")
	if err != nil {
		return HostCPU{}, err
	}
	after, err := count()
	if err != nil {
		return HostCPU{}, err
	}
	if before != after {
		return HostCPU{}, errors.New("unstable logical CPU count")
	}
	return parseDarwinCPU(after, stats)
}

func parseDarwinCPU(count, stats string) (HostCPU, error) {
	invalid := errors.New("invalid Darwin CPU window")
	n, err := strconv.ParseUint(strings.TrimSpace(count), 10, 32)
	if err != nil || n == 0 {
		return HostCPU{}, invalid
	}
	var fields []string
	reports := 0
	for line := range strings.SplitSeq(stats, "\n") {
		if text, ok := strings.CutPrefix(line, "CPU usage:"); ok {
			reports++
			fields = strings.Fields(text)
		}
	}
	if reports != 2 || len(fields) != 6 || fields[1] != "user," || fields[3] != "sys," || fields[5] != "idle" {
		return HostCPU{}, invalid
	}
	var pct [3]float64
	for i := range pct {
		v, ok := strings.CutSuffix(fields[2*i], "%")
		x, err := strconv.ParseFloat(v, 64)
		if !ok || err != nil || !(x >= 0 && x <= 100) {
			return HostCPU{}, invalid
		}
		pct[i] = x
	}
	busy := pct[0] + pct[1]
	// top prints rounded percentages. Use the higher of the two estimates.
	if math.Abs(busy+pct[2]-100) > 2 {
		return HostCPU{}, invalid
	}
	used := math.Ceil(min(100, max(busy, 100-pct[2])) * 10 * float64(n))
	return HostCPU{Logical: n, Used: uint64(used), Known: true}, nil
}

// ReadLinuxCPU samples a trusted local inference PID over one second.
// Used includes all work, even the engine's. Call outside the dispatcher.
func ReadLinuxCPU(ctx context.Context, pid int) (HostCPU, []CgroupCPU, error) {
	if err := ctx.Err(); err != nil {
		return HostCPU{}, nil, err
	}
	return linuxSources(pid, func(proc, process, groups fs.FS) (HostCPU, []CgroupCPU, error) {
		h, q, err := readLinuxCPU(proc, process, groups, func() (time.Duration, error) {
			start := time.Now()
			select {
			case <-ctx.Done():
				return 0, ctx.Err()
			case <-time.After(time.Second):
				return time.Since(start), nil
			}
		})
		if ctx.Err() != nil {
			return HostCPU{}, nil, ctx.Err()
		}
		return h, q, err
	})
}

type cpuTicks [8]uint64 // user through steal, excluding duplicate guest counters

type cpuSnapshot struct {
	threads []string
	leaf    string
	cores   map[int]cpuTicks
	groups  []CgroupCPU
}

func cpuField(source fs.FS, file, key string) (string, bool) {
	data, err := fs.ReadFile(source, file)
	if err != nil {
		return "", false
	}
	var value string
	for line := range strings.SplitSeq(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) > 0 && fields[0] == key {
			if len(fields) != 2 || value != "" {
				return "", false
			}
			value = fields[1]
		}
	}
	return value, value != ""
}

// A process leader need not share its workers' affinity or cgroup.
func uniformThreads(process fs.FS, leaf, mask string) ([]string, error) {
	invalid := errors.New("incomplete or inconsistent CPU thread placement")
	entries, err := fs.ReadDir(process, "task")
	if err != nil || len(entries) == 0 {
		return nil, invalid
	}
	ids := make([]string, 0, len(entries))
	for _, entry := range entries {
		thread, err := fs.Sub(process, "task/"+entry.Name())
		if err != nil || !entry.IsDir() {
			return nil, invalid
		}
		group, err := membership(thread)
		affinity, ok := cpuField(thread, "status", "Cpus_allowed:")
		if err != nil || group != leaf || !ok || affinity != mask {
			return nil, invalid
		}
		ids = append(ids, entry.Name())
	}
	return ids, nil
}

func allowedTicks(proc fs.FS, mask string) (map[int]cpuTicks, error) {
	invalid := errors.New("invalid or inaccessible CPU affinity or counters")
	words := strings.Split(mask, ",")
	cores := make(map[int]cpuTicks)
	for i, word := range words {
		v, err := strconv.ParseUint(word, 16, 32)
		if err != nil || len(word) > 8 || i > 0 && len(word) != 8 {
			return nil, invalid
		}
		for ; v != 0; v &= v - 1 {
			cores[32*(len(words)-1-i)+bits.TrailingZeros64(v)] = cpuTicks{}
		}
	}
	data, err := fs.ReadFile(proc, "stat")
	if err != nil || len(cores) == 0 {
		return nil, invalid
	}
	seen := make(map[int]bool)
	for line := range strings.SplitSeq(string(data), "\n") {
		if !strings.HasPrefix(line, "cpu") {
			continue
		}
		f := strings.Fields(line)
		if f[0] == "cpu" {
			continue
		}
		id, err := strconv.Atoi(f[0][3:])
		if err != nil {
			return nil, invalid
		}
		ticks, allowed := cores[id]
		if !allowed {
			continue
		}
		if seen[id] || len(f) < 1+len(ticks) {
			return nil, invalid
		}
		for i := range ticks {
			ticks[i], err = strconv.ParseUint(f[i+1], 10, 64)
			if err != nil {
				return nil, invalid
			}
		}
		cores[id] = ticks
		seen[id] = true
	}
	if len(seen) != len(cores) {
		return nil, invalid
	}
	return cores, nil
}

func cpuGroup(groups fs.FS, dir string) (CgroupCPU, error) {
	invalid := errors.New("invalid or inaccessible cgroup CPU counters")
	prefix := strings.TrimPrefix(dir, "/") + "/cpu."
	raw, err := fs.ReadFile(groups, prefix+"max")
	f := strings.Fields(string(raw))
	if err != nil || len(f) != 2 {
		return CgroupCPU{}, invalid
	}
	period, err := strconv.ParseUint(f[1], 10, 64)
	if err != nil || period == 0 {
		return CgroupCPU{}, invalid
	}
	if f[0] == "max" {
		return CgroupCPU{Period: period}, nil
	}
	quota, err := strconv.ParseUint(f[0], 10, 64)
	if err != nil || quota == 0 {
		return CgroupCPU{}, invalid
	}
	value, ok := cpuField(groups, prefix+"stat", "usage_usec")
	usage, err := strconv.ParseUint(value, 10, 64)
	if !ok || err != nil {
		return CgroupCPU{}, invalid
	}
	return CgroupCPU{Quota: quota, Period: period, Used: usage}, nil
}

func snapshotCPU(proc, process, groups fs.FS) (cpuSnapshot, error) {
	if !fullHierarchy(proc, groups, "cpu") {
		return cpuSnapshot{}, errors.New("full cgroup v2 CPU hierarchy unavailable")
	}
	leaf, err := membership(process)
	if err != nil {
		return cpuSnapshot{}, err
	}
	mask, ok := cpuField(process, "status", "Cpus_allowed:")
	if !ok {
		return cpuSnapshot{}, errors.New("missing CPU affinity")
	}
	threads, err := uniformThreads(process, leaf, mask)
	if err != nil {
		return cpuSnapshot{}, err
	}
	cores, err := allowedTicks(proc, mask)
	if err != nil {
		return cpuSnapshot{}, err
	}
	s := cpuSnapshot{threads: threads, leaf: leaf, cores: cores}
	for dir := leaf; dir != "/"; dir = path.Dir(dir) {
		g, err := cpuGroup(groups, dir)
		if err != nil {
			return cpuSnapshot{}, err
		}
		s.groups = append(s.groups, g)
	}
	if end, err := membership(process); err != nil || end != leaf {
		return cpuSnapshot{}, errors.New("unstable cgroup membership")
	}
	return s, nil
}

func (after cpuTicks) load(before cpuTicks) (uint64, bool) {
	var total uint64
	for i, v := range after {
		if v < before[i] || v-before[i] > math.MaxUint64-total {
			return 0, false
		}
		total += v - before[i]
	}
	if total == 0 {
		return 0, false
	}
	idle := after[3] - before[3]
	hi, lo := bits.Mul64(idle, 1000)
	free, _ := bits.Div64(hi, lo, total)
	return 1000 - free, true
}

func readLinuxCPU(proc, process, groups fs.FS, wait func() (time.Duration, error)) (HostCPU, []CgroupCPU, error) {
	a, err := snapshotCPU(proc, process, groups)
	if err != nil {
		return HostCPU{}, nil, err
	}
	// The inner interval excludes both reads, conservatively rounding usage up.
	elapsed, err := wait()
	if err != nil {
		return HostCPU{}, nil, err
	}
	b, err := snapshotCPU(proc, process, groups)
	if err != nil {
		return HostCPU{}, nil, err
	}
	invalid := errors.New("unstable or invalid CPU measurement window")
	if elapsed.Microseconds() <= 0 || a.leaf != b.leaf || !slices.Equal(a.threads, b.threads) || len(a.cores) != len(b.cores) {
		return HostCPU{}, nil, invalid
	}
	h := HostCPU{Known: true, Logical: uint64(len(a.cores))}
	for id, prev := range a.cores {
		ticks, found := b.cores[id]
		used, ok := ticks.load(prev)
		if !found || !ok {
			return HostCPU{}, nil, invalid
		}
		h.Used += used
	}
	limits := []CgroupCPU{}
	for i, g := range b.groups {
		prev := a.groups[i]
		if g.Quota != prev.Quota || g.Period != prev.Period || g.Used < prev.Used {
			return HostCPU{}, nil, invalid
		}
		if g.Quota == 0 {
			continue
		}
		delta := g.Used - prev.Used
		if delta > math.MaxUint64/1000 {
			return HostCPU{}, nil, invalid
		}
		window := uint64(elapsed.Microseconds())
		g.Used = delta * 1000 / window
		if delta*1000%window != 0 {
			g.Used++
		}
		g.Known = true
		limits = append(limits, g)
	}
	return h, limits, nil
}
