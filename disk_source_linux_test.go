package council

import (
	"syscall"
	"testing"
)

func TestDiskLinuxUnit(t *testing.T) {
	s := syscall.Statfs_t{Bsize: 4096, Frsize: 512}
	if diskBlockSize(s) != 512 {
		t.Fatal("fragment size ignored")
	}
	s.Frsize = 0
	if diskBlockSize(s) != 4096 {
		t.Fatal("missing fallback")
	}
}
