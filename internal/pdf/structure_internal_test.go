package pdf

import (
	"bytes"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/font"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestStructureTree builds a small tagged document by hand and checks the
// structure tree, the ParentTree and the marked content written for it.
func TestStructureTree(t *testing.T) {
	helv := font.Standard("Helvetica")
	d := New()
	d.SetCompression(false)
	require.NoError(t, d.SetTagged(true))
	h1 := d.AddStructElem(nil, "H1")
	para := d.AddStructElem(nil, "P")
	before := d.AddStructElem(para, "") // content before the link
	link := d.AddStructElem(para, "Link")
	after := d.AddStructElem(para, "") // and after it
	span := d.AddStructElem(para, "Span")
	span.SetLang("fr")
	d.AddStructElem(nil, "Div") // no content: dropped
	d.AddStructElem(nil, "")    // an empty group: dropped
	tbl := d.AddStructElem(nil, "Table")
	tr := d.AddStructElem(tbl, "TR")
	th := d.AddStructElem(tr, "TH")
	th.SetTableAttrs(ScopeColumn, 1, 2)
	d.AddStructElem(tr, "TD") // empty, but kept: it is part of the table
	fig := d.AddStructElem(nil, "Figure")
	fig.SetAlt("A chart")
	form := d.AddStructElem(nil, "Form")

	p1 := d.AddPage(200, 200)
	text := func(p *Page, e *StructElem, s string, y float64) {
		p.BeginTagged(e, "")
		p.DrawText(helv, 10, 10, y, s, 0, 0)
		p.EndMarked()
	}
	text(p1, h1, "Heading", 20)      // MCID 0
	text(p1, after, "after", 40)     // MCID 1: painted before "before"
	p1.BeginArtifact(ArtifactHeader) // no MCID
	p1.DrawText(helv, 8, 10, 8, "running header", 0, 0)
	p1.EndMarked()
	text(p1, link, "link", 40) // MCID 2
	p1.SetAnnotTag(link, "Go to example")
	p1.LinkURI(30, 30, 20, 12, "https://example.com/")
	p1.LinkGoTo(30, 30, 20, 12, 99, 0) // out of range: dropped, and not in the tree
	p1.SetAnnotTag(nil, "")
	p1.LinkURI(0, 0, 5, 5, "https://untagged.example/")
	text(p1, before, "before", 40) // MCID 3
	p1.Save()
	p1.BeginTagged(fig, "") // MCID 4
	p1.Translate(10, 0)
	p1.TagBBox(fig, 10, 100, 50, 40)
	p1.FillRect(10, 100, 50, 40)
	p1.EndMarked()
	p1.Restore()
	text(p1, th, "head", 160)     // MCID 5
	p1.BeginTagged(span, "olleh") // MCID 6, with replacement text
	p1.DrawText(helv, 10, 10, 180, "hello", 0, 0)
	p1.EndMarked()
	p1.SetAnnotTag(form, "Your name")
	p1.TextField("name", "", 10, 185, 50, 10, 0, false)
	p1.SetAnnotTag(nil, "")
	p2 := d.AddPage(200, 200)
	text(p2, before, "continued", 20) // MCID 0 of page 2
	d.AddPage(200, 200)               // no content: no StructParents

	data := render(t, d)
	assert.True(t, bytes.HasPrefix(data, []byte("%PDF-1.7\n")), "tagged output is not PDF 1.7: %q", data[:9])
	p := parsePDF(t, data)
	_, cat := p.one(t, "/Type /Catalog")
	assert.Contains(t, cat.dict, "/MarkInfo << /Marked true >>", "catalog")
	rootID := refOf(t, cat.dict, "/StructTreeRoot")
	root := p.objs[rootID].dict
	assert.Contains(t, root, "/ParentTreeNextKey 4", "ParentTreeNextKey")
	pages := p.find("/Type /Page ")
	page := func(i int) string { return fmt.Sprintf("%d 0 R", pages[i]) }
	for i, want := range []string{"/Tabs /S /StructParents 0", "/Tabs /S /StructParents 1", "/Tabs /S >>"} {
		assert.Contains(t, p.objs[pages[i]].dict, want, "page %d", i+1)
	}
	elem := func(n int) string { return p.objs[n].dict }
	docID := refOf(t, root, "/K")
	doc := elem(docID)
	kids := regexp.MustCompile(`(\d+) 0 R`).FindAllStringSubmatch(suffixFrom(t, doc, "/K ["), -1)
	types := make([]string, 0, len(kids))
	ids := map[string]int{}
	for _, k := range kids {
		n, err := strconv.Atoi(k[1])
		require.NoError(t, err)
		s := regexp.MustCompile(`/S /(\w+)`).FindStringSubmatch(elem(n))[1]
		types = append(types, s)
		ids[s] = n
		assert.Contains(t, elem(n), fmt.Sprintf("/P %d 0 R", docID), "%s: wrong parent", s)
	}
	assert.Equal(t, "H1 P Table Figure Form", strings.Join(types, " "), "document kids")
	pDict := elem(ids["P"])
	// "before" (MCID 3 and its continuation on page 2), the link, "after"
	// (MCID 1) and the span, in structure order rather than paint order
	m := regexp.MustCompile(`/Pg (\d+) 0 R /K \[3 << /Type /MCR /Pg (\d+) 0 R /MCID 0 >> (\d+) 0 R 1 (\d+) 0 R\]`).FindStringSubmatch(pDict)
	require.Len(t, m, 5, "P: %s", pDict)
	require.Equal(t, fmt.Sprint(pages[0]), m[1], "P: %s", pDict)
	require.Equal(t, fmt.Sprint(pages[1]), m[2], "P: %s", pDict)
	linkID, err := strconv.Atoi(m[3])
	require.NoError(t, err)
	spanID, err := strconv.Atoi(m[4])
	require.NoError(t, err)
	spanDict := elem(spanID)
	assert.Contains(t, spanDict, "/S /Span", "Span")
	assert.Contains(t, spanDict, "/K [6]", "Span")
	assert.Contains(t, spanDict, "/Lang (fr)", "Span")
	annots := p.find("/Subtype /Link")
	var tagged []int
	for _, a := range annots {
		if strings.Contains(p.objs[a].dict, "/StructParent") {
			tagged = append(tagged, a)
		}
	}
	require.Len(t, annots, 2, "link annotations")
	require.Len(t, tagged, 1, "tagged link annotations")
	linkAnnot := p.objs[tagged[0]].dict
	assert.Contains(t, linkAnnot, "/F 4", "link annotation")
	assert.Contains(t, linkAnnot, "/StructParent 2 /Contents (Go to example)", "link annotation")
	wantLink := fmt.Sprintf("/S /Link /P %d 0 R /Pg %s /K [2 << /Type /OBJR /Obj %d 0 R /Pg %s >>]", ids["P"], page(0), tagged[0], page(0))
	assert.Contains(t, elem(linkID), wantLink, "Link")
	_, widget := p.one(t, "/Subtype /Widget")
	assert.Contains(t, widget.dict, "/StructParent 3 /TU (Your name)", "widget")
	assert.Contains(t, elem(ids["Form"]), "/K [<< /Type /OBJR /Obj ", "Form")
	assert.Contains(t, elem(ids["Figure"]), "/K [4] /A << /O /Layout /BBox [20 60 70 100] >> /Alt (A chart)", "Figure")
	trID := refOf(t, elem(ids["Table"]), "/K")
	row := elem(trID)
	cells := regexp.MustCompile(`(\d+) 0 R`).FindAllStringSubmatch(suffixFrom(t, row, "/K ["), -1)
	require.Len(t, cells, 2, "TR: %s", row)
	thID, err := strconv.Atoi(cells[0][1])
	require.NoError(t, err)
	tdID, err := strconv.Atoi(cells[1][1])
	require.NoError(t, err)
	thDict := elem(thID)
	assert.Contains(t, thDict, "/S /TH", "TH")
	assert.Contains(t, thDict, "/A << /O /Table /Scope /Column /ColSpan 2 >>", "TH")
	tdDict := elem(tdID)
	assert.Contains(t, tdDict, "/S /TD", "TD")
	assert.Contains(t, tdDict, "/K []", "TD")

	treeID := refOf(t, root, "/ParentTree")
	wantNums := fmt.Sprintf("<< /Nums [0 [%d 0 R %d 0 R %d 0 R %d 0 R %d 0 R %d 0 R %d 0 R] 1 [%d 0 R] 2 %d 0 R 3 %d 0 R] >>",
		ids["H1"], ids["P"], linkID, ids["P"], ids["Figure"], thID, spanID, ids["P"], linkID, ids["Form"])
	assert.Equal(t, wantNums, elem(treeID), "ParentTree")

	contents := make([]string, 0, len(pages))
	for _, id := range pages {
		contents = append(contents, string(p.data(t, refOf(t, p.objs[id].dict, "/Contents"))))
	}
	for i, c := range contents {
		interpretText(t, c, nil) // checks marked-content nesting and MCID order
		if i == 0 {
			for _, want := range []string{
				"/Artifact << /Type /Pagination /Subtype /Header >> BDC\nBT",
				"/Span << /MCID 6 /ActualText (olleh) >> BDC\n",
				"/Figure << /MCID 4 >> BDC\n1 0 0 1 10 0 cm\n10 100 50 40 re f\nEMC\nQ\n",
			} {
				assert.Contains(t, c, want, "page 1")
			}
		}
	}
}

// TestStructureEncrypted checks that the strings of the structure tree
// (/Alt, /Lang, link /Contents, field /TU) are encrypted like every other
// string, with and without object streams, and decrypt to their values.
func TestStructureEncrypted(t *testing.T) {
	const alt, contents, tu = "Secret chart", "Secret link", "Secret field"
	for _, compact := range []bool{false, true} {
		d := New()
		require.NoError(t, d.SetTagged(true))
		require.NoError(t, d.SetEncryption(&Encryption{UserPassword: "u", OwnerPassword: "o"}))
		d.SetObjectStreams(compact)
		fig := d.AddStructElem(nil, "Figure")
		fig.SetAlt(alt)
		para := d.AddStructElem(nil, "P")
		para.SetLang("fr-CA")
		link := d.AddStructElem(para, "Link")
		form := d.AddStructElem(nil, "Form")
		p := d.AddPage(100, 100)
		p.BeginTagged(fig, "")
		p.FillRect(10, 10, 20, 20)
		p.EndMarked()
		p.BeginTagged(link, "")
		p.DrawText(font.Standard("Helvetica"), 10, 10, 50, "link", 0, 0)
		p.EndMarked()
		p.SetAnnotTag(link, contents)
		p.LinkURI(10, 40, 20, 12, "https://example.com/")
		p.SetAnnotTag(form, tu)
		p.TextField("f", "", 10, 70, 50, 12, 0, false)
		p.SetAnnotTag(nil, "")
		data := render(t, d)
		for _, plain := range []string{"Secret", "fr-CA"} {
			assert.False(t, bytes.Contains(data, []byte(plain)), "compact %v: plaintext %q in the encrypted file", compact, plain)
		}
		r, err := openPDF(data, "u")
		require.NoError(t, err)
		found := map[string]string{}
		for _, n := range r.numbers() {
			o, err := r.object(n)
			require.NoError(t, err, "object %d", n)
			dict, ok := o.val.(rDict)
			if !ok {
				continue
			}
			switch {
			case dict["S"] == rName("Figure"):
				found["Alt"] = textOf(dict["Alt"])
			case dict["S"] == rName("P"):
				found["Lang"] = textOf(dict["Lang"])
			case dict["Subtype"] == rName("Link"):
				found["Contents"] = textOf(dict["Contents"])
			case dict["Subtype"] == rName("Widget"):
				found["TU"] = textOf(dict["TU"])
			}
		}
		want := map[string]string{"Alt": alt, "Lang": "fr-CA", "Contents": contents, "TU": tu}
		assert.Equal(t, want, found, "compact %v: decrypted", compact)
	}
}

// TestUntaggedUnchanged checks that the tagging calls do nothing while
// tagging is off: the output is byte for byte that of a document drawn
// without them.
func TestUntaggedUnchanged(t *testing.T) {
	helv := font.Standard("Helvetica")
	build := func(calls bool) []byte {
		d := New()
		e := d.AddStructElem(nil, "P")
		require.Nil(t, e, "AddStructElem returned an element while tagging is off")
		p := d.AddPage(100, 100)
		if calls {
			p.BeginTagged(e, "x")
			p.BeginArtifact(ArtifactHeader)
			p.SetAnnotTag(e, "x")
			p.TagBBox(e, 0, 0, 1, 1)
		}
		p.DrawText(helv, 10, 10, 20, "text", 0, 0)
		p.LinkURI(0, 0, 10, 10, "https://example.com/")
		if calls {
			p.EndMarked()
			p.EndMarked()
		}
		return render(t, d)
	}
	assert.Equal(t, build(false), build(true), "tagging calls changed untagged output")
}

func TestSetTaggedAfterPages(t *testing.T) {
	d := New()
	d.AddPage(10, 10)
	assert.ErrorIs(t, d.SetTagged(true), errTaggedAfterPages)
	assert.False(t, d.Tagged(), "tagging turned on after a page")
	assert.NoError(t, d.SetTagged(false), "unchanged setting")

	d = New()
	require.NoError(t, d.SetTagged(true))
	d.AddPage(10, 10)
	assert.ErrorIs(t, d.SetTagged(false), errTaggedAfterPages)
	assert.True(t, d.Tagged(), "tagging turned off after a page")
	assert.NoError(t, d.SetTagged(true), "unchanged setting")
}

func TestStructureUnwrittenLinkIsNotTagged(t *testing.T) {
	d := New()
	d.SetCompression(false)
	require.NoError(t, d.SetTagged(true))
	p := d.AddPage(100, 100)
	para := d.AddStructElem(nil, "P")
	p.SetAnnotTag(para, "link")
	p.LinkURI(0, 0, 10, 10, "https://example.com")
	p.LinkGoTo(0, 20, 10, 10, 9, 0) // no page 9: not written
	p.SetAnnotTag(nil, "")
	pp := parsePDF(t, render(t, d))

	_, elem := pp.one(t, "/Type /OBJR")
	assert.Equal(t, 1, strings.Count(elem.dict, "/Type /OBJR"), "annotations in the tree: %s", elem.dict)
	assert.NotContains(t, elem.dict, "/Obj 0 0 R", "reference to an unwritten annotation")
	assert.Len(t, pp.find("/Subtype /Link"), 1, "written links")
}
