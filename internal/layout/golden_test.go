package layout_test

import (
	"encoding/base64"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/css"
	"github.com/PaddleHQ/go-html2pdf/internal/dom"
	"github.com/PaddleHQ/go-html2pdf/internal/font"
	"github.com/PaddleHQ/go-html2pdf/internal/golden"
	"github.com/PaddleHQ/go-html2pdf/internal/layout"
	"github.com/PaddleHQ/go-html2pdf/internal/pdf"

	"github.com/stretchr/testify/require"
)

// Each testdata/layout/<case>.html is laid out with the built-in standard
// font metrics only (no system fonts, so the result is the same on every
// machine) and the display list is compared with testdata/golden/<case>.txt.
// A fixture may begin with a comment configuring the run:
//
//	<!-- golden: width=700 page=900 forms -->
//
// width is the viewport width in px (default 700), page the page height in
// px (default 0: one unpaginated page), forms enables form controls and
// tagged the logical structure for tagged PDF (dumped before the pages).
//
// After an intended layout change, regenerate the files with
//
//	go test . ./internal/layout -run Golden -update
//
// and review the diff of testdata/golden.
var goldenCfgRE = regexp.MustCompile(`^\s*<!--\s*golden:([^>]*)-->`)

var update = flag.Bool("update", false, "rewrite the golden files under testdata/golden (also enabled by UPDATE_GOLDEN=1)")

func TestGoldenLayout(t *testing.T) {
	root := golden.Root(t)
	files, err := filepath.Glob(filepath.Join(root, "testdata", "layout", "*.html"))
	require.NoError(t, err)
	require.NotEmpty(t, files, "no layout fixtures found")
	sort.Strings(files)
	for _, file := range files {
		name := strings.TrimSuffix(filepath.Base(file), ".html")
		t.Run(name, func(t *testing.T) {
			b, err := os.ReadFile(file)
			require.NoError(t, err)
			src := strings.ReplaceAll(string(b), "\r\n", "\n")
			width, pageH, forms, tagged := 700.0, 0.0, false, false
			if m := goldenCfgRE.FindStringSubmatch(src); m != nil {
				for f := range strings.FieldsSeq(m[1]) {
					k, v, _ := strings.Cut(f, "=")
					switch k {
					case "width":
						width, err = strconv.ParseFloat(v, 64)
						require.NoErrorf(t, err, "golden option %q", f)
					case "page":
						pageH, err = strconv.ParseFloat(v, 64)
						require.NoErrorf(t, err, "golden option %q", f)
					case "forms":
						forms = true
					case "tagged":
						tagged = true
					default:
						require.Failf(t, "unknown golden option", "option %q", f)
					}
				}
			}
			res := goldenLayout(src, width, pageH, forms, tagged)
			header := fmt.Sprintf("# %s: width=%s page=%s height=%s overflow=%s background=%s\n",
				name, golden.Num(width), golden.Num(pageH), golden.Num(res.Height), golden.Num(res.Overflow), golden.Hex(res.Background))
			header += golden.Tags(res.Tags)
			golden.Compare(t, name, golden.Dump(header, golden.Paginate(res, pageH)), *update)
		})
	}
}

// goldenLayout lays out src like the converter does for one document,
// restricted to the standard fonts and data: URL images.
func goldenLayout(src string, width, pageH float64, forms, tagged bool) *layout.Result {
	doc := dom.Parse(src)
	cas := css.NewCascade()
	cas.Add(css.DefaultUA(), css.OriginUA)
	doc.Walk(func(n *dom.Node) bool {
		if n.Type == dom.ElementNode && n.Tag == "style" {
			cas.Add(css.Parse(n.Text(), css.Options{Media: "screen", ViewportWidth: width}), css.OriginAuthor)
			return false
		}
		return true
	})
	return layout.Layout(doc, layout.Config{
		Width: width, PageHeight: pageH, ViewportHeight: pageH,
		Fonts: font.NewEmptyCollection(), Cascade: cas, Forms: forms, Tagged: tagged,
		ResolveURL: func(u string) string { return u },
		ImageSize: func(u string) (int, int, bool) {
			_, data, ok := strings.Cut(u, ";base64,")
			if !strings.HasPrefix(u, "data:image/") || !ok {
				return 0, 0, false
			}
			raw, err := base64.StdEncoding.DecodeString(data)
			if err != nil {
				return 0, 0, false
			}
			w, h, err := pdf.ImageSize(raw)
			return w, h, err == nil
		},
	})
}
