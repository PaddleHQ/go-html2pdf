package pdf

import (
	"strings"

	"github.com/PaddleHQ/go-html2pdf/internal/font"
)

// showShaped shows the glyphs of a shaped word, cluster by cluster. tail is
// a space drawn after the word in another run, which the word's last span
// holds as text.
func (w *glyphWriter) showShaped(items []textItem, tail string) {
	for i := 0; i < len(items); {
		w.placed = w.placed[:0]
		end, span := w.placeCluster(items, i)
		if !span && !w.tailNeedsSpan(end == len(items), tail) {
			w.showPlaced()
			i = end
			continue
		}
		// pdftotext reads the gap after a glyph moved toward the next word as
		// no word break, so the span takes the space after the glyph too.
		for end < len(items) && w.lastMoved() {
			end, _ = w.placeCluster(items, end)
		}
		if end < len(items) || !w.lastMoved() {
			tail = ""
		}
		w.restart("/Span << /ActualText " + textString(spanText(items[i:end], tail)) + " >> BDC")
		w.showPlaced()
		w.restart("EMC")
		i = end
	}
}

// tailNeedsSpan reports whether the word's last cluster needs a span to
// hold tail.
func (w *glyphWriter) tailNeedsSpan(last bool, tail string) bool {
	return last && tail != "" && w.lastMoved()
}

func spanText(items []textItem, tail string) string {
	var text strings.Builder
	for _, it := range items {
		text.WriteString(it.text)
	}
	return text.String() + tail
}

// lastMoved reports whether the last glyph placed was moved by shaping.
func (w *glyphWriter) lastMoved() bool {
	return len(w.placed) > 0 && w.placed[len(w.placed)-1].moved()
}

// shapedItems returns the glyphs Face.Shape draws runes with, grouped by
// cluster.
func (w *glyphWriter) shapedItems(runes []rune) []textItem {
	glyphs := w.f.Shape(runes)
	items := make([]textItem, 0, len(glyphs))
	for j := 0; j < len(glyphs); {
		k := j + 1
		for k < len(glyphs) && glyphs[k].Cluster == glyphs[j].Cluster {
			k++
		}
		end := len(runes)
		if k < len(glyphs) {
			end = glyphs[k].Cluster
		}
		start := glyphs[j].Cluster
		if j == 0 {
			start = 0 // characters before the first glyph's cluster drew nothing
		}
		items = w.clusterItems(items, runes[start:max(end, start+1)], glyphs[j:k])
		j = k
	}
	return items
}

// clusterItems appends the items for the glyphs of one cluster, which draw
// chars, and records what each glyph extracts as.
func (w *glyphWriter) clusterItems(items []textItem, chars []rune, glyphs []font.ShapedGlyph) []textItem {
	plain := len(chars) == 1 && len(glyphs) == 1 && glyphs[0].XOff == 0 && glyphs[0].YOff == 0 &&
		glyphs[0].ID == w.f.GlyphID(chars[0])
	w.useCluster(chars, glyphs)
	for i, g := range glyphs {
		it := textItem{gid: g.ID, shaped: true, cluster: glyphs[0].Cluster, advance: g.Advance, dx: g.XOff, dy: g.YOff, span: !plain}
		if i == 0 {
			it.text = string(chars)
		}
		if i == len(glyphs)-1 {
			it.runes = len(chars)
		}
		items = append(items, it)
	}
	return items
}

// useCluster records the glyphs of a cluster as used. A glyph that is a
// character's own glyph extracts as that character. The characters left
// without a glyph extract together from a glyph that owns none, such as a
// conjunct.
func (w *glyphWriter) useCluster(chars []rune, glyphs []font.ShapedGlyph) {
	owned := make([]bool, len(chars))
	owner := make([]int, len(glyphs))
	for i, g := range glyphs {
		owner[i] = w.ownChar(chars, owned, g.ID)
	}
	var rest []rune
	for c, r := range chars {
		if !owned[c] {
			rest = append(rest, r)
		}
	}
	for i, g := range glyphs {
		w.useShapedGlyph(g.ID, chars, owner[i], &rest)
	}
}

// useShapedGlyph records one glyph of a cluster. A glyph shaping added, such
// as the SARA AA that SARA AM decomposes into, extracts as the character the
// face maps to it, never as another character of the cluster: ToUnicode has
// one entry per glyph, shared by every cluster that draws it.
func (w *glyphWriter) useShapedGlyph(gid uint16, chars []rune, owner int, rest *[]rune) {
	switch {
	case gid == 0:
		w.reportMissing(chars)
		w.p.useGlyphText(w.fr, 0, 0xFFFD, "")
	case owner >= 0:
		w.p.useGlyphText(w.fr, gid, chars[owner], "")
	default:
		if r, ok := w.f.CharOf(gid); ok {
			w.p.useGlyphText(w.fr, gid, r, "")
		} else if len(*rest) > 0 {
			w.p.useGlyphText(w.fr, gid, (*rest)[0], string(*rest))
			*rest = nil
		} else {
			w.p.useGlyphText(w.fr, gid, chars[0], "")
		}
	}
}

// ownChar returns the index of the first character not yet owned whose own
// glyph is gid, marking it owned, or -1.
func (w *glyphWriter) ownChar(chars []rune, owned []bool, gid uint16) int {
	for c, r := range chars {
		if !owned[c] && gid != 0 && gid == w.f.GlyphID(r) {
			owned[c] = true
			return c
		}
	}
	return -1
}

// reportMissing reports the characters of a cluster the face has no glyph for.
func (w *glyphWriter) reportMissing(chars []rune) {
	for _, r := range chars {
		if !w.f.Has(r) {
			w.p.doc.missingGlyph(w.f, r)
		}
	}
}
