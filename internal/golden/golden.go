// Package golden supports the layout regression tests: a text dump of a
// display list that is stable across machines, and a comparison against
// files under testdata/golden that the calling test's -update flag
// regenerates.
//
// It is used by tests only.
package golden

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/layout"
	"github.com/PaddleHQ/go-html2pdf/internal/pdf"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Root returns the module root, found by walking up from the working
// directory to go.mod.
func Root(t testing.TB) string {
	t.Helper()
	dir, err := os.Getwd()
	require.NoError(t, err)
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		require.NotEqual(t, dir, parent, "go.mod not found above the working directory")
		dir = parent
	}
}

// Fixture reads testdata/<rel> under the module root, with CRLF line ends
// turned into LF so a Windows checkout gives the same text.
func Fixture(t testing.TB, rel string) string {
	t.Helper()
	//nolint:gosec // G304: rel names a test fixture chosen by the calling test, not user input
	b, err := os.ReadFile(filepath.Join(Root(t), "testdata", filepath.FromSlash(rel)))
	require.NoError(t, err)
	return strings.ReplaceAll(string(b), "\r\n", "\n")
}

// Compare checks got against testdata/golden/<name>.txt. With update (the
// calling test's -update flag) or UPDATE_GOLDEN=1 the file is rewritten
// instead.
func Compare(t testing.TB, name, got string, update bool) {
	t.Helper()
	path := filepath.Join(Root(t), "testdata", "golden", filepath.FromSlash(name)+".txt")
	if update || os.Getenv("UPDATE_GOLDEN") == "1" {
		write(t, path, got)
		return
	}
	//nolint:gosec // G304: path is a golden file under testdata chosen by the calling test, not user input
	b, err := os.ReadFile(path)
	require.NoError(t, err, "run the tests with -update to create it (go test . ./internal/layout -run Golden -update)")
	want := strings.ReplaceAll(string(b), "\r\n", "\n")
	assert.Equal(t, want, got, "%s differs from the golden file; if the change is intended, run\n"+
		"  go test . ./internal/layout -run Golden -update", path)
}

// write replaces the golden file at path with got.
func write(t testing.TB, path, got string) {
	t.Helper()
	//nolint:gosec // G301: golden files are committed to the repository and must stay world-readable like the rest of testdata
	require.NoError(t, os.MkdirAll(filepath.Dir(path), 0o755))
	//nolint:gosec // G306: golden files are committed to the repository and must stay world-readable like the rest of testdata
	require.NoError(t, os.WriteFile(path, []byte(got), 0o644))
}

// Num formats v rounded to 0.01 without a negative zero, identically on
// every architecture. It is coarser than pdf's number formatting on purpose,
// so that a dump does not churn on sub-0.01 px layout noise.
func Num(v float64) string {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return strconv.FormatFloat(v, 'g', -1, 64)
	}
	r := math.Round(v*100) / 100
	if r == 0 {
		return "0"
	}
	return strconv.FormatFloat(r, 'f', -1, 64)
}

// Hex formats a color as #rrggbb, or #rrggbbaa when it is translucent.
func Hex(c layout.Color) string {
	b := func(v float64) int { return int(math.Round(min(max(v, 0), 1) * 255)) }
	s := fmt.Sprintf("#%02x%02x%02x", b(c.R), b(c.G), b(c.B))
	if a := b(c.A); a != 255 {
		s += fmt.Sprintf("%02x", a)
	}
	return s
}

var kindNames = map[layout.ItemKind]string{
	layout.IRect: "rect", layout.IText: "text", layout.IImage: "image", layout.ILink: "link",
	layout.IAnchor: "anchor", layout.IHeading: "heading", layout.IEllipse: "ellipse",
	layout.ICheck: "check", layout.IField: "field", layout.IClipPush: "clip", layout.IClipPop: "endclip",
}

// Item returns one line describing a display list entry. Fonts are named by
// their PostScript name so that the dump does not depend on a font file.
func Item(it layout.Item) string {
	var b strings.Builder
	b.WriteString(kindNames[it.Kind])
	if it.Kind == layout.IClipPop {
		return b.String()
	}
	num(&b, "x", it.X)
	num(&b, "y", it.Y)
	num(&b, "w", it.W)
	num(&b, "h", it.H)
	writeKind(&b, &it)
	if it.Deco != nil {
		writeDeco(&b, it.Deco)
	}
	if it.Tag != 0 { // tagged layouts only
		fmt.Fprintf(&b, " tag=%d", it.Tag)
		if it.RTL {
			b.WriteString(" rtl")
		}
	}
	return b.String()
}

// num appends " k=v" with v formatted by Num.
func num(b *strings.Builder, k string, v float64) {
	b.WriteString(" " + k + "=" + Num(v))
}

// writeKind appends the attributes specific to the kind of item.
func writeKind(b *strings.Builder, it *layout.Item) {
	switch it.Kind {
	case layout.IText:
		writeText(b, it)
	case layout.IRect, layout.IEllipse:
		writeShape(b, it)
	case layout.ILink:
		b.WriteString(" url=" + strconv.Quote(it.URL))
	case layout.IAnchor:
		b.WriteString(" anchor=" + strconv.Quote(it.Anchor))
	case layout.IHeading:
		fmt.Fprintf(b, " level=%d %s", it.Heading, strconv.Quote(it.Text))
	case layout.IImage:
		b.WriteString(" src=" + strconv.Quote(short(it.Src)))
	case layout.ICheck:
		fmt.Fprintf(b, " radio=%v on=%v", it.Radio, it.On)
	case layout.IField:
		writeField(b, it)
	default:
		// INone and the clip items have no attributes beyond the position.
	}
}

// writeField appends the attributes of a form field.
func writeField(b *strings.Builder, it *layout.Item) {
	fmt.Fprintf(b, " field=%v name=%s on=%v", it.Field, strconv.Quote(it.Name), it.On)
	if it.Text != "" {
		b.WriteString(" " + strconv.Quote(it.Text))
	}
}

// writeShape appends the attributes of a rectangle or ellipse.
func writeShape(b *strings.Builder, it *layout.Item) {
	if it.Color.A > 0 {
		b.WriteString(" color=" + Hex(it.Color))
	}
	if it.Kind == layout.IEllipse {
		fmt.Fprintf(b, " ring=%v", it.Ring)
	}
}

// writeText appends the attributes of a text item.
func writeText(b *strings.Builder, it *layout.Item) {
	num(b, "base", it.Base)
	num(b, "size", it.Size)
	b.WriteString(" color=" + Hex(it.Color))
	if it.Face != nil {
		b.WriteString(" font=" + it.Face.PostScriptName())
	}
	if it.LetterSp != 0 {
		num(b, "ls", it.LetterSp)
	}
	if it.WordSp != 0 {
		num(b, "ws", it.WordSp)
	}
	b.WriteString(" " + strconv.Quote(it.Text))
}

// writeDeco appends the borders, radii, alpha and background image of d.
func writeDeco(b *strings.Builder, d *layout.Deco) {
	var parts []string
	for i, side := range [4]string{"t", "r", "b", "l"} {
		if d.BW[i] > 0 {
			parts = append(parts, fmt.Sprintf("%s:%s %s %s", side, Num(d.BW[i]), d.BS[i], Hex(d.BC[i])))
		}
	}
	if len(parts) > 0 {
		b.WriteString(" border[" + strings.Join(parts, " ") + "]")
	}
	if d.Radius != [4][2]float64{} {
		fmt.Fprintf(b, " radius[%s %s %s %s]", corner(d.Radius[0]), corner(d.Radius[1]), corner(d.Radius[2]), corner(d.Radius[3]))
	}
	if d.Alpha != 0 && d.Alpha != 1 {
		b.WriteString(" alpha=" + Num(d.Alpha))
	}
	if d.Img != "" {
		fmt.Fprintf(b, " bgimage=%q repeat=%s pos=%q size=%q", short(d.Img), d.Repeat, d.Pos, d.Size)
	}
}

// Tags renders the logical structure of a tagged layout, one Tag a line.
func Tags(tags []layout.Tag) string {
	var b strings.Builder
	for i := 1; i < len(tags); i++ {
		t := tags[i]
		typ := string(t.Type)
		if t.Type == pdf.StructGroup {
			typ = "(group)"
		}
		fmt.Fprintf(&b, "# tag %d parent=%d %s", i, t.Parent, typ)
		if t.Alt != "" {
			fmt.Fprintf(&b, " alt=%q", t.Alt)
		}
		if t.Lang != "" {
			fmt.Fprintf(&b, " lang=%q", t.Lang)
		}
		if t.Scope != pdf.ScopeNone {
			b.WriteString(" scope=" + scopeNames[t.Scope])
		}
		if t.RowSpan > 1 || t.ColSpan > 1 {
			fmt.Fprintf(&b, " span=%dx%d", t.RowSpan, t.ColSpan)
		}
		b.WriteByte('\n')
	}
	return b.String()
}

var scopeNames = [...]string{pdf.ScopeRow: "Row", pdf.ScopeColumn: "Column", pdf.ScopeBoth: "Both"}

func short(u string) string {
	if len(u) > 40 {
		return u[:32] + "...(" + strconv.Itoa(len(u)) + " bytes)"
	}
	return u
}

// Page is one page of a dump.
type Page struct {
	Index int
	Items []layout.Item
}

// Paginate distributes a layout result over pages of pageH px with
// layout.Pager, as the converter does. With pageH 0 everything is on one page.
func Paginate(res *layout.Result, pageH float64) []Page {
	pager := layout.NewPager(int(layout.PageCount(res.Height, pageH)), pageH)
	for i := range res.Items {
		pager.Place(res.Items[i])
	}
	pager.Close()
	pages := make([]Page, len(pager.Pages))
	for i := range pages {
		pages[i] = Page{Index: i + 1, Items: pager.Pages[i]}
	}
	return pages
}

// Dump renders pages of display list items as text.
func Dump(header string, pages []Page) string {
	var b strings.Builder
	b.WriteString(header)
	for _, p := range pages {
		fmt.Fprintf(&b, "page %d\n", p.Index)
		for i := range p.Items {
			b.WriteString("  " + Item(p.Items[i]) + "\n")
		}
	}
	return b.String()
}

// corner formats a corner's radii as one number when they are equal, so
// circular corners keep their shorter form.
func corner(r [2]float64) string {
	if r[0] == r[1] {
		return Num(r[0])
	}
	return Num(r[0]) + "/" + Num(r[1])
}
