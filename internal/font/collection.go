package font

import (
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

// faceSet is a group of faces indexed by lower-cased family name.
type faceSet struct {
	faces    []*Face
	byFamily map[string][]*Face
	families []string // index keys in insertion order
}

func (s *faceSet) add(f *Face) {
	if s.byFamily == nil {
		s.byFamily = map[string][]*Face{}
	}
	s.faces = append(s.faces, f)
	keys := []string{strings.ToLower(f.family)}
	// Also index the legacy (name ID 1) family, so that both "Helvetica Neue"
	// and "Helvetica Neue Light" can be asked for.
	if l := strings.ToLower(f.legacyFamily); l != "" && l != keys[0] {
		keys = append(keys, l)
	}
	for _, k := range keys {
		if k == "" {
			continue
		}
		if _, ok := s.byFamily[k]; !ok {
			s.families = append(s.families, k)
		}
		s.byFamily[k] = append(s.byFamily[k], f)
	}
}

// Collection is a set of fonts to match CSS font requests against. It is safe
// for concurrent use.
type Collection struct {
	mu    sync.RWMutex
	added faceSet
}

// NewEmptyCollection returns a collection without system fonts: only added
// fonts and the standard PDF fonts are available.
func NewEmptyCollection() *Collection { return &Collection{} }

// AddFile adds every usable face of a .ttf, .otf, .ttc, .otc, .woff or
// .woff2 file, with TrueType or CFF outlines. An error about the file's
// contents does not repeat its path, which the caller knows.
func (c *Collection) AddFile(path string) error {
	faces, err := scanFile(path)
	if err != nil {
		return err
	}
	return c.addFaces(faces)
}

func (c *Collection) addFaces(faces []*Face) error {
	var usable []*Face
	var firstErr error
	for _, f := range faces {
		if f.load() == nil {
			if firstErr == nil {
				firstErr = f.src.err
			}
			continue
		}
		usable = append(usable, f)
	}
	if len(usable) == 0 {
		if firstErr == nil {
			firstErr = errNoGlyf
		}
		return firstErr
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, f := range usable {
		c.added.add(f)
	}
	return nil
}

// scanReader describes every usable face in a font file.
func scanReader(r io.ReaderAt) ([]*Face, error) {
	offs, err := faceOffsets(r)
	if err != nil {
		return nil, err
	}
	cache := newTableCache(readerSize(r))
	cr := &cachedReader{ReaderAt: r, cache: cache}
	var faces []*Face
	var firstErr error
	for _, off := range offs {
		f, err := scanFace(cr, off)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		f.src.cache = cache
		faces = append(faces, f)
	}
	if len(faces) == 0 {
		return nil, firstErr
	}
	return faces, nil
}

func scanFile(path string) ([]*Face, error) {
	file, err := openSized(path)
	if err != nil {
		return nil, err
	}
	defer file.close()
	faces, err := scanReader(file)
	for _, f := range faces {
		f.src.path = path
		if f.family == "" {
			base := filepath.Base(path)
			f.family = strings.TrimSuffix(base, filepath.Ext(base))
		}
	}
	return faces, err
}

func systemFontDirs() []string {
	home, _ := os.UserHomeDir()
	inHome := func(p ...string) string {
		if home == "" {
			return ""
		}
		return filepath.Join(append([]string{home}, p...)...)
	}
	switch runtime.GOOS {
	case "darwin":
		// Supplemental is covered by the recursive walk of its parent.
		return []string{"/System/Library/Fonts", "/Library/Fonts", inHome("Library", "Fonts")}
	case "windows":
		windir := os.Getenv("WINDIR")
		if windir == "" {
			windir = `C:\Windows`
		}
		dirs := []string{filepath.Join(windir, "Fonts")}
		if local := os.Getenv("LOCALAPPDATA"); local != "" {
			dirs = append(dirs, filepath.Join(local, "Microsoft", "Windows", "Fonts"))
		}
		return dirs
	default:
		// The fontconfig defaults, plus the XDG data directories (which
		// also cover Flatpak and Nix profiles). Each is walked recursively,
		// e.g. /usr/share/fonts/opentype/noto for fonts-noto-cjk.
		dirs := []string{"/usr/share/fonts", "/usr/local/share/fonts", inHome(".fonts")}
		if d := os.Getenv("XDG_DATA_HOME"); filepath.IsAbs(d) {
			dirs = append(dirs, filepath.Join(d, "fonts"))
		} else {
			dirs = append(dirs, inHome(".local", "share", "fonts"))
		}
		for _, d := range filepath.SplitList(os.Getenv("XDG_DATA_DIRS")) {
			if filepath.IsAbs(d) {
				dirs = append(dirs, filepath.Join(d, "fonts"))
			}
		}
		return dedupeDirs(dirs)
	}
}

// dedupeDirs drops empty and repeated directories, and those inside another
// one in the list (which is walked recursively).
func dedupeDirs(dirs []string) []string {
	var out []string
	for i, d := range dirs {
		if d == "" {
			continue
		}
		d = filepath.Clean(d)
		dup := false
		for j, e := range dirs {
			if e == "" || i == j {
				continue
			}
			e = filepath.Clean(e)
			if strings.HasPrefix(d, e+string(filepath.Separator)) || (e == d && j < i) {
				dup = true
				break
			}
		}
		if !dup {
			out = append(out, d)
		}
	}
	return out
}

// scanDirs walks the directories and describes every usable font face found.
// Unreadable or unsupported files are ignored.
func scanDirs(dirs []string) faceSet {
	paths := fontFiles(dirs)
	results := make([][]*Face, len(paths))
	var wg sync.WaitGroup
	next := make(chan int)
	for w := 0; w < min(8, len(paths)); w++ {
		wg.Go(func() {
			for i := range next {
				results[i] = scanFileSafe(paths[i])
			}
		})
	}
	for i := range paths {
		next <- i
	}
	close(next)
	wg.Wait()

	var set faceSet
	for _, faces := range results {
		for _, f := range faces {
			set.add(f)
		}
	}
	return set
}

// fontWalker collects font files, following symlinked directories, with each
// resolved directory visited at most once.
type fontWalker struct {
	paths []string
	seen  map[string]bool
}

func (w *fontWalker) walk(dir string) {
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil || w.seen[resolved] {
		return
	}
	w.seen[resolved] = true
	// The callback never fails, so neither does the walk: unreadable
	// directories and files are skipped.
	_ = filepath.WalkDir(resolved, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil //nolint:nilerr // unreadable entries are skipped
		}
		return w.visit(resolved, p, d)
	})
}

func (w *fontWalker) visit(root, p string, d fs.DirEntry) error {
	switch {
	case d.IsDir():
		if p != root && w.seen[p] {
			return filepath.SkipDir
		}
		w.seen[p] = true
	case d.Type()&fs.ModeSymlink != 0:
		w.follow(p)
	case isFontFile(p):
		w.paths = append(w.paths, p)
	}
	return nil
}

// follow handles a symlink met during a walk.
func (w *fontWalker) follow(p string) {
	fi, err := os.Stat(p)
	if err != nil {
		return
	}
	if fi.IsDir() {
		w.walk(p)
		return
	}
	if isFontFile(p) {
		w.paths = append(w.paths, p)
	}
}

// fontFiles returns the font files (by extension) in the directories and
// their subdirectories, skipping what cannot be read. Symlinked directories
// are followed, as fontconfig does (Nix and Flatpak font directories are
// symlinks).
func fontFiles(dirs []string) []string {
	w := &fontWalker{seen: map[string]bool{}}
	for _, dir := range dirs {
		if dir != "" {
			w.walk(dir)
		}
	}
	return w.paths
}

// isFontFile reports whether the path has the extension of a font file
// that system font scanning reads.
func isFontFile(p string) bool {
	switch strings.ToLower(filepath.Ext(p)) {
	case ".ttf", ".otf", ".ttc", ".otc":
		return true
	}
	return false
}

// scanFileSafe scans a system font file, treating a file that makes the
// parser panic as unusable: a panic in this background goroutine could not
// be recovered by the caller and would end the process.
func scanFileSafe(path string) (faces []*Face) {
	defer func() {
		if recover() != nil {
			faces = nil
		}
	}()
	faces, _ = scanFile(path)
	return faces
}
