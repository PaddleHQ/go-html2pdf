// Package golden supports the layout regression tests: a text dump of a
// display list that is stable across machines, and a comparison against
// files under testdata/golden that can be regenerated with -update.
//
// It is used by tests only.
package golden

import (
	"flag"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/layout"
)

var update = flag.Bool("update", false, "rewrite the golden files under testdata/golden (also enabled by UPDATE_GOLDEN=1)")

// Root returns the module root, found by walking up from the working
// directory to go.mod.
func Root(t testing.TB) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found above the working directory")
		}
		dir = parent
	}
}

// Fixture reads testdata/<rel> under the module root.
func Fixture(t testing.TB, rel string) string {
	t.Helper()
	//nolint:gosec // G304: rel names a test fixture chosen by the calling test, not user input
	b, err := os.ReadFile(filepath.Join(Root(t), "testdata", filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(string(b), "\r\n", "\n")
}

// Compare checks got against testdata/golden/<name>.txt. With -update (or
// UPDATE_GOLDEN=1) the file is rewritten instead. A mismatch is reported as
// a unified-style diff of the differing lines.
func Compare(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join(Root(t), "testdata", "golden", filepath.FromSlash(name)+".txt")
	if *update || os.Getenv("UPDATE_GOLDEN") == "1" {
		write(t, path, got)
		return
	}
	//nolint:gosec // G304: path is a golden file under testdata chosen by the calling test, not user input
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v\nrun the tests with -update to create it (go test . ./internal/layout -run Golden -update)", err)
	}
	want := strings.ReplaceAll(string(b), "\r\n", "\n")
	if want == got {
		return
	}
	t.Errorf("%s differs from the golden file (-want +got); if the change is intended, run\n"+
		"  go test . ./internal/layout -run Golden -update\n%s", path, Diff(want, got))
}

// write replaces the golden file at path with got.
func write(t testing.TB, path, got string) {
	t.Helper()
	//nolint:gosec // G301: golden files are committed to the repository and must stay world-readable like the rest of testdata
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	//nolint:gosec // G306: golden files are committed to the repository and must stay world-readable like the rest of testdata
	if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
		t.Fatal(err)
	}
}

type op struct {
	tag  byte
	text string
}

// Diff returns a unified-style diff of two texts with three lines of context.
func Diff(want, got string) string {
	a, b := strings.Split(want, "\n"), strings.Split(got, "\n")
	pre := 0
	for pre < len(a) && pre < len(b) && a[pre] == b[pre] {
		pre++
	}
	suf := 0
	for suf < len(a)-pre && suf < len(b)-pre && a[len(a)-1-suf] == b[len(b)-1-suf] {
		suf++
	}
	ops := make([]op, 0, len(a)+len(b))
	for _, l := range a[:pre] {
		ops = append(ops, op{' ', l})
	}
	ops = append(ops, diffMiddle(a[pre:len(a)-suf], b[pre:len(b)-suf])...)
	for _, l := range a[len(a)-suf:] {
		ops = append(ops, op{' ', l})
	}
	return hunks(ops)
}

// diffMiddle diffs the lines between the common prefix and suffix. Very large
// differences are reported as a plain replacement rather than diffed.
func diffMiddle(ma, mb []string) []op {
	if len(ma)*len(mb) <= 4_000_000 {
		return lcsDiff(ma, mb)
	}
	ops := make([]op, 0, len(ma)+len(mb))
	for _, l := range ma {
		ops = append(ops, op{'-', l})
	}
	for _, l := range mb {
		ops = append(ops, op{'+', l})
	}
	return ops
}

// lcsDiff diffs two line lists through their longest common subsequence.
func lcsDiff(a, b []string) []op {
	lcs := lcsTable(a, b)
	var ops []op
	i, j := 0, 0
	for i < len(a) || j < len(b) {
		switch {
		case i < len(a) && j < len(b) && a[i] == b[j]:
			ops = append(ops, op{' ', a[i]})
			i++
			j++
		case i < len(a) && (j == len(b) || lcs[i+1][j] >= lcs[i][j+1]):
			ops = append(ops, op{'-', a[i]})
			i++
		default:
			ops = append(ops, op{'+', b[j]})
			j++
		}
	}
	return ops
}

// lcsTable returns the lengths of the longest common subsequences of the
// suffixes a[i:] and b[j:].
func lcsTable(a, b []string) [][]int32 {
	lcs := make([][]int32, len(a)+1)
	for i := range lcs {
		lcs[i] = make([]int32, len(b)+1)
	}
	for i, v := range slices.Backward(a) {
		for j := len(b) - 1; j >= 0; j-- {
			if v == b[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	return lcs
}

// hunkContext is the number of unchanged lines shown around a change.
const hunkContext = 3

// hunks prints the changed operations with context, at most eight hunks.
func hunks(ops []op) string {
	var out strings.Builder
	n, shown := len(ops), 0
	la, lb := 1, 1 // 1-based line numbers of ops[i] in want and got
	for i := 0; i < n; {
		if ops[i].tag == ' ' {
			la++
			lb++
			i++
			continue
		}
		start := i
		for start > 0 && ops[start-1].tag == ' ' && i-start < hunkContext {
			start--
		}
		stop := min(hunkEnd(ops, i)+hunkContext, n)
		fmt.Fprintf(&out, "@@ want line %d, got line %d @@\n", la-(i-start), lb-(i-start))
		for k := start; k < stop; k++ {
			out.WriteByte(ops[k].tag)
			out.WriteString(ops[k].text)
			out.WriteByte('\n')
		}
		da, db := countLines(ops[i:stop])
		la += da
		lb += db
		i = stop
		shown++
		if shown == 8 && i < n {
			out.WriteString("... further differences omitted\n")
			break
		}
	}
	return out.String()
}

// hunkEnd extends a hunk that starts with a change at ops[i] over changes
// separated by short unchanged runs, and returns the end of its last change.
func hunkEnd(ops []op, i int) int {
	n := len(ops)
	end := i
	for end < n {
		if ops[end].tag != ' ' {
			end++
			continue
		}
		k := end
		for k < n && ops[k].tag == ' ' && k-end < 2*hunkContext+1 {
			k++
		}
		if k < n && ops[k].tag != ' ' {
			end = k
			continue
		}
		break
	}
	return end
}

// countLines returns how many lines ops span in the wanted and in the
// actual text.
func countLines(ops []op) (want, got int) {
	for _, o := range ops {
		switch o.tag {
		case ' ':
			want++
			got++
		case '-':
			want++
		case '+':
			got++
		}
	}
	return want, got
}

// Num formats v rounded to 0.01 without a negative zero, identically on
// every architecture.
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
	b := func(v float64) int { return int(math.Round(math.Max(0, math.Min(1, v)) * 255)) }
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
	case layout.ILink, layout.IAnchor:
		b.WriteString(" url=" + strconv.Quote(it.URL))
	case layout.IHeading:
		fmt.Fprintf(b, " level=%d %s", it.Level, strconv.Quote(it.Text))
	case layout.IImage:
		b.WriteString(" src=" + strconv.Quote(short(it.URL)))
	default:
		// INone and the clip items have no attributes beyond the position.
	}
}

// writeShape appends the attributes of a rectangle or ellipse.
func writeShape(b *strings.Builder, it *layout.Item) {
	if it.Color.A > 0 {
		b.WriteString(" color=" + Hex(it.Color))
	}
	if it.Kind == layout.IEllipse {
		fmt.Fprintf(b, " level=%d", it.Level)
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

// Paginate distributes a layout result over pages of pageH px, the way the
// converter does. With pageH 0 everything is on one page.
func Paginate(res *layout.Result, pageH float64) []Page {
	n := 1
	if pageH > 0 {
		n = max(1, int(math.Ceil((res.Height-0.5)/pageH)))
	}
	pages := make([]Page, n)
	for i := range pages {
		pages[i].Index = i + 1
	}
	pager := layout.NewPager(n)
	pageOf := func(y float64) int {
		if pageH <= 0 {
			return 0
		}
		return min(max(int(math.Floor((y+0.01)/pageH)), 0), n-1)
	}
	for i := range res.Items {
		it := res.Items[i]
		if !pager.Clip(it) {
			place(pager, it, pageOf)
		}
	}
	pager.Close()
	for i := range pages {
		pages[i].Items = pager.Pages[i]
	}
	return pages
}

// place adds an item to the page or pages it falls on.
func place(pager *layout.Pager, it layout.Item, pageOf func(y float64) int) {
	switch it.Kind {
	case layout.INone:
	case layout.IAnchor, layout.IHeading:
		pager.Add(pageOf(it.Y), it)
	case layout.IText:
		pager.Add(pageOf(it.Base-0.02), it)
	default:
		p0, p1 := pageOf(it.Y), pageOf(it.Y+math.Max(it.H, 0.02)-0.02)
		for p := p0; p <= p1; p++ {
			pager.Add(p, it)
		}
	}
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
