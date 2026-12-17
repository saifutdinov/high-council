//go:build darwin || linux

package council

import (
	"errors"
	"math"
	"syscall"
)

// ReadDisk samples the filesystem containing an existing host-selected path.
// Set Reserve, Ceiling and Peak before passing the result to WithDisk.
// The host checks write permissions and any additional quotas separately.
func ReadDisk(path string) (DiskBudget, error) {
	var stat syscall.Statfs_t
	if err := syscall.Statfs(path, &stat); err != nil {
		return DiskBudget{}, errors.New("filesystem capacity unavailable")
	}
	available := stat.Bavail
	const readOnly = 1 // MNT_RDONLY on Darwin, ST_RDONLY on Linux.
	if stat.Flags&readOnly != 0 {
		available = 0
	}
	return diskBytes(stat.Blocks, available, diskBlockSize(stat))
}

func diskBytes(blocks, available, unit uint64) (DiskBudget, error) {
	if blocks == 0 || unit == 0 || available > blocks || blocks > math.MaxUint64/unit {
		return DiskBudget{}, errors.New("invalid filesystem capacity")
	}
	return DiskBudget{Total: blocks * unit, Available: available * unit, Known: true}, nil
}
