package html2pdf

import (
	"errors"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"
)

// fileWriter is the io.Writer behind WriteFileContext. The file is opened
// on the first write, so that a conversion that fails before producing any
// output does not touch the file system. A regular file (or a new one) is
// written under a temporary name in the same directory and renamed over
// path by commit; anything else at path — a device, a named pipe, a
// symbolic link — is written in place, as is a file whose directory does
// not allow creating the temporary file.
type fileWriter struct {
	path string
	f    *os.File
	tmp  string // temporary file name; "" when writing path in place
	err  error  // first error opening or writing the file
}

func (w *fileWriter) Write(p []byte) (int, error) {
	if w.err == nil && w.f == nil {
		w.err = w.open()
	}
	if w.err != nil {
		return 0, w.err
	}
	n, err := w.f.Write(p)
	if err != nil {
		w.err = err
	}
	return n, err //nolint:wrapcheck // WriteFileContext returns file system errors as os.WriteFile does
}

func (w *fileWriter) open() error {
	fi, err := os.Lstat(w.path) //nolint:gosec // G703: writing the file the caller named is the purpose
	if err == nil && !fi.Mode().IsRegular() {
		return w.openInPlace()
	}
	if err == nil {
		// Replacing the file must not succeed where writing it would fail
		// (a read-only file, say).
		f, err := os.OpenFile(w.path, os.O_WRONLY, 0) //nolint:gosec // G703: the file the caller named
		if err != nil {
			return err //nolint:wrapcheck // WriteFileContext returns file system errors as os.WriteFile does
		}
		_ = f.Close() // opened only to test access; nothing was written
	}
	dir, base := filepath.Split(w.path)
	for range 100 {
		//nolint:gosec // G404: O_EXCL never opens an existing file or follows a link, and a taken name is retried
		name := filepath.Join(dir, "."+base+"."+strconv.FormatUint(rand.Uint64(), 36)+".tmp")
		//nolint:gosec // G302: 0o644 before umask, as documented for WriteFile; an existing file's mode is copied below
		f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return w.openInPlace()
		}
		w.f, w.tmp = f, name
		if fi != nil {
			// an existing file keeps its permissions, as with os.WriteFile
			_ = f.Chmod(fi.Mode().Perm())
		}
		return nil
	}
	return w.openInPlace()
}

func (w *fileWriter) openInPlace() error {
	f, err := os.OpenFile(w.path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o644) //nolint:gosec // G302: the documented mode of WriteFile
	if err != nil {
		return err //nolint:wrapcheck // WriteFileContext returns file system errors as os.WriteFile does
	}
	w.f = f
	return nil
}

// commit finishes a successful write.
func (w *fileWriter) commit() error {
	if w.err == nil && w.f == nil {
		w.err = w.open() // nothing was written: still create the file
	}
	if w.err != nil {
		w.abort()
		return w.err
	}
	err := w.f.Close()
	if err == nil && w.tmp != "" {
		err = os.Rename(w.tmp, w.path)
	}
	if err != nil && w.tmp != "" {
		_ = os.Remove(w.tmp) // best effort: the close or rename error is the one reported
	}
	return err //nolint:wrapcheck // WriteFileContext returns file system errors as os.WriteFile does
}

// abort discards a failed write: the temporary file is removed. A file
// written in place is left as it is, as os.WriteFile leaves it.
func (w *fileWriter) abort() {
	if w.f == nil {
		return
	}
	// Best effort: the error that stopped the conversion is the one
	// reported, and a file written in place is left as it is.
	_ = w.f.Close()
	if w.tmp != "" {
		_ = os.Remove(w.tmp)
	}
}
