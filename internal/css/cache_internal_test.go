package css

import (
	"strings"
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/dom"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const cacheSheet = `
td { padding: 2px } td.num { text-align: right } tr:nth-child(even) td { background: #eee }
#x { color: red } .a.b { color: blue !important } p em { font-style: normal }
li::before { content: "-" } li.n::before { content: counter(x) } p::after { color: red }
`

const cacheDoc = `<table border=1 cellpadding=3><tr><td>a<td class=num width=40>1</tr>
<tr><td>b<td class=num>2</tr><tr><td>c<td class=num>3</tr><tr><td nowrap>d<td class="num a b">4</tr></table>
<table><tr><td>e<td bgcolor=red>f</tr></table>
<p style="color:green">x <em>y</em></p><p style="color:green">z</p><p style="color: green">w</p>
<p id=x class="a b a">q</p><ul><li>1<li class=n>2<li style="margin:0">3</ul>`

func cacheCascade() *Cascade {
	c := NewCascade()
	c.SetBaseURL("http://ex.com/")
	c.Add(DefaultUA(), OriginUA)
	c.Add(Parse(cacheSheet, Options{Media: "print"}), OriginAuthor)
	return c
}

func elements(doc *dom.Node) []*dom.Node {
	var out []*dom.Node
	doc.Walk(func(n *dom.Node) bool {
		if n.Type == dom.ElementNode {
			out = append(out, n)
		}
		return true
	})
	return out
}

// TestComputeCacheMatchesUncached checks that cached results are identical
// to those computed by a cold cascade for each element in isolation.
func TestComputeCacheMatchesUncached(t *testing.T) {
	warm := cacheCascade()
	nodes := elements(dom.Parse(cacheDoc))
	for pass := range 2 {
		for _, n := range nodes {
			cold := cacheCascade()
			assert.Equal(t, cold.Compute(n), warm.Compute(n), "pass %d <%s %v>: Compute", pass, n.Tag, n.Attrs)
			for _, ps := range []string{"before", "after"} {
				cold := cacheCascade()
				assert.Equal(t, cold.ComputePseudo(n, ps), warm.ComputePseudo(n, ps), "pass %d <%s %v>::%s", pass, n.Tag, n.Attrs, ps)
			}
		}
	}
}

func TestComputeCacheSharing(t *testing.T) {
	c := cacheCascade()
	doc := dom.Parse(cacheDoc)
	same := func(a, b *Computed) bool { return a == b }
	tds := doc.FindAll("td")
	ps := doc.FindAll("p")
	for _, tt := range []struct {
		name string
		a, b *dom.Node
		want bool
	}{
		{"cells of one column in odd rows", tds[0], tds[4], true},
		{"odd and even rows", tds[0], tds[2], false},
		{"width hint", tds[1], tds[5], false},
		{"nowrap hint", tds[2], tds[6], false},
		{"different enclosing table hints", tds[0], tds[8], false},
		{"bgcolor hint", tds[8], tds[9], false},
		{"identical style attributes", ps[0], ps[1], true},
		{"different style attributes", ps[1], ps[2], false},
	} {
		assert.Equal(t, tt.want, same(c.Compute(tt.a), c.Compute(tt.b)), "%s: shared", tt.name)
	}
}

func TestComputeCacheReset(t *testing.T) {
	c := NewCascade()
	c.Add(Parse(`p { color: red; background: url(a.png) }`, Options{}), OriginAuthor)
	p := dom.Parse(`<p style="list-style-image: url(b.png)">x</p>`).Find("p")
	require.Equal(t, "red", c.Compute(p).strs()["color"])
	c.Add(Parse(`p { color: blue }`, Options{}), OriginAuthor)
	assert.Equal(t, "blue", c.Compute(p).strs()["color"], "after Add")
	c.SetBaseURL("http://ex.com/d/")
	assert.Equal(t, `url("http://ex.com/d/b.png")`, c.Compute(p).strs()["list-style-image"], "after SetBaseURL")
}

func TestAddResetsElementMemos(t *testing.T) {
	c := NewCascade()
	c.Add(Parse(`div p { color: red } li ~ li { color: blue } .k { color: green }`, Options{}), OriginAuthor)
	doc := dom.Parse(`<div><p>x</p></div><ul><li>a<li class="` + strings.Repeat("k ", manyClassBytes) + `">b</ul>`)
	for _, n := range elements(doc) {
		c.Compute(n)
	}
	require.NotEmpty(t, c.bits)
	require.NotEmpty(t, c.main.sets.m)
	require.NotEmpty(t, c.main.sibs.m)
	c.Add(Parse(`p { color: blue }`, Options{}), OriginAuthor)
	assert.Empty(t, c.bits)
	assert.Empty(t, c.main.sets.m)
	assert.Empty(t, c.main.sibs.m)
	assert.Empty(t, c.results.m)
}

func TestComputeCacheBounded(t *testing.T) {
	c := NewCascade()
	p := dom.NewElement("p")
	for i := range maxCachedResults + 10 {
		p.Attrs["style"] = "z-index:" + string(rune('a'+i%26)) + string(rune('a'+i/26%26)) + string(rune('a'+i/676))
		c.Compute(p)
	}
	assert.Len(t, c.results.m, maxCachedResults)
}

func TestMatchesReusesScratch(t *testing.T) {
	c := cacheCascade()
	td := dom.Parse(cacheDoc).FindAll("td")[5]
	buf := make([]*entry, 0, 32)
	assert.InDelta(t, 0.0, testing.AllocsPerRun(20, func() { c.main.matches(td, ^uint64(0), buf[:0]) }), 1e-9, "matches allocations per call")
	plain := dom.Parse(cacheDoc).FindAll("td")[8] // no presentational hints
	c.Compute(plain)
	assert.InDelta(t, 0.0, testing.AllocsPerRun(20, func() { c.Compute(plain) }), 1e-9, "cached Compute allocations per call")
}
