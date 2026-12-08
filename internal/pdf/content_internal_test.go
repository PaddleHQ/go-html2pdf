package pdf

import (
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/font"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// ---- a small content-stream interpreter used to check text output ----

// shownText is one text-showing operator with the state it was shown in.
type shownText struct {
	font         string
	size, tc, tw float64
	fill         string // operands and operator of the last g/rg
	x, y         float64
	text         string
	adv          float64 // horizontal advance in text space, when the font is known
}

type textGState struct {
	font         string
	size, tc, tw float64
	fill         string
}

// markedSeq is an open marked-content sequence: the q depth and text
// object it was opened in (textObj 0 for none).
type markedSeq struct {
	q, textObj int
	mcid       int // -1 for none
}

// interpretText runs the content stream, enforcing the PDF rules on where
// operators may appear, and returns the text shown with the font, spacing,
// color and position in effect for each run. For the fonts in faces (by
// resource name) it also computes each run's advance: glyph widths, Tc, Tw
// on single-byte spaces and TJ adjustments.
//
// Marked-content sequences (BMC/BDC … EMC) must nest, and each must lie
// within one q/Q level and one text object or contain them whole; MCIDs
// must number 0, 1, 2, … in the order they appear.
func interpretText(t *testing.T, content string, faces map[string]*font.Face) []shownText {
	t.Helper()
	var (
		out        []shownText
		gs         = textGState{fill: "0 g"}
		stack      []textGState
		inText     bool
		textObj    int // number of the current text object
		marked     []markedSeq
		mcids      int
		placed     bool // Tm or Td since the last show
		tm, tlm    Matrix
		operands   []string
		arrayDepth int
	)
	inTextOK := map[string]bool{
		"Tf": true, "Tc": true, "Tw": true, "Tm": true, "Td": true, "Tj": true, "TJ": true,
		"g": true, "rg": true, "G": true, "RG": true, "Tr": true, "ET": true, "BMC": true, "BDC": true, "EMC": true,
	}
	curText := func() int {
		if inText {
			return textObj
		}
		return 0
	}
	f2 := func(s string) float64 {
		v, err := strconv.ParseFloat(s, 64)
		require.NoError(t, err, "bad number %q", s)
		return v
	}
	f := func(i int) float64 { return f2(operands[i]) }
	// advance returns the advance of a string operand.
	advance := func(tok string) float64 {
		face := faces[gs.font]
		if face == nil {
			return 0
		}
		s, w := decodeString(t, tok), 0.0
		if tok[0] == '<' {
			require.False(t, face.IsStandard() || len(s)%4 != 0, "hex string %s for font %s", tok, gs.font)
			for i := 0; i < len(s); i += 4 {
				gid, err := strconv.ParseUint(s[i:i+4], 16, 16)
				require.NoError(t, err, "bad hex string %s", tok)
				w += face.GlyphAdvance(uint16(gid))*gs.size/1000 + gs.tc
			}
			return w
		}
		require.True(t, face.IsStandard(), "literal string %s for embedded font %s", tok, gs.font)
		for i := 0; i < len(s); i++ {
			w += face.Advance(rune(s[i]))*gs.size/1000 + gs.tc
			if s[i] == ' ' {
				w += gs.tw
			}
		}
		return w
	}
	show := func(s string, adv float64) {
		require.True(t, inText && placed && gs.font != "", "text shown outside a text object, without positioning or without a font (inText=%v placed=%v font=%q)", inText, placed, gs.font)
		out = append(out, shownText{gs.font, gs.size, gs.tc, gs.tw, gs.fill, tm[4], tm[5], s, adv})
		placed = false
	}
	for _, tok := range tokenize(t, content) {
		switch {
		case tok == "[":
			arrayDepth++
			operands = append(operands, tok)
			continue
		case tok == "]":
			arrayDepth--
			operands = append(operands, tok)
			continue
		case arrayDepth > 0 || tok[0] == '(' || tok[0] == '<' || tok[0] == '/' || tok[0] == '-' || tok[0] == '.' || tok[0] >= '0' && tok[0] <= '9':
			operands = append(operands, tok)
			continue
		}
		op := tok
		require.False(t, inText && !inTextOK[op], "operator %q inside a text object", op)
		switch op {
		case "BT":
			require.False(t, inText, "nested BT")
			inText, placed, tm, tlm = true, false, Identity, Identity
			textObj++
		case "ET":
			if n := len(marked); n > 0 {
				require.NotEqual(t, textObj, marked[n-1].textObj, "ET inside a marked-content sequence opened in the text object")
			}
			inText = false
		case "BMC", "BDC":
			require.True(t, len(operands) > 0 && operands[0][0] == '/', "%s without a tag", op)
			seq := markedSeq{q: len(stack), textObj: curText(), mcid: -1}
			if op == "BDC" {
				if m := regexp.MustCompile(`/MCID (\d+)`).FindStringSubmatch(operands[1]); m != nil {
					seq.mcid, _ = strconv.Atoi(m[1])
					require.Equal(t, mcids, seq.mcid, "MCID")
					mcids++
					for _, o := range marked {
						require.Negative(t, o.mcid, "marked content with an MCID nested in another")
					}
				}
			}
			marked = append(marked, seq)
		case "EMC":
			n := len(marked)
			require.NotZero(t, n, "EMC without BMC/BDC")
			m := marked[n-1]
			require.True(t, m.q == len(stack) && m.textObj == curText(), "marked-content sequence straddles q/Q or BT/ET (opened at q depth %d text object %d, closed at %d, %d)",
				m.q, m.textObj, len(stack), curText())
			marked = marked[:n-1]
		case "q":
			stack = append(stack, gs)
		case "Q":
			require.NotEmpty(t, stack, "unbalanced Q")
			if n := len(marked); n > 0 {
				require.NotEqual(t, len(stack), marked[n-1].q, "Q inside a marked-content sequence opened at its level")
			}
			gs, stack = stack[len(stack)-1], stack[:len(stack)-1]
		case "Tf":
			gs.font, gs.size = operands[0], f(1)
		case "Tc":
			gs.tc = f(0)
		case "Tw":
			gs.tw = f(0)
		case "g", "rg":
			gs.fill = strings.Join(append(operands, op), " ")
		case "Tm":
			require.True(t, inText, "Tm outside a text object")
			tm = Matrix{f(0), f(1), f(2), f(3), f(4), f(5)}
			tlm, placed = tm, true
		case "Td":
			require.True(t, inText, "Td outside a text object")
			tm = Matrix{1, 0, 0, 1, f(0), f(1)}.Mul(tlm)
			tlm, placed = tm, true
		case "Tj":
			show(decodeString(t, operands[0]), advance(operands[0]))
		case "TJ":
			var s strings.Builder
			adv := 0.0
			for _, o := range operands {
				switch {
				case o[0] == '(' || o[0] == '<':
					s.WriteString(decodeString(t, o))
					adv += advance(o)
				case o != "[" && o != "]":
					adv -= f2(o) * gs.size / 1000
				}
			}
			show(s.String(), adv)
		}
		operands = operands[:0]
	}
	require.False(t, inText || len(stack) != 0 || len(marked) != 0, "content ends inside a text object (%v) or with %d unrestored q or %d open marked-content sequences", inText, len(stack), len(marked))
	return out
}

func tokenize(t *testing.T, s string) []string {
	var toks []string
	for i := 0; i < len(s); {
		c := s[i]
		switch {
		case c == ' ' || c == '\n' || c == '\r' || c == '\t':
			i++
		case c == '[' || c == ']':
			toks = append(toks, s[i:i+1])
			i++
		case strings.HasPrefix(s[i:], "<<"):
			// a dictionary (a marked-content property list) as one operand
			j, depth := i+2, 1
			for depth > 0 {
				switch {
				case j >= len(s):
					require.Fail(t, "unterminated dictionary")
				case strings.HasPrefix(s[j:], "<<"):
					depth++
					j += 2
				case strings.HasPrefix(s[j:], ">>"):
					depth--
					j += 2
				case s[j] == '<':
					j += strings.IndexByte(s[j:], '>') + 1
				case s[j] == '(':
					for k := 1; ; k++ {
						if s[j+k] == '\\' {
							k++
						} else if s[j+k] == ')' {
							j += k + 1
							break
						}
					}
				default:
					j++
				}
			}
			toks = append(toks, s[i:j])
			i = j
		case c == '(':
			j, depth := i+1, 1
			for ; depth > 0; j++ {
				require.Less(t, j, len(s), "unterminated string")
				switch s[j] {
				case '\\':
					j++
				case '(':
					depth++
				case ')':
					depth--
				}
			}
			toks = append(toks, s[i:j])
			i = j
		case c == '<':
			j := strings.IndexByte(s[i:], '>') + i + 1
			toks = append(toks, s[i:j])
			i = j
		default:
			j := i + 1
			for j < len(s) && !strings.ContainsRune(" \n\r\t[]()</", rune(s[j])) {
				j++
			}
			toks = append(toks, s[i:j])
			i = j
		}
	}
	return toks
}

// decodeString decodes a literal string to its bytes, or a hex string to
// its hex digits.
func decodeString(t *testing.T, tok string) string {
	if tok[0] == '<' {
		return tok[1 : len(tok)-1]
	}
	var b []byte
	for i := 1; i < len(tok)-1; i++ {
		c := tok[i]
		if c != '\\' {
			b = append(b, c)
			continue
		}
		i++
		if tok[i] >= '0' && tok[i] <= '7' {
			v, err := strconv.ParseUint(tok[i:i+3], 8, 8)
			require.NoError(t, err, "bad escape in %s", tok)
			b = append(b, byte(v))
			i += 2
		} else {
			b = append(b, tok[i])
		}
	}
	return string(b)
}

// pageContents returns each page's content stream.
func pageContents(t *testing.T, d *Document) []string {
	t.Helper()
	p := parsePDF(t, render(t, d))
	ids := p.find("/Type /Page ")
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		out = append(out, string(p.data(t, refOf(t, p.objs[id].dict, "/Contents"))))
	}
	return out
}

func TestTextStateOutput(t *testing.T) {
	d := New()
	d.SetCompression(false)
	p := d.AddPage(100, 100)
	helv, cour := font.Standard("Helvetica"), font.Standard("Courier")
	p.DrawText(helv, 10, 10, 20, "a", 0, 0)
	p.DrawText(helv, 10, 30.25, 20, "b", 0, 0)   // same object, font and line: Td only
	p.SetFillColor(1, 0, 0)                      // allowed inside the text object
	p.DrawText(helv, 12, 10, 35.5, "c", 0, 0)    // new size
	p.FillRect(0, 0, 1, 1)                       // closes the text object
	p.DrawText(helv, 12, 10, 50, "d", 0.5, 0)    // font persists across ET
	p.Save()                                     // closes it again
	p.DrawText(cour, 12, 10, 60, "e", 0.5, 0)    // font changes inside q
	p.Restore()                                  // Q restores Helvetica 12
	p.DrawText(helv, 12, 10, 70, "f(", 0.5, 0)   // so no Tf here
	p.DrawText(cour, 12, 10.0004, 80, "g", 0, 0) // rounding: Td from the rounded position
	want := `1 0 0 -1 0 100 cm
BT /F1 10 Tf 1 0 0 -1 10 20 Tm (a) Tj
20.25 0 Td (b) Tj
1 0 0 rg
/F1 12 Tf -20.25 -15.5 Td (c) Tj
ET
0 0 1 1 re f
BT 0.5 Tc 1 0 0 -1 10 50 Tm (d) Tj
ET
q
BT /F2 12 Tf 1 0 0 -1 10 60 Tm (e) Tj
ET
Q
BT 1 0 0 -1 10 70 Tm (f\() Tj
/F2 12 Tf 0 Tc 0 -10 Td (g) Tj
ET
`
	assert.Equal(t, want, pageContents(t, d)[0], "content")
}

// kernFixture loads the synthetic CFF font with GPOS kerning generated by
// the font package's tests (glyphs for A-D only; see kernFixture there).
func kernFixture(t *testing.T) *font.Face {
	t.Helper()
	c := font.NewEmptyCollection()
	require.NoError(t, c.AddFile(filepath.Join("..", "font", "testdata", "synth-kern.otf")))
	f := c.Match([]string{"Synth Kern"}, 400, false)
	require.False(t, f.IsStandard(), "synth-kern.otf did not load with kerning")
	require.InDelta(t, -50, f.Kern(f.GlyphID('A'), f.GlyphID('B')), 1e-9, "synth-kern.otf did not load with kerning")
	return f
}

// measure returns the advance of s as layout measures it.
func measure(f *font.Face, size float64, s string, tc, tw float64, kern bool) float64 {
	w, prev := 0.0, -1
	for _, r := range s {
		w += f.Advance(r)*size/1000 + tc
		if r == ' ' {
			w += tw
		}
		g := f.GlyphID(r)
		if kern && prev >= 0 && !f.IsStandard() {
			w += f.Kern(uint16(prev), g) * size / 1000
		}
		prev = int(g)
	}
	return w
}

// TestTextStateRandom draws random sequences of text, color, path and q/Q
// operations and checks, with an interpreter that enforces where operators
// may appear, that every run of text is shown in the font, size, spacing,
// color and position it was drawn with, and that its advance is what was
// measured, with word spacing, letter spacing and kerning. Tagged documents
// add marked content, which the interpreter checks for nesting.
func TestTextStateRandom(t *testing.T) {
	kerned := kernFixture(t)
	fonts := []*font.Face{font.Standard("Helvetica"), font.Standard("Courier"), font.Standard("Times-Bold"), kerned}
	colors := [][3]float64{{0, 0, 0}, {1, 0, 0}, {0.2, 0.2, 0.2}, {0, 0.5, 1}}
	colorString := func(c [3]float64) string {
		if c[0] == c[1] && c[1] == c[2] {
			return num(c[0]) + " g"
		}
		return nums(c[0], c[1], c[2]) + " rg"
	}
	for seed := uint64(1); seed <= 20; seed++ {
		r := rand.New(rand.NewPCG(seed, 7))
		d := New()
		d.SetCompression(seed%2 == 0)
		tagged := seed%4 >= 2
		require.NoError(t, d.SetTagged(tagged))
		elems := []*StructElem{d.AddStructElem(nil, "P"), d.AddStructElem(nil, "H1"), d.AddStructElem(nil, "")}
		var want []shownText
		var fill string
		var fillStack []string
		var marked []int // q depth of each open marked-content sequence
		depth, lastY := 0, 0.0
		for pg := range 3 {
			p := d.AddPage(595, 842)
			fill = "0 g" // every page starts in the initial graphics state
			for i := range 300 {
				if tagged && r.IntN(4) == 0 {
					switch k := r.IntN(3); {
					case k == 0 && len(marked) == 0: // no MCID inside other marked content
						p.BeginTagged(elems[r.IntN(len(elems))], []string{"", "ab(c)"}[r.IntN(2)])
						marked = append(marked, depth)
					case k == 1:
						p.BeginArtifact([]ArtifactKind{ArtifactPlain, ArtifactHeader}[r.IntN(2)])
						marked = append(marked, depth)
					case len(marked) > 0 && marked[len(marked)-1] == depth:
						p.EndMarked()
						marked = marked[:len(marked)-1]
					}
					continue
				}
				switch n := r.IntN(20); {
				case n < 10:
					f := fonts[r.IntN(len(fonts))]
					size := []float64{9, 10, 12.5}[r.IntN(3)]
					x, y := r.Float64()*500, r.Float64()*800
					if r.IntN(3) == 0 {
						y = lastY // same baseline: a horizontal Td
					}
					lastY = y
					tc, tw := []float64{0, 0.5}[r.IntN(2)], []float64{0, 1.25}[r.IntN(2)]
					s := fmt.Sprintf("t%d (%d)", i, pg)
					kern := false
					if f == kerned {
						rs := make([]byte, 1+r.IntN(12))
						for i := range rs {
							rs[i] = "ABCD  x"[r.IntN(7)]
						}
						s, kern = string(rs), r.IntN(2) == 0
					}
					p.DrawTextWith(f, size, x, y, s, TextOptions{CharSpacing: tc, WordSpacing: tw, Kern: kern})
					w := shownText{"/" + d.fonts.get(f).name, size, tc, tw, fill, round3(x), round3(y), s, measure(f, size, s, tc, tw, kern)}
					if !f.IsStandard() {
						// glyph ids; Tw does not apply to them
						w.tw, w.text = 0, ""
						for _, r := range s {
							w.text += fmt.Sprintf("%04X", f.GlyphID(r))
						}
					}
					want = append(want, w)
				case n < 13:
					c := colors[r.IntN(len(colors))]
					p.SetFillColor(c[0], c[1], c[2])
					fill = colorString(c)
				case n < 14:
					c := colors[r.IntN(len(colors))]
					p.SetStrokeColor(c[0], c[1], c[2])
				case n < 15:
					p.SetLineWidth(float64(r.IntN(3)))
				case n < 16:
					p.FillRect(r.Float64()*500, r.Float64()*800, 10, 10)
				case n < 17:
					p.Save()
					fillStack = append(fillStack, fill)
					depth++
				case n < 18:
					if depth > 0 && (len(marked) == 0 || marked[len(marked)-1] < depth) {
						p.Restore()
						fill, fillStack = fillStack[len(fillStack)-1], fillStack[:len(fillStack)-1]
						depth--
					}
				case n < 19:
					p.Translate(r.Float64()*10, r.Float64()*10)
				default:
					p.SetOpacity(1, 0.5+r.Float64()/2)
				}
			}
			// write() closes the page with Q for every open q; marked content
			// is closed here, so that it does not straddle them.
			for depth > 0 || len(marked) > 0 {
				if n := len(marked); n > 0 && marked[n-1] == depth {
					p.EndMarked()
					marked = marked[:n-1]
					continue
				}
				if len(marked) == 0 {
					depth = 0
					fillStack = fillStack[:0]
					break
				}
				p.Restore()
				fillStack = fillStack[:len(fillStack)-1] // the fill is not read again
				depth--
			}
		}
		got := make([]shownText, 0, len(want))
		faces := map[string]*font.Face{}
		for _, f := range fonts {
			if fr := d.fonts.get(f); fr != nil {
				faces["/"+fr.name] = f
			}
		}
		bdc := 0
		for _, c := range pageContents(t, d) {
			got = append(got, interpretText(t, c, faces)...)
			bdc += strings.Count(c, "BDC\n")
		}
		require.Equal(t, tagged, bdc > 0, "seed %d: %d BDC operators", seed, bdc)
		require.Len(t, got, len(want), "seed %d: text runs shown", seed)
		for i := range got {
			g, w := got[i], want[i]
			g.x, g.y = round3(g.x), round3(g.y)
			if faces[g.font] != nil && !faces[g.font].IsStandard() {
				g.tw = 0
			}
			// TJ adjustments are written with three decimals.
			require.InDelta(t, w.adv, g.adv, 1e-4, "seed %d run %d: advance", seed, i)
			g.adv = w.adv
			require.Equal(t, w, g, "seed %d run %d", seed, i)
		}
	}
}

// TestFixedAdvances checks that with Fixed each glyph advances by its width
// truncated to 1/64 of a unit, as Qt draws text: the remainder is a TJ
// adjustment after the glyph.
func TestFixedAdvances(t *testing.T) {
	f := kernFixture(t)
	const size = 13.0
	g := f.GlyphID('A')
	a := f.GlyphAdvance(g)
	adj := a - font.FixedAdvance(a, size)*1000/size
	require.Greater(t, adj, 0.001, "A's advance at 13 is a whole number of 1/64")
	want := fmt.Sprintf("<%04X> %s <%04X>", g, strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.3f", adj), "0"), "."), g)
	for _, fixed := range []bool{false, true} {
		d := New()
		d.AddPage(200, 100).DrawTextWith(f, size, 10, 20, "AA", TextOptions{Fixed: fixed})
		got := pageContents(t, d)[0]
		assert.Equal(t, fixed, strings.Contains(got, want), "fixed=%v: %s in %q", fixed, want, got)
	}
}
