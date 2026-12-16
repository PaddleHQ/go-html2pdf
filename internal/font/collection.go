package font

import (
	"bytes"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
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
	mu           sync.RWMutex
	added        faceSet
	rules        map[string][]*ruleFace // faces declared by rules, by lower-cased family
	ruleFamilies []string               // keys of rules in declaration order
	system       func() *systemFonts    // nil: no system fonts
	fallbacks    map[fallbackKey]*Face
	cands        map[candKey][]cand
	gen          uint64 // bumped by reset; a decision computed under an older gen is not cached

	// local holds the lower-cased families of the rules declared Local.
	local map[string]bool
}

type fallbackKey struct {
	r      rune
	weight int
	italic bool
	emoji  bool // see EmojiFallback
}

// NewCollection returns a collection that includes the fonts installed on the
// system. The font directories are scanned once per process, when a
// collection first needs them, and every collection shares that scan: fonts
// installed later are not seen until the process restarts.
func NewCollection() *Collection { return &Collection{system: installedFonts} }

// NewEmptyCollection returns a collection without system fonts: only added
// fonts and the standard PDF fonts are available.
func NewEmptyCollection() *Collection { return &Collection{} }

// AddFile adds every usable face of a .ttf, .otf, .ttc, .otc, .woff or
// .woff2 file, with TrueType or CFF outlines. An error about the file's
// contents does not repeat its path, which the caller knows.
func (c *Collection) AddFile(path string) error {
	faces, err := ScanFile(path)
	if err != nil {
		return err
	}
	c.AddFaces(faces)
	return nil
}

// ScanFile returns the faces of a font file that AddFile would add, so that
// several collections can share them without reading the file again.
func ScanFile(path string) ([]*Face, error) {
	faces, err := scanFile(path)
	if err != nil {
		return nil, err
	}
	return usableFaces(faces)
}

// AddFaces adds faces returned by ScanFile.
func (c *Collection) AddFaces(faces []*Face) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, f := range faces {
		c.added.add(f)
	}
	c.reset()
}

// AddData adds a font held in memory: TrueType or OpenType (TrueType or CFF
// outlines, collections included), WOFF or WOFF2. With an empty family,
// every face is added under its own family name and style. A non-empty
// family declares the font's first usable face for that family and style,
// as AddRule does for every character, with the given weight (1 to 1000)
// and style. The collection keeps a copy of data, which its faces read
// lazily: the caller may reuse its buffer.
func (c *Collection) AddData(data []byte, family string, weight int, italic bool) error {
	faces, err := memoryFaces(bytes.Clone(data))
	if err != nil {
		return err
	}
	if family == "" {
		return c.addFaces(faces)
	}
	usable, err := usableFaces(faces)
	if err != nil {
		return err
	}
	c.addRuleFace(FaceRule{Family: family, MinWeight: weight, MaxWeight: weight, Italic: italic}, usable[0])
	return nil
}

// memoryFaces describes every face of a font held in memory, decoding WOFF
// and WOFF2. The faces read data lazily, so it must not change.
func memoryFaces(data []byte) ([]*Face, error) {
	data, err := unwrapFont(data)
	if err != nil {
		return nil, err
	}
	faces, err := scanReader(bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	for _, f := range faces {
		f.src.data = data
	}
	return faces, nil
}

// usableFaces loads the faces and returns those that load; with none, the
// first load error.
func usableFaces(faces []*Face) ([]*Face, error) {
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
		return nil, firstErr
	}
	return usable, nil
}

func (c *Collection) addFaces(faces []*Face) error {
	usable, err := usableFaces(faces)
	if err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, f := range usable {
		c.added.add(f)
	}
	c.reset()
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
	faces, err := scanOpenFile(file)
	for _, f := range faces {
		f.src.path = path
		if f.family == "" {
			base := filepath.Base(path)
			f.family = strings.TrimSuffix(base, filepath.Ext(base))
		}
	}
	return faces, err
}

// systemFonts is a scan of the installed fonts.
type systemFonts struct {
	faceSet
	sweep []string // every family, in the order of the final fallback sweep

	mu        sync.RWMutex
	fallbacks map[fallbackKey]*Face // including misses; the font set never changes
	styleSets map[styleKey]*lazyStyled
}

func newSystemFonts(set faceSet) *systemFonts {
	return &systemFonts{faceSet: set, sweep: sweepFamilies(set.families), fallbacks: map[fallbackKey]*Face{}}
}

// installedFonts scans the host's font directories once per process.
var installedFonts = sync.OnceValue(func() *systemFonts {
	return newSystemFonts(scanDirs(systemFontDirs()))
})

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

// Generic family names.
const (
	familySansSerif = "sans-serif"
	familySerif     = "serif"
	familyMonospace = "monospace"
)

// Family names (lower case) used in several of the lists below.
const (
	familyArial          = "arial"
	familyHelvetica      = "helvetica"
	familyLiberationSans = "liberation sans"
	familyTimes          = "times"
	familyTimesNewRoman  = "times new roman"
	familyCourier        = "courier"
	familyMenlo          = "menlo"
)

// defaultFamilies are tried, in order, for Qt's default font, which draws a
// family list none of whose families is installed: fontconfig's default
// sans-serif.
var defaultFamilies = []string{familyArial, familyHelvetica, familyLiberationSans, "dejavu sans", "noto sans"}

// genericFamilies maps the generic family names to the family QtWebKit
// asks Qt for: QWebSettings's defaults, Qt's QFont::defaultFamily for each
// style hint. Like any other family, it is drawn only when it, or a
// metric-compatible alias of it, is installed; otherwise the next family of
// the list is tried. Newer generic names (system-ui, ui-serif, ...) are
// unknown to QtWebKit and so are ordinary family names.
var genericFamilies = map[string]string{
	familySansSerif: familyHelvetica, familySerif: familyTimes, familyMonospace: "courier new",
	"cursive": "comic sans ms", "fantasy": "impact",
}

// Groups of metric-compatible families that stand in for one another.
var aliasGroups = [][]string{
	{familyHelvetica, familyArial, familyLiberationSans, "arimo"},
	{familyTimes, familyTimesNewRoman, "liberation serif", "tinos"},
	{familyCourier, "courier new", "liberation mono", "cousine"},
}

func aliasesOf(name string) []string {
	for _, g := range aliasGroups {
		if slices.Contains(g, name) {
			return g
		}
	}
	return nil
}

// standardFamilyFor guesses which standard font family suits a CSS family.
func standardFamilyFor(name string) string {
	switch {
	case isMonospaceFamily(name):
		return stdCourier
	case strings.Contains(name, "sans"):
		return stdHelvetica
	case isSerifFamily(name):
		return stdTimes
	}
	return ""
}

// isMonospaceFamily reports whether a CSS family name looks monospaced.
func isMonospaceFamily(name string) bool {
	switch name {
	case familyMonospace, "ui-monospace", familyMenlo, "monaco", "consolas":
		return true
	}
	return strings.Contains(name, familyCourier) || strings.Contains(name, "mono")
}

// isSerifFamily reports whether a CSS family name looks like a serif one.
func isSerifFamily(name string) bool {
	switch name {
	case familySerif, "ui-serif", "georgia", "tinos":
		return true
	}
	return strings.Contains(name, familyTimes) || strings.Contains(name, familySerif) ||
		strings.Contains(name, "garamond") || strings.Contains(name, "palatino")
}

// lookup returns the faces of a family, added fonts shadowing system ones.
func (c *Collection) lookup(family string) []*Face {
	c.mu.RLock()
	faces := c.added.byFamily[family]
	c.mu.RUnlock()
	if len(faces) == 0 && c.system != nil {
		faces = c.system().byFamily[family]
	}
	return faces
}

// styleScore ranks how well a face suits the requested weight and style;
// lower is better: slant first, then width, then the CSS font-weight
// matching order, and only among equal weights the ordinary subfamily names.
func styleScore(f *Face, weight int, italic bool) int {
	score := 4 * weightDistance(f.weight, f.weight, weight)
	if f.italic != italic {
		score += 1 << 20
	}
	if f.width != 5 {
		score += 1 << 19
	}
	switch strings.ToLower(f.subfamily) {
	case "regular", "bold", "italic", "bold italic", "oblique", "bold oblique", "roman", "book", "":
	default:
		score++
	}
	return score
}

func byStyle(faces []*Face, weight int, italic bool) []*Face {
	if len(faces) < 2 {
		return faces
	}
	weight = qtWeight(weight)
	sorted := append([]*Face(nil), faces...)
	sort.SliceStable(sorted, func(i, j int) bool {
		return styleScore(sorted[i], weight, italic) < styleScore(sorted[j], weight, italic)
	})
	return sorted
}

// qtWeight is the weight QtWebKit asks Qt for when it matches a CSS weight
// against installed faces: 100 and 200 are Light, 300 to 500 Normal, 600
// DemiBold, 700 and 800 Bold and 900 Black (WebKit's toQFontWeight).
func qtWeight(w int) int {
	switch {
	case w <= 200:
		return 300
	case w < 600:
		return 400
	case w < 700:
		return 600
	case w < 900:
		return 700
	}
	return 900
}

// Match returns the face for a CSS font-family list (in priority order,
// case-insensitive, generic names allowed) in the closest available style
// to a weight from 1 to 1000 (400 normal, 700 bold): the first available
// font, which draws a space (see Selection.Primary). It never returns nil:
// when nothing matches it falls back to the default sans-serif fonts and
// finally to a standard PDF font.
func (c *Collection) Match(families []string, weight int, italic bool) *Face {
	return c.Select(families, weight, italic).Primary()
}

// Families tried by Fallback after those preferred for the script (see
// scriptFamilies), before sweeping every system font.
var fallbackFamilies = []string{
	familyArial, familyHelvetica, familyLiberationSans, "dejavu sans", "noto sans",
	"arial unicode ms", "lucida grande", "apple symbols", familyMenlo,
	"stheiti", "heiti sc", "songti sc", "pingfang sc", "apple sd gothic neo",
	"noto sans cjk sc", "noto sans cjk jp", "wenquanyi micro hei", "droid sans fallback",
	"noto sans symbols", "noto sans symbols2", "dejavu sans mono", "freesans", "freeserif", "unifont",
	"segoe ui", "segoe ui symbol", "microsoft yahei", "simsun", "ms gothic", "malgun gothic",
	familyTimesNewRoman, "geneva",
}

// Fallback returns a face that has a glyph for r, preferring the requested
// weight (1 to 1000, rounded to the nearest 100) and style, or nil if no
// available font covers it.
func (c *Collection) Fallback(r rune, weight int, italic bool) *Face {
	weight = fallbackWeight(weight)
	key := fallbackKey{r: r, weight: weight, italic: italic}
	c.mu.RLock()
	f, ok := c.fallbacks[key]
	gen := c.gen
	c.mu.RUnlock()
	if ok {
		return f
	}
	f = c.findFallback(r, weight, italic)
	c.storeFallback(key, f, gen)
	return f
}

// EmojiFallback returns a face that draws r as an emoji, preferring color
// fonts, then the monochrome emoji fonts, or nil if none has a glyph for it.
func (c *Collection) EmojiFallback(r rune, weight int, italic bool) *Face {
	weight = fallbackWeight(weight)
	key := fallbackKey{r: r, weight: weight, italic: italic, emoji: true}
	c.mu.RLock()
	f, ok := c.fallbacks[key]
	gen := c.gen
	addedFamilies := append([]string(nil), c.added.families...)
	c.mu.RUnlock()
	if ok {
		return f
	}
	for _, fam := range addedFamilies {
		c.mu.RLock()
		faces := c.added.byFamily[fam]
		c.mu.RUnlock()
		for _, af := range byStyle(faces, weight, italic) {
			if af.colorLayers && af.Has(r) {
				f = af
				break
			}
		}
		if f != nil {
			break
		}
	}
	if f == nil && c.system != nil {
		f = c.system().emojiFallback(r, weight, italic)
	}
	c.storeFallback(key, f, gen)
	return f
}

// storeFallback caches a decision unless the set of fonts changed since gen
// was read.
func (c *Collection) storeFallback(key fallbackKey, f *Face, gen uint64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.gen != gen {
		return
	}
	if c.fallbacks == nil || len(c.fallbacks) >= maxFallbacks {
		c.fallbacks = map[fallbackKey]*Face{}
	}
	c.fallbacks[key] = f
}

// maxFallbacks bounds a fallback cache; a full cache starts over.
const maxFallbacks = 1 << 16

// fallbackWeight rounds a weight to the nearest 100 within 100 to 1000, so
// that a document using every weight from 1 to 1000 costs ten fallback
// styles, not a thousand.
func fallbackWeight(w int) int {
	return min(max((w+50)/100*100, 100), 1000)
}

func (c *Collection) findFallback(r rune, weight int, italic bool) *Face {
	c.mu.RLock()
	addedFamilies := append([]string(nil), c.added.families...)
	ruleFamilies := append([]string(nil), c.ruleFamilies...)
	c.mu.RUnlock()
	if f := c.addedFallback(addedFamilies, r, weight, italic); f != nil {
		return f
	}
	// Then the faces declared by rules, of any family, that cover r.
	if f := c.ruleFallback(ruleFamilies, r, weight, italic); f != nil {
		return f
	}
	if c.system != nil {
		if f := c.system().fallback(r, weight, italic); f != nil {
			return f
		}
	}
	if f := standardFor(stdHelvetica, weight >= 600, italic); f.Has(r) {
		return f
	}
	return nil
}

// addedFallback returns the first face of the added families, by style,
// with a glyph for r.
func (c *Collection) addedFallback(families []string, r rune, weight int, italic bool) *Face {
	for _, fam := range families {
		c.mu.RLock()
		faces := c.added.byFamily[fam]
		c.mu.RUnlock()
		if f := faceWithGlyph(faces, r, weight, italic); f != nil {
			return f
		}
	}
	return nil
}

// ruleFallback returns the first face declared by rules of the families
// whose unicode-range includes r and that has a glyph for it.
func (c *Collection) ruleFallback(families []string, r rune, weight int, italic bool) *Face {
	for _, fam := range families {
		for _, k := range c.candidates(fam, weight, italic) {
			if !k.covers(r) {
				continue
			}
			if f := k.face(); f != nil && f.Has(r) {
				return f
			}
		}
	}
	return nil
}

// faceWithGlyph returns the first of the faces, by style, with a glyph for
// r.
func faceWithGlyph(faces []*Face, r rune, weight int, italic bool) *Face {
	for _, f := range byStyle(faces, weight, italic) {
		if f.Has(r) {
			return f
		}
	}
	return nil
}
