package html2pdf

import (
	"bytes"
	"errors"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"
)

// fileWriter is the io.Writer behind WriteFileContext. Nothing touches the
// file system before the first write, so that a conversion that fails
// before producing any output leaves no trace. A regular file, a new one or
// the target of a symbolic link is written under a temporary name in its
// directory, synced and renamed over it by commit. What cannot be replaced
// that way, a device, a named pipe or a file in a directory where no file
// can be created, is held in memory and written in place by commit, so a
// failed conversion leaves it as it was too.
type fileWriter struct {
	path   string
	target string        // path with symbolic links resolved
	f      *os.File      // the temporary file
	tmp    string        // its name
	buf    *bytes.Buffer // the PDF, when path is written in place
	err    error         // first error opening or writing the file
}

func (w *fileWriter) Write(p []byte) (int, error) {
	if w.err == nil && w.f == nil && w.buf == nil {
		w.err = w.open()
	}
	if w.err != nil {
		return 0, w.err
	}
	if w.buf != nil {
		return w.buf.Write(p) //nolint:wrapcheck // a bytes.Buffer fails only by panicking
	}
	n, err := w.f.Write(p)
	if err != nil {
		w.err = err
	}
	return n, err //nolint:wrapcheck // WriteFileContext returns file system errors as os.WriteFile does
}

func (w *fileWriter) open() error {
	w.target = linkTarget(w.path)
	fi, err := os.Stat(w.target) //nolint:gosec // G703: writing the file the caller named is the purpose
	if err == nil && !fi.Mode().IsRegular() {
		w.buf = new(bytes.Buffer)
		return nil
	}
	if err == nil {
		// Replacing the file must not succeed where writing it would fail
		// (a read-only file, say).
		f, err := os.OpenFile(w.target, os.O_WRONLY, 0) //nolint:gosec // G703: the file the caller named
		if err != nil {
			return err //nolint:wrapcheck // WriteFileContext returns file system errors as os.WriteFile does
		}
		_ = f.Close() // opened only to test access; nothing was written
	}
	return w.createTemp(fi)
}

// maxLinks bounds the symbolic links linkTarget follows, as the kernel's
// ELOOP limit does.
const maxLinks = 40

// linkTarget returns path with symbolic links resolved. A dangling link
// resolves to the file it names, which the write creates, as os.WriteFile
// does, instead of replacing the link.
func linkTarget(path string) string {
	if t, err := filepath.EvalSymlinks(path); err == nil {
		return t
	}
	p := path
	for range maxLinks {
		fi, err := os.Lstat(p) //nolint:gosec // G703: the file the caller named, and the links it leads through
		if err != nil || fi.Mode()&fs.ModeSymlink == 0 {
			return p
		}
		dest, err := os.Readlink(p)
		if err != nil {
			return p
		}
		if !filepath.IsAbs(dest) {
			dest = filepath.Join(filepath.Dir(p), dest)
		}
		p = dest
	}
	return p
}

// createTemp creates the temporary file next to the target, which keeps the
// mode of the existing file fi, if any. Where the directory takes no new
// file the PDF is held in memory instead.
func (w *fileWriter) createTemp(fi fs.FileInfo) error {
	dir, base := filepath.Split(w.target)
	for range 100 {
		//nolint:gosec // G404: O_EXCL never opens an existing file or follows a link, and a taken name is retried
		name := filepath.Join(dir, "."+base+"."+strconv.FormatUint(rand.Uint64(), 36)+".tmp")
		//nolint:gosec // G302: 0o644 before umask, as documented for WriteFile; an existing file's mode is copied below
		f, err := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		switch {
		case errors.Is(err, fs.ErrExist):
			continue
		case errors.Is(err, fs.ErrNotExist):
			// no such directory: the error os.WriteFile gives
			return &fs.PathError{Op: "open", Path: w.path, Err: errors.Unwrap(err)}
		case err != nil:
			w.buf = new(bytes.Buffer) // written in place by commit, whose error is the one reported
			return nil                //nolint:nilerr // see above
		}
		w.f, w.tmp = f, name
		if fi != nil {
			// an existing file keeps its permissions, as with os.WriteFile
			_ = f.Chmod(fi.Mode().Perm())
		}
		return nil
	}
	w.buf = new(bytes.Buffer)
	return nil
}

// commit finishes a successful conversion.
func (w *fileWriter) commit() error {
	if w.err == nil && w.f == nil && w.buf == nil {
		w.err = w.open() // nothing was written: still create the file
	}
	if w.err != nil {
		w.abort()
		return w.err
	}
	if w.buf != nil {
		//nolint:gosec // G306: 0o644 before umask, the documented mode of WriteFile
		return os.WriteFile(w.path, w.buf.Bytes(), 0o644) //nolint:wrapcheck // returned as os.WriteFile returns it
	}
	err := w.f.Sync()
	if cerr := w.f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(w.tmp, w.target)
	}
	if err != nil {
		_ = os.Remove(w.tmp) // best effort: the sync, close or rename error is the one reported
		return err           //nolint:wrapcheck // WriteFileContext returns file system errors as os.WriteFile does
	}
	syncDir(filepath.Dir(w.target))
	return nil
}

// syncDir makes a rename in dir durable where the system allows syncing a
// directory. It is best effort: the file is complete under its name either
// way.
func syncDir(dir string) {
	d, err := os.Open(dir) //nolint:gosec // G304: the directory of the file the caller named
	if err != nil {
		return
	}
	_ = d.Sync()
	_ = d.Close()
}

// abort discards a failed conversion: the temporary file is removed, and
// nothing is written in place.
func (w *fileWriter) abort() {
	w.buf = nil
	if w.f == nil {
		return
	}
	_ = w.f.Close() // best effort: the error that stopped the conversion is the one reported
	_ = os.Remove(w.tmp)
}
