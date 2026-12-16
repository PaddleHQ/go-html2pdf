package pdf

import (
	"bytes"
	"crypto/sha1" //nolint:gosec // SHA-1 only derives the font subset tag (ISO 32000-1 9.6.4); not used for security
	"fmt"
	"math"
	"slices"
	"strings"
	"unicode/utf16"

	"github.com/PaddleHQ/go-html2pdf/internal/font"

	"golang.org/x/text/unicode/norm"
)

// fontRes is a font used by the document. For embedded fonts it records the
// glyphs drawn so the font can be subset when the document is written.
type fontRes struct {
	resource
	face *font.Face
	used map[uint16]rune   // glyph id => a rune it was drawn for
	text map[uint16]string // glyph id => the characters a glyph drawing several stands for
}

func (d *Document) fontFor(f *font.Face) *fontRes {
	fr := d.fonts.get(f)
	if fr == nil {
		fr = &fontRes{face: f, used: map[uint16]rune{}, text: map[uint16]string{}}
		d.register(&fr.resource, resFont)
		d.fonts.add(f, fr)
	}
	return fr
}

// DrawText draws s left to right from (x, baseline) in the current fill
// color. charSpacing is added after every character and wordSpacing after
// every U+0020 space, both in points.
func (p *Page) DrawText(f *font.Face, size, x, baseline float64, s string, charSpacing, wordSpacing float64) {
	p.DrawTextWith(f, size, x, baseline, s, TextOptions{CharSpacing: charSpacing, WordSpacing: wordSpacing})
}

// TextOptions are the spacing options of DrawTextWith.
type TextOptions struct {
	// CharSpacing is added after every character and WordSpacing after
	// every U+0020 space, both in points.
	CharSpacing, WordSpacing float64
	// Kern applies the font's pair kerning (Face.Kern) between adjacent
	// characters. Standard fonts are never kerned.
	Kern bool
	// Fixed advances each glyph of an embedded font by its advance at the
	// size truncated as Qt does (font.FixedAdvance).
	Fixed bool
	// SpaceAfter says the text is followed by a space drawn in another
	// run, which the text's last /ActualText span then holds as text.
	SpaceAfter bool
}

// DrawTextWith is DrawText with options. The advance is the sum of each
// character's advance, spacing and, with Kern, kerning with the next one.
func (p *Page) DrawTextWith(f *font.Face, size, x, baseline float64, s string, o TextOptions) {
	if f == nil || s == "" || size == 0 {
		return
	}
	fr := p.doc.fontFor(f)
	p.use(&fr.resource)

	std := f.IsStandard()
	b := p.begin(len(s)*5+96, true)
	if !p.inText {
		// Consecutive DrawText calls share one text object: nothing but
		// color, text state and text operators is written until it closes.
		b = append(b, "BT "...)
		p.inText = true
		p.tx, p.ty = math.NaN(), math.NaN()
	}
	b = p.appendTextState(b, fr, size, o, std)
	b = p.appendTextPosition(b, x, baseline)
	if std {
		p.end(append(appendWinAnsiText(b, s), " Tj"...))
		return
	}
	p.end(p.appendGlyphText(b, f, fr, size, x, baseline, s, o))
}

// appendTextState appends the operators setting font, size and spacing.
// Text state persists across text objects and Q, so it is set only on change.
func (p *Page) appendTextState(b []byte, fr *fontRes, size float64, o TextOptions, std bool) []byte {
	if fr != p.gs.font || size != p.gs.fontSize {
		p.gs.font, p.gs.fontSize = fr, size
		b = append(append(b, '/'), fr.name...)
		b = append(appendNum(append(b, ' '), size, 3), " Tf "...)
	}
	if o.CharSpacing != p.gs.charSpace {
		p.gs.charSpace = o.CharSpacing
		b = append(appendNum(b, o.CharSpacing, 3), " Tc "...)
	}
	if std && o.WordSpacing != p.gs.wordSpace {
		p.gs.wordSpace = o.WordSpacing
		b = append(appendNum(b, o.WordSpacing, 3), " Tw "...)
	}
	return b
}

// appendTextPosition moves the text line to (x, baseline). Coordinates are
// rounded as written, so relative Td moves add up to the absolute position.
func (p *Page) appendTextPosition(b []byte, x, baseline float64) []byte {
	x, baseline = round3(x), round3(baseline)
	if math.IsNaN(p.tx) {
		// The page space is flipped, so flip glyphs back upright.
		b = append(appendNums(append(b, "1 0 0 -1 "...), x, baseline), " Tm "...)
	} else {
		// The line matrix is flipped, so the vertical move is negated.
		b = append(appendNums(b, x-p.tx, p.ty-baseline), " Td "...)
	}
	p.tx, p.ty = x, baseline
	return b
}

// appendWinAnsiText appends s as a literal string in WinAnsiEncoding, for a
// standard font, with '?' for characters it cannot encode.
func appendWinAnsiText(b []byte, s string) []byte {
	b = append(b, '(')
	for _, r := range s {
		c, ok := font.WinAnsi(r)
		if !ok {
			c = '?'
		}
		b = appendLiteralByte(b, c)
	}
	return append(b, ')')
}

// maxGlyphDrift is how far, in points, a glyph may sit from its exact
// position: under half a device pixel at 300 dpi.
const maxGlyphDrift = 0.1

// appendGlyphText shows s in an embedded font, recording the glyphs used.
// Word spacing, kerning and the offsets shaping gives a glyph are TJ
// adjustments, as Tw ignores two-byte codes; a vertical offset is a text rise.
// Kerning and fixed advances adjust nearly every glyph by a fraction of a
// point, so adjustments other than word spacing are carried until they reach
// maxGlyphDrift. Nothing is written after the last glyph: the next run is
// placed with Td, which ignores where this one ended.
func (p *Page) appendGlyphText(b []byte, f *font.Face, fr *fontRes, size, x, baseline float64, s string, o TextOptions) []byte {
	w := glyphWriter{p: p, f: f, fr: fr, size: size, o: o, wordAdj: -o.WordSpacing * 1000 / size, b: b, start: len(b)}
	w.charAdv = o.CharSpacing * 1000 / size
	w.color, w.x, w.base, w.mode = f.HasColorGlyphs(), round3(x), round3(baseline), p.gs.textMode
	w.b = append(w.b, '[')
	space := false // the shaped word before drew the space the next plain piece starts with
	off := 0       // where seg starts in s
	for seg, shaped := range font.Segments(s) {
		off += len(seg)
		if !shaped {
			if space {
				seg = seg[1:] // the shaped word before drew this space
			}
			for _, r := range seg {
				w.show(w.place(w.plainItem(r)))
			}
			space = false
			continue
		}
		items := w.shapedItems([]rune(seg))
		if strings.HasPrefix(s[off:], " ") {
			// The space after the word can join its last span; see showShaped.
			sp := w.plainItem(' ')
			sp.text, sp.cluster = " ", spaceAfterWord
			items = append(items, sp)
			space = true
		}
		tail := ""
		if off == len(s) && o.SpaceAfter {
			tail = " "
		}
		w.hasPrev = false // no kerning into or out of a shaped word; see font.Segments
		w.showShaped(items, tail)
	}
	return w.finish()
}

// glyphWriter writes the TJ arrays of appendGlyphText.
type glyphWriter struct {
	p       *Page
	f       *font.Face
	fr      *fontRes
	size    float64
	o       TextOptions
	wordAdj float64
	charAdv float64 // Tc in 1/1000 em

	b                 []byte
	start             int // index of the open array's '['
	open, sep, array  bool
	carry, word, rise float64 // adjustments not yet written; see appendGlyphText
	prev              uint16  // the glyph layout measured before, for kerning
	hasPrev           bool
	placed            []placedGlyph // glyphs of the cluster being written

	// For a face with color glyphs: where the text starts, the pen's offset
	// from there as written (1/1000 em) and the render mode written, as
	// color glyphs are shown invisibly and painted over (see showColorGlyph).
	color   bool
	x, base float64
	pen     float64
	mode    TextRenderMode
}

// spaceAfterWord is the cluster of the space a shaped word draws after it,
// which belongs to no cluster of the word.
const spaceAfterWord = -1

// textItem is a glyph to draw and the text it stands for. Unshaped text has
// one per character; shaped text has the glyphs of each cluster, the first
// carrying the cluster's characters.
type textItem struct {
	gid   uint16
	text  string
	runes int  // characters it ends, set on a cluster's last glyph
	space bool // it draws a lone U+0020, which word spacing follows
	span  bool // its text needs /ActualText: it is not one glyph per character

	shaped          bool
	cluster         int
	advance, dx, dy float64 // shaped: the advance and offset Face.Shape gave, in 1/1000 em
}

// placedGlyph is a glyph with the adjustments around it: kern before it,
// dx and dy where shaping offsets it, adj and word spacing after it.
type placedGlyph struct {
	gid                     uint16
	kern, dx, dy, adj, word float64
}

func (g placedGlyph) moved() bool { return g.dx != 0 || g.dy != 0 }

// plainItem is r drawn with its own glyph.
func (w *glyphWriter) plainItem(r rune) textItem {
	gid := w.p.useGlyph(w.f, w.fr, r)
	return textItem{gid: gid, runes: 1, space: r == ' '}
}

// placeCluster places the shaped cluster at items[i] and returns its end and
// whether it needs /ActualText.
func (w *glyphWriter) placeCluster(items []textItem, i int) (end int, span bool) {
	for end = i; end < len(items) && items[end].cluster == items[i].cluster; end++ {
		g := w.place(items[end])
		span = span || items[end].span || g.moved()
		w.placed = append(w.placed, g)
	}
	return end, span
}

func (w *glyphWriter) showPlaced() {
	for _, g := range w.placed {
		w.show(g)
	}
}

func (w *glyphWriter) place(it textItem) placedGlyph {
	g := placedGlyph{gid: it.gid, dx: it.dx, dy: it.dy}
	if !it.shaped {
		if w.o.Kern && w.hasPrev {
			g.kern = w.f.Kern(w.prev, it.gid)
		}
		w.prev, w.hasPrev = it.gid, true
	}
	g.adj = w.adjust(it)
	if it.space {
		g.word = w.wordAdj
	}
	return g
}

func (w *glyphWriter) show(g placedGlyph) {
	w.carry -= g.kern + g.dx
	if ts := g.dy * w.size / 1000; ts != w.rise {
		w.restart(num(ts) + " Ts") // Ts cannot change inside a TJ array
		w.rise = ts
	}
	if w.word != 0 || math.Abs(w.carry) >= maxGlyphDrift*1000/w.size {
		var adj bool
		if w.b, adj = appendTJAdjust(w.b, w.word+w.carry, w.open); adj {
			w.open, w.sep, w.array = false, true, true
			w.pen -= w.word + w.carry
		}
		w.carry, w.word = 0, 0
	}
	if w.color {
		w.colorGlyph(g.gid)
	}
	if !w.open {
		w.b = appendHexOpen(w.b, w.sep)
		w.open = true
	}
	w.b = appendHex4(w.b, g.gid)
	w.carry += g.dx + g.adj // dx undoes the offset before the next glyph
	w.word = g.word
}

// colorGlyph has the page paint gid in color where the pen is, if it is a
// color glyph, and switches to invisible text for it or back from it.
func (w *glyphWriter) colorGlyph(gid uint16) {
	mode := w.p.gs.textMode
	if w.p.showColorGlyph(w.f, gid, w.size, w.x+w.pen*w.size/1000, w.base-w.rise) {
		mode = TextInvisible
	}
	if mode != w.mode {
		w.restart(fmt.Sprintf("%d Tr", mode))
		w.mode = mode
	}
	w.pen += w.f.GlyphAdvance(gid) + w.charAdv
}

// adjust returns the TJ adjustment after it, which brings the pen to where
// layout measured its text to end: the shaped advance, letter spacing once
// per character of the cluster, word spacing after a space, and for
// unshaped text with Fixed the advance truncated as Qt does.
func (w *glyphWriter) adjust(it textItem) float64 {
	adj := w.charAdv * float64(1-it.runes)
	if it.shaped {
		adj += w.f.GlyphAdvance(it.gid) - it.advance
	} else if w.o.Fixed {
		a := w.f.GlyphAdvance(it.gid)
		adj += a - font.FixedAdvance(a, w.size)*1000/w.size
	}
	return adj
}

// restart ends the open array, writes op and opens another. Carried
// adjustments wait for the next glyph, as neither moves the pen.
func (w *glyphWriter) restart(op string) {
	w.close()
	w.b = append(append(append(w.b, ' '), op...), ' ')
	w.start = len(w.b)
	w.b = append(w.b, '[')
	w.open, w.sep, w.array = false, false, false
}

// close ends the open array, or drops it if it would show nothing.
func (w *glyphWriter) close() {
	if len(w.b) == w.start+1 {
		w.b = bytes.TrimSuffix(w.b[:w.start], []byte(" "))
		return
	}
	w.b = finishGlyphText(w.b, w.start, w.open, w.array)
}

func (w *glyphWriter) finish() []byte {
	w.close()
	if w.rise != 0 {
		w.b = append(w.b, " 0 Ts"...)
	}
	if w.mode != w.p.gs.textMode {
		w.b = fmt.Appendf(w.b, " %d Tr", w.p.gs.textMode)
	}
	return w.b
}

// appendTJAdjust appends a TJ adjustment unless it rounds to zero, closing an
// open hex string first. It reports whether it appended one.
func appendTJAdjust(b []byte, adj float64, open bool) ([]byte, bool) {
	var adjBuf [24]byte
	a := appendNum(adjBuf[:0], adj, 3)
	if string(a) == "0" {
		return b, false
	}
	if open {
		b = append(b, '>')
	}
	return append(append(b, ' '), a...), true
}

// appendHexOpen opens a hex string, after a space if sep.
func appendHexOpen(b []byte, sep bool) []byte {
	if sep {
		b = append(b, ' ')
	}
	return append(b, '<')
}

// finishGlyphText closes the TJ array started at b[start], or turns it into
// a plain Tj string if it holds no adjustment.
func finishGlyphText(b []byte, start int, open, array bool) []byte {
	if open {
		b = append(b, '>')
	}
	if array {
		return append(b, "] TJ"...)
	}
	b = append(b[:start], b[start+1:]...)
	return append(b, " Tj"...)
}

// useGlyph returns the glyph id of r in f and records it as used, with the
// smallest rune drawn with it, for subsetting and ToUnicode.
func (p *Page) useGlyph(f *font.Face, fr *fontRes, r rune) uint16 {
	gid := f.GlyphID(r)
	if gid == 0 {
		p.doc.missingGlyph(f, r)
		// .notdef stands for every missing character: extract it as U+FFFD
		// rather than as one of them.
		r = 0xFFFD
	}
	p.useGlyphText(fr, gid, r, "")
	return gid
}

// useGlyphText records gid as drawn for r. A glyph that draws several
// characters, such as a ligature or conjunct, passes them as text and then
// extracts as them.
func (p *Page) useGlyphText(fr *fontRes, gid uint16, r rune, text string) {
	if prev, ok := fr.used[gid]; !ok || r < prev {
		fr.used[gid] = r
	}
	// The shortest text wins, so a conjunct inside a longer cluster still
	// extracts as its own characters, whatever order the clusters come in.
	if old, ok := fr.text[gid]; len([]rune(text)) > 1 && (!ok || len(text) < len(old)) {
		fr.text[gid] = text
	}
}

// round3 rounds v to the three decimals content stream numbers are written
// with; like appendNum, it maps NaN and infinities to 0.
func round3(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return math.Round(v*1000) / 1000
}

func (f *fontRes) write(w *pdfWriter) error {
	f.id = w.alloc()
	face := f.face
	if face.IsStandard() {
		w.object(f.id, fmt.Sprintf("<< /Type /Font /Subtype /Type1 /BaseFont %s /Encoding /WinAnsiEncoding >>", name(face.PostScriptName())))
		return nil
	}

	gids := make([]int, 0, len(f.used))
	ids := make([]uint16, 0, len(f.used))
	for g := range f.used {
		gids = append(gids, int(g))
		ids = append(ids, g)
	}
	slices.Sort(gids)
	prog, err := face.Subset(ids)
	if err != nil {
		return fmt.Errorf("pdf: embedding %s: %w", face.PostScriptName(), err)
	}
	baseFont := subsetName(face, gids)

	fileID, descID, cidID, uniID := w.alloc(), w.alloc(), w.alloc(), w.alloc()
	// TrueType outlines are a CIDFontType2; bare CFF is a CIDFontType0 whose
	// charset maps CIDs to subset glyphs, so it takes no CIDToGIDMap.
	fontFile, subtype, cidToGID := "/FontFile2", "/CIDFontType2", " /CIDToGIDMap /Identity"
	if prog.Format == font.OutlineCFF {
		fontFile, subtype, cidToGID = "/FontFile3", "/CIDFontType0", ""
		w.stream(fileID, "/Subtype /CIDFontType0C", prog.Data, true)
	} else {
		w.stream(fileID, fmt.Sprintf("/Length1 %d", len(prog.Data)), prog.Data, true)
	}

	flags := 4 // symbolic: glyphs are addressed by id, not by a standard encoding
	if face.Italic() {
		flags |= 64
	}
	bb := face.BBox()
	w.object(descID, fmt.Sprintf("<< /Type /FontDescriptor /FontName %s /Flags %d /FontBBox [%s]"+
		" /ItalicAngle %s /Ascent %s /Descent %s /CapHeight %s /StemV %s %s %s >>",
		baseFont, flags, nums(bb[0], bb[1], bb[2], bb[3]), num(face.ItalicAngle()),
		num(face.Ascent()), num(-face.Descent()), num(face.CapHeight()), num(face.StemV()), fontFile, ref(fileID)))

	w.objectWith(cidID, func(o *objBuf) string {
		return fmt.Sprintf("<< /Type /Font /Subtype %s /BaseFont %s"+
			" /CIDSystemInfo << /Registry %s /Ordering %s /Supplement 0 >> /FontDescriptor %s /DW 1000 /W [%s]%s >>",
			subtype, baseFont, o.str([]byte("Adobe")), o.str([]byte("Identity")), ref(descID),
			glyphWidths(face, gids), cidToGID)
	})

	w.stream(uniID, "", f.toUnicode(gids), true)
	w.object(f.id, fmt.Sprintf("<< /Type /Font /Subtype /Type0 /BaseFont %s /Encoding /Identity-H /DescendantFonts [%s] /ToUnicode %s >>",
		baseFont, ref(cidID), ref(uniID)))
	return nil
}

// subsetName returns the /BaseFont of the subset holding the sorted glyph ids
// gids: the PostScript name behind a six-letter tag derived from the glyph set.
func subsetName(face *font.Face, gids []int) string {
	// Writes to a hash never fail.
	h := sha1.New() //nolint:gosec // subset tag, not security; another hash would change every embedded font name
	_, _ = fmt.Fprint(h, face.PostScriptName(), gids)
	sum := h.Sum(nil)
	tag := make([]byte, 6)
	for i := range tag {
		tag[i] = 'A' + sum[i]%26
	}
	psName := strings.Map(func(r rune) rune {
		if r > 126 || needsNameEscape(byte(r)) {
			return -1
		}
		return r
	}, face.PostScriptName())
	if psName == "" {
		psName = "Font"
	}
	return name(string(tag) + "+" + psName)
}

// glyphWidths returns the contents of the /W array for the sorted glyph ids
// gids, one entry per run of consecutive glyph ids.
func glyphWidths(face *font.Face, gids []int) string {
	var widths strings.Builder
	for i := 0; i < len(gids); {
		j := i
		fmt.Fprintf(&widths, "%d [", gids[i])
		for ; j < len(gids) && gids[j] == gids[i]+(j-i); j++ {
			if j > i {
				widths.WriteByte(' ')
			}
			widths.WriteString(num(face.GlyphAdvance(uint16(gids[j]))))
		}
		widths.WriteString("] ")
		i = j
	}
	return strings.TrimSpace(widths.String())
}

// toUnicode builds the CMap mapping glyph ids back to text.
func (f *fontRes) toUnicode(gids []int) []byte {
	var b strings.Builder
	b.WriteString("/CIDInit /ProcSet findresource begin\n12 dict begin\nbegincmap\n" +
		"/CIDSystemInfo << /Registry (Adobe) /Ordering (UCS) /Supplement 0 >> def\n" +
		"/CMapName /Adobe-Identity-UCS def\n/CMapType 2 def\n" +
		"1 begincodespacerange\n<0000> <FFFF>\nendcodespacerange\n")
	var line []byte
	for i := 0; i < len(gids); i += 100 {
		chunk := gids[i:min(i+100, len(gids))]
		fmt.Fprintf(&b, "%d beginbfchar\n", len(chunk))
		for _, g := range chunk {
			line = append(appendHex4(append(line[:0], '<'), uint16(g)), "> <"...)
			if text, ok := f.text[uint16(g)]; ok {
				for _, r := range text {
					line = appendUTF16(line, r)
				}
			} else {
				line = appendUTF16(line, extractedRune(f.used[uint16(g)]))
			}
			line = append(line, ">\n"...)
			b.Write(line)
		}
		b.WriteString("endbfchar\n")
	}
	b.WriteString("endcmap\nCMapName currentdict /CMap defineresource pop\nend\nend\n")
	return []byte(b.String())
}

// appendUTF16 appends r as UTF-16 hex.
func appendUTF16(b []byte, r rune) []byte {
	var units [2]uint16
	for _, u := range utf16.AppendRune(units[:0], r) {
		b = appendHex4(b, u)
	}
	return b
}

// extractedRune returns the character a glyph drawn for r copies as. bidi.Shape
// draws Arabic letters as presentation forms (U+FB50..U+FDFF and
// U+FE70..U+FEFF); a form of one letter copies as that letter, so that
// extracted text is searchable. A ligature of several letters (lam-alef)
// keeps its code point: the glyphs are in visual order, and extractors that
// reverse RTL runs would reverse the letters of a multi-letter entry too.
func extractedRune(r rune) rune {
	if r >= 0xFB50 && r <= 0xFDFF || r >= 0xFE70 && r <= 0xFEFF {
		if d := []rune(norm.NFKC.String(string(r))); len(d) == 1 {
			return d[0]
		}
	}
	return r
}
