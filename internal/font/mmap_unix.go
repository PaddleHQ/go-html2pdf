//go:build unix

package font

import (
	"io"
	"os"
	"syscall"
)

// mapRange maps n bytes of r at off into memory when r is a font file,
// so that a large table is paged in only where it is read.
func mapRange(r io.ReaderAt, off, n int64) (b []byte, release func(), ok bool) {
	f, ok := r.(sizedFile)
	if !ok || n <= 0 {
		return nil, nil, false
	}
	start := off &^ int64(os.Getpagesize()-1)
	m, err := syscall.Mmap(int(f.file.Fd()), start, int(off-start+n), syscall.PROT_READ, syscall.MAP_SHARED)
	if err != nil {
		return nil, nil, false
	}
	return m[off-start:], func() { _ = syscall.Munmap(m) }, true
}
