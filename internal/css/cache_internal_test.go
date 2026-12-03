package css

import (
	"reflect"
	"sync"
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/dom"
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
			if got, want := warm.Compute(n), cold.Compute(n); !reflect.DeepEqual(got, want) {
				t.Errorf("pass %d <%s %v>: Compute = %v, want %v", pass, n.Tag, n.Attrs, got, want)
			}
			for _, ps := range []string{"before", "after"} {
				cold := cacheCascade()
				if got, want := warm.ComputePseudo(n, ps), cold.ComputePseudo(n, ps); !reflect.DeepEqual(got, want) {
					t.Errorf("pass %d <%s %v>::%s = %v, want %v", pass, n.Tag, n.Attrs, ps, got, want)
				}
			}
		}
	}
}

// TestComputeCacheConcurrent runs Compute from several goroutines on one
// cascade with a cold cache; run with -race.
func TestComputeCacheConcurrent(t *testing.T) {
	nodes := elements(dom.Parse(cacheDoc))
	want := make([]map[string]string, len(nodes))
	for i, n := range nodes {
		want[i] = cacheCascade().Compute(n)
	}
	c := cacheCascade()
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for i, n := range nodes {
				if got := c.Compute(n); !reflect.DeepEqual(got, want[i]) {
					t.Errorf("<%s %v>: Compute = %v, want %v", n.Tag, n.Attrs, got, want[i])
				}
				c.ComputePseudo(n, "before")
			}
		})
	}
	wg.Wait()
}

func TestComputeCacheSharing(t *testing.T) {
	c := cacheCascade()
	doc := dom.Parse(cacheDoc)
	same := func(a, b map[string]string) bool {
		return reflect.ValueOf(a).Pointer() == reflect.ValueOf(b).Pointer()
	}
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
		if got := same(c.Compute(tt.a), c.Compute(tt.b)); got != tt.want {
			t.Errorf("%s: shared = %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestComputeCacheReset(t *testing.T) {
	c := NewCascade()
	c.Add(Parse(`p { color: red; background: url(a.png) }`, Options{}), OriginAuthor)
	p := dom.Parse(`<p style="list-style-image: url(b.png)">x</p>`).Find("p")
	if got := c.Compute(p)["color"]; got != "red" {
		t.Fatalf("color = %q, want red", got)
	}
	c.Add(Parse(`p { color: blue }`, Options{}), OriginAuthor)
	if got := c.Compute(p)["color"]; got != "blue" {
		t.Errorf("after Add: color = %q, want blue", got)
	}
	c.SetBaseURL("http://ex.com/d/")
	if got, want := c.Compute(p)["list-style-image"], `url("http://ex.com/d/b.png")`; got != want {
		t.Errorf("after SetBaseURL: list-style-image = %q, want %q", got, want)
	}
}

func TestComputeCacheBounded(t *testing.T) {
	c := NewCascade()
	p := dom.NewElement("p")
	for i := range maxCachedResults + 10 {
		p.SetAttr("style", "z-index:"+string(rune('a'+i%26))+string(rune('a'+i/26%26))+string(rune('a'+i/676)))
		c.Compute(p)
	}
	if n := len(c.results.m); n != maxCachedResults {
		t.Errorf("cache holds %d results, want %d", n, maxCachedResults)
	}
}

func TestMatchesReusesScratch(t *testing.T) {
	c := cacheCascade()
	td := dom.Parse(cacheDoc).FindAll("td")[5]
	buf := make([]*entry, 0, 32)
	if allocs := testing.AllocsPerRun(20, func() { c.main.matches(td, ^uint64(0), buf[:0]) }); allocs != 0 {
		t.Errorf("matches allocates %v times per call", allocs)
	}
	plain := dom.Parse(cacheDoc).FindAll("td")[8] // no presentational hints
	c.Compute(plain)
	if allocs := testing.AllocsPerRun(20, func() { c.Compute(plain) }); allocs != 0 {
		t.Errorf("cached Compute allocates %v times per call", allocs)
	}
}
