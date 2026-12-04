package pdf

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/bidi"
	"github.com/PaddleHQ/go-html2pdf/internal/font"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"golang.org/x/text/unicode/norm"
)

func TestToUnicodeShapedArabic(t *testing.T) {
	// Glyphs drawn for the presentation forms bidi.Shape substitutes copy as
	// the base letters; the lam-alef ligature keeps its code point.
	f := &fontRes{used: map[uint16]rune{1: 0xFE91, 2: 0xFEFB, 3: 0x0628, 4: 'A', 5: 0x1F600}}
	cmap := string(f.toUnicode([]int{1, 2, 3, 4, 5}))
	for _, want := range []string{"<0001> <0628>\n", "<0002> <FEFB>\n", "<0003> <0628>\n", "<0004> <0041>\n", "<0005> <D83DDE00>\n"} {
		assert.Contains(t, cmap, want)
	}
}

// TestShapedArabicExtraction draws "لا سلام" as the layout does (shaped, then
// in visual order) and checks that poppler and PDFKit extract lam before
// alef. With a two-letter ToUnicode entry poppler reversed the ligature along
// with the RTL run and gave "ال سالم".
func TestShapedArabicExtraction(t *testing.T) {
	const text = "لا سلام"
	f := font.NewCollection().Match([]string{"Arial Unicode MS"}, 400, false)
	if !strings.EqualFold(f.Family(), "Arial Unicode MS") {
		t.Skip("Arial Unicode MS not installed")
	}
	shaped, _ := bidi.Shape([]rune(text), f.Has)
	levels, _ := bidi.Levels(shaped, bidi.RTL)
	visual := make([]rune, len(shaped))
	for i, j := range bidi.VisualOrder(levels) {
		visual[i] = shaped[j]
	}
	d := New()
	d.AddPage(300, 100).DrawText(f, 24, 20, 50, string(visual), 0, 0)
	path := filepath.Join(t.TempDir(), "arabic.pdf")
	require.NoError(t, os.WriteFile(path, render(t, d), 0o644))
	ran := false
	if pdftotext, err := exec.LookPath("pdftotext"); err == nil {
		out, err := exec.CommandContext(t.Context(), pdftotext, path, "-").Output()
		require.NoError(t, err)
		assert.Equal(t, text, extracted(out), "pdftotext")
		ran = true
	}
	if osascript, err := exec.LookPath("osascript"); err == nil {
		const script = `ObjC.import('PDFKit');
function run(argv) {
  var doc = $.PDFDocument.alloc.initWithURL($.NSURL.fileURLWithPath(argv[0]));
  return doc.isNil() ? "FAILED TO OPEN" : ObjC.unwrap(doc.pageAtIndex(0).string);
}`
		out, err := exec.CommandContext(t.Context(), osascript, "-l", "JavaScript", "-e", script, path).Output()
		if err == nil {
			assert.Equal(t, text, extracted(out), "PDFKit")
			ran = true
		}
	}
	if !ran {
		t.Skip("neither pdftotext nor PDFKit available")
	}
}

// extracted normalizes extracted text for comparison, dropping the
// directional embedding marks pdftotext wraps RTL lines in.
func extracted(out []byte) string {
	s := strings.Map(func(r rune) rune {
		if r >= 0x202A && r <= 0x202E {
			return -1
		}
		return r
	}, string(out))
	return strings.TrimSpace(norm.NFKC.String(s))
}
