package council

import "syscall"

func diskBlockSize(stat syscall.Statfs_t) uint64 {
	if stat.Frsize == 0 && stat.Bsize > 0 {
		return uint64(stat.Bsize)
	}
	if stat.Frsize <= 0 {
		return 0
	}
	return uint64(stat.Frsize)
}
