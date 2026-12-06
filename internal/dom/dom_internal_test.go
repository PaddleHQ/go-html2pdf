package dom

import (
	"fmt"
	"math/rand"
	"runtime"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// dump renders a subtree compactly: tag[attr="v"](children...), text as a
// quoted string, comments as <!--body-->.
func dump(n *Node) string {
	var b strings.Builder
	var rec func(*Node)
	rec = func(n *Node) {
		switch n.Type {
		case TextNode:
			fmt.Fprintf(&b, "%q", n.Data)
			return
		case CommentNode:
			b.WriteString("<!--" + n.Data + "-->")
			return
		case DocumentNode:
			b.WriteString("#doc")
		case ElementNode:
			b.WriteString(n.Tag)
			if len(n.Attrs) > 0 {
				keys := make([]string, 0, len(n.Attrs))
				for k := range n.Attrs {
					keys = append(keys, k)
				}
				sort.Strings(keys)
				b.WriteByte('[')
				for i, k := range keys {
					if i > 0 {
						b.WriteByte(' ')
					}
					fmt.Fprintf(&b, "%s=%q", k, n.Attrs[k])
				}
				b.WriteByte(']')
			}
		}
		if n.FirstChild == nil {
			return
		}
		b.WriteByte('(')
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if c != n.FirstChild {
				b.WriteByte(' ')
			}
			rec(c)
		}
		b.WriteByte(')')
	}
	rec(n)
	return b.String()
}

// checkLinks verifies parent/sibling pointer consistency of a whole tree.
func checkLinks(t *testing.T, n *Node) {
	t.Helper()
	var prev *Node
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Parent != n {
			t.Fatalf("bad parent on %s", dump(c))
		}
		if c.PrevSibling != prev {
			t.Fatalf("bad prev sibling on %s", dump(c))
		}
		if c.Type == ElementNode {
			require.NotNil(t, c.Attrs, "nil attrs on %s", c.Tag)
		}
		prev = c
		checkLinks(t, c)
	}
	if n.LastChild != prev {
		t.Fatalf("bad last child on %s", dump(n))
	}
}

func TestParseBody(t *testing.T) {
	tests := []struct {
		name, src, want string
	}{
		{"empty", ``, `body`},
		{"text only", `hello`, `body("hello")`},
		{"whitespace preserved", "<p>  a \n\t b  </p>", `body(p("  a \n\t b  "))`},
		{"entities", `<p>a &amp; b &lt;c&gt; &#65;&#x42; &nbsp;&copy;</p>`, `body(p("a & b <c> AB \u00a0©"))`},
		{"stray lt", `a < b <3 c<`, `body("a < b <3 c<")`},
		{"doctype dropped", `<!DOCTYPE html><p>x`, `body(p("x"))`},
		{"comment", `<p>a<!-- c -->b</p>`, `body(p("a" <!-- c --> "b"))`},
		{"empty comments", `a<!----><!-->x<!--->y`, `body("a" <!----> <!----> "x" <!----> "y")`},
		{"unterminated comment", `a<!-- oops`, `body("a" <!-- oops-->)`},
		{"comment ended by bang", `<p>a<!-- c --!>visible<p>after`, `body(p("a" <!-- c --> "visible") p("after"))`},
		{"comment dashes before end", `a<!-- x --- y ---->b`, `body("a" <!-- x --- y ----> "b")`},
		{"cdata is a bogus comment in html", `<p><![CDATA[a <b> &amp;]]></p>`, `body(p(" &]]>"))`},
		{"cdata between text", `<p>a<![CDATA[x]]>b`, `body(p("ab"))`},
		{"cdata in svg", `<svg><text><![CDATA[a<b]]></text></svg>`, `body(svg(text("a<b")))`},
		{"processing instruction", `<?xml version="1.0"?><p>x</p>`, `body(p("x"))`},
		{"void", `<p>a<br>b<img src=x.png></p><hr>`, `body(p("a" br "b" img[src="x.png"]) hr)`},
		{"void self closing", `a<br/>b<input type="text" />c`, `body("a" br "b" input[type="text"] "c")`},
		{"self closing ignored on html", `<div/>a`, `body(div("a"))`},
		{"self closing svg", `<svg><path d="M0"/><g><circle/></g></svg>x`, `body(svg(path[d="M0"] g(circle)) "x")`},
		{"end br", `a</br>b`, `body("a" br "b")`},
		{
			"attrs", `<a HREF="x?a=1&amp;b=2" Title='it&#39;s' data-x=un"q checked CLASS = "A  b">t</a>`,
			`body(a[checked="" class="A  b" data-x="un\"q" href="x?a=1&b=2" title="it's"]("t"))`,
		},
		{"attr no semicolon entity", `<a href="?a=1&copy=2&reg">t</a>`, `body(a[href="?a=1&copy=2&reg"]("t"))`},
		{"duplicate attr first wins", `<p id=a id=b>`, `body(p[id="a"])`},
		{"uppercase tags", `<DIV><SPAN>x</SPAN></DIV>`, `body(div(span("x")))`},
		{
			"script raw", `<p><script>if (a < b && c) { x = "</p>"; }</script>x`,
			`body(p(script("if (a < b && c) { x = \"</p>\"; }") "x"))`,
		},
		{
			"style raw", `<div><style>a > b { content: "&amp;" }</STYLE></div>`,
			`body(div(style("a > b { content: \"&amp;\" }")))`,
		},
		{"textarea rcdata", "<textarea>\n<b>x</b> &amp; y</textarea>z", `body(textarea("<b>x</b> & y") "z")`},
		{"unclosed script", `x<script>var a = 1;`, `body("x" script("var a = 1;"))`},
		{"pre newline", "<pre>\nline1\nline2</pre>", `body(pre("line1\nline2"))`},
		{"crlf", "a\r\nb\rc", `body("a\nb\nc")`},

		{"p closed by p", `<p>a<p>b`, `body(p("a") p("b"))`},
		{"p closed by block", `<p>a<div>b</div>c`, `body(p("a") div("b") "c")`},
		{"p closed by heading", `<p>a<h1>b</h1>`, `body(p("a") h1("b"))`},
		{"p closed by list", `<p>a<ul><li>b</ul>`, `body(p("a") ul(li("b")))`},
		{"p closed by table", `<p>a<table><tr><td>b</table>`, `body(p("a") table(tbody(tr(td("b")))))`},
		{"p not closed by inline", `<p>a<span>b</span><b>c</b>`, `body(p("a" span("b") b("c")))`},
		{"stray end p", `a</p>b`, `body("a" p "b")`},
		{"heading closes heading", `<h1>a<h2>b`, `body(h1("a") h2("b"))`},
		{"heading end mismatch", `<h1>a</h2>b`, `body(h1("a") "b")`},
		{"li", `<ul><li>a<li>b<li>c</ul>`, `body(ul(li("a") li("b") li("c")))`},
		{"li closes p", `<ul><li><p>a<li>b</ul>`, `body(ul(li(p("a")) li("b")))`},
		{"nested list", `<ul><li>a<ul><li>b<li>c</ul><li>d</ul>`, `body(ul(li("a" ul(li("b") li("c"))) li("d")))`},
		{"li in blockquote in li", `<ul><li><blockquote><li>x</blockquote></ul>`, `body(ul(li(blockquote(li("x")))))`},
		{"li closes through div", `<ul><li><div>a<li>b</ul>`, `body(ul(li(div("a")) li("b")))`},
		{"dl", `<dl><dt>a<dd>b<dt>c<dd>d</dl>`, `body(dl(dt("a") dd("b") dt("c") dd("d")))`},
		{
			"option", `<select><option>a<option>b<optgroup label=g><option>c<optgroup><option>d</select>`,
			`body(select(option("a") option("b") optgroup[label="g"](option("c")) optgroup(option("d"))))`,
		},

		{"table implied tbody", `<table><tr><td>a</td><td>b</td></tr></table>`, `body(table(tbody(tr(td("a") td("b")))))`},
		{"table implied tr", `<table><tbody><td>a<td>b</table>`, `body(table(tbody(tr(td("a") td("b")))))`},
		{"table implied all", `<table><td>a</table>`, `body(table(tbody(tr(td("a")))))`},
		{
			"table no end tags", `<table><tr><td>a<td>b<tr><th>c<td>d</table>x`,
			`body(table(tbody(tr(td("a") td("b")) tr(th("c") td("d")))) "x")`,
		},
		{
			"table sections", `<table><caption>c<colgroup><col><col><thead><tr><th>h<tbody><tr><td>b<tfoot><tr><td>f</table>`,
			`body(table(caption("c") colgroup(col col) thead(tr(th("h"))) tbody(tr(td("b"))) tfoot(tr(td("f")))))`,
		},
		{"implied colgroup", `<table><col width=10><tr><td>a</table>`, `body(table(colgroup(col[width="10"]) tbody(tr(td("a")))))`},
		{
			"explicit thead keeps rows", `<table><thead><tr><td>a</td></tr><tr><td>b</td></tr></thead></table>`,
			`body(table(thead(tr(td("a")) tr(td("b")))))`,
		},
		{
			"table whitespace kept in place", "<table>\n<tr>\n<td>a</td>\n</tr>\n</table>",
			`body(table("\n" tbody(tr("\n" td("a") "\n") "\n")))`,
		},
		{
			"nested table", `<table><tr><td><table><tr><td>in</table>after<td>next</table>`,
			`body(table(tbody(tr(td(table(tbody(tr(td("in")))) "after") td("next")))))`,
		},
		{
			"cell content closed by row", `<table><tr><td><div><b>a<tr><td>b</table>`,
			`body(table(tbody(tr(td(div(b("a")))) tr(td("b")))))`,
		},
		{
			"div end does not close cell", `<div><table><tr><td>a</div>b</td></tr></table>c</div>d`,
			`body(div(table(tbody(tr(td("ab")))) "c") "d")`,
		},
		{"foster text", `<table>foo<tr><td>a</table>`, `body("foo" table(tbody(tr(td("a")))))`},
		{"foster element", `<table><tr><div>x</div><td>a</table>`, `body(div("x") table(tbody(tr(td("a")))))`},
		{
			"form in table", `<table><form action=x><tr><td><input name=a></td></tr></form></table>`,
			`body(form[action="x"] table(tbody(tr(td(input[name="a"])))))`,
		},
		{"table parts outside table ignored", `<div><tr><td>a</td></tr></div>`, `body(div("a"))`},
		{"stray table end tags", `a</td></tr></table>b`, `body("ab")`},

		{"stray end tags", `a</div></span></b>b`, `body("ab")`},
		{"misnested formatting", `<b><i>x</b>y</i>z`, `body(b(i("x")) i("y") "z")`},
		{"misnested link", `<a href=u><b>x</a>y</b>`, `body(a[href="u"](b("x")) b("y"))`},
		{"formatting end closes span", `<b><span>x</b>y`, `body(b(span("x")) "y")`},
		{"span end blocked by div", `<span><div>x</span>y</div>z`, `body(span(div("xy") "z"))`},
		{"a closes a", `<a href=1>x<a href=2>y</a>`, `body(a[href="1"]("x") a[href="2"]("y"))`},
		{"formatting carries into next block", `<p><b>bold</p><p>still bold</p>`, `body(p(b("bold")) p(b("still bold")))`},
		{
			"formatting carries after block", `<p><font color=red>red</p>text after`,
			`body(p(font[color="red"]("red")) font[color="red"]("text after"))`,
		},
		{"adoption keeps block intact", `<b><p>a</b>b</p>`, `body(b p(b("a") "b"))`},
		{
			"adoption font around p", `<font color=red><p>a</font>b</p>`,
			`body(font[color="red"] p(font[color="red"]("a") "b"))`,
		},
		{"adoption a around div", `<a href=x><div>x</a>y</div>`, `body(a[href="x"] div(a[href="x"]("x") "y"))`},
		{"noahs ark keeps three", `<p><b><b><b><b>x</p>y`, `body(p(b(b(b(b("x"))))) b(b(b("y"))))`},
		{"cell is a marker", `<table><tr><td><b>x</td><td>y</table>`, `body(table(tbody(tr(td(b("x")) td("y")))))`},
		{"nobr closes nobr", `<nobr>a<nobr>b`, `body(nobr("a") nobr("b"))`},
		{"unclosed at eof", `<div><ul><li><b>x`, `body(div(ul(li(b("x")))))`},
		{"truncated tag dropped", `a<div class="x`, `body("a")`},
		{"content after body end", `<body><p>a</p></body></html><p>b`, `body(p("a") p("b"))`},
		{"image alias", `<image src=a>`, `body(img[src="a"])`},
		{"svg image stays image", `<svg><image href=a /></svg><image src=b>`, `body(svg(image[href="a"]) img[src="b"])`},
		{"unquoted value keeps its slash", `<svg><rect width=5/><circle/></svg>`, `body(svg(rect[width="5/"](circle)))`},
		{
			"html tag leaves unclosed svg", `<p>a<svg width=10><rect/><p>Hello</p><div>World</div>`,
			`body(p("a" svg[width="10"](rect)) p("Hello") div("World"))`,
		},
		{"html tag leaves nested svg", `<svg><g><svg><b>x</b>`, `body(svg(g(svg)) b("x"))`},
		{
			"font leaves svg only with attributes", `<svg><font>a</font><font color=red>b`,
			`body(svg(font("a")) font[color="red"]("b"))`,
		},
		{"foreignObject content stays", `<svg><foreignObject><p>x</p></foreignObject></svg>`, `body(svg(foreignobject(p("x"))))`},
		{"html tag leaves math", `<math><mi>x<div>y`, `body(math(mi("x")) div("y"))`},
		{"slash after quoted value self-closes", `<svg><rect width="5"/><circle/></svg>`, `body(svg(rect[width="5"] circle))`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := Parse(tt.src)
			checkLinks(t, doc)
			assert.Equal(t, tt.want, dump(doc.Find("body")), "Parse(%q)", tt.src)
		})
	}
}

func TestParseDocumentShape(t *testing.T) {
	tests := []struct {
		name, src, want string
	}{
		{"empty", ``, `#doc(html(head body))`},
		{"bom", "\uFEFF<p>x", `#doc(html(head body(p("x"))))`},
		{
			"full", "<!DOCTYPE html>\n<html lang=en>\n<head>\n<meta charset=utf-8>\n<title>T &amp; t</title>\n</head>\n<body class=b>\n<p>x</p>\n</body>\n</html>\n",
			`#doc(html[lang="en"](head(meta[charset="utf-8"] title("T & t")) body[class="b"]("\n" p("x") "\n\n\n")))`,
		},
		{
			"implied head and body", `<title>T</title><link rel=stylesheet href=a.css><style>p{}</style><script>s</script><base href="/"><p>x`,
			`#doc(html(head(title("T") link[href="a.css" rel="stylesheet"] style("p{}") script("s") base[href="/"]) body(p("x"))))`,
		},
		{
			"head elements after body content stay in body", `<p>x</p><style>a{}</style><title>t</title>`,
			`#doc(html(head body(p("x") style("a{}") title("t"))))`,
		},
		{
			"attrs merge", `<html a=1><body b=1 c=1><html a=2 d=2><p>x<body b=2 e=2>`,
			`#doc(html[a="1" d="2"](head body[b="1" c="1" e="2"](p("x"))))`,
		},
		{"head attrs", `<head profile=p><meta name=a></head><body>`, `#doc(html(head[profile="p"](meta[name="a"]) body))`},
		{"comment before body", `<!-- c --><p>x`, `#doc(html(head(<!-- c -->) body(p("x"))))`},
		{
			"head noscript transparent", `<head><noscript><link href=a.css></noscript><meta name=x></head><p>y`,
			`#doc(html(head(link[href="a.css"] meta[name="x"]) body(p("y"))))`,
		},
		{"text starts body", `<head></head> hi <meta name=late>`, `#doc(html(head body(" hi " meta[name="late"])))`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			doc := Parse(tt.src)
			checkLinks(t, doc)
			assert.Equal(t, tt.want, dump(doc), "Parse(%q)", tt.src)
		})
	}
}

func TestQuirksMode(t *testing.T) {
	tests := []struct {
		src    string
		quirks bool
	}{
		{`<p>x`, true},
		{`<!DOCTYPE html><p>x`, false},
		{"  <!-- c -->\n<!doctype HTML>", false},
		{`<p>x<!DOCTYPE html>`, true},
		{`<!DOCTYPE svg>`, true},
		{`<!DOCTYPE HTML PUBLIC "-//W3C//DTD HTML 4.01//EN" "http://www.w3.org/TR/html4/strict.dtd">`, false},
		{`<!DOCTYPE HTML PUBLIC "-//W3C//DTD HTML 4.01 Transitional//EN" "http://www.w3.org/TR/html4/loose.dtd">`, false},
		{`<!DOCTYPE HTML PUBLIC "-//W3C//DTD HTML 4.01 Transitional//EN">`, true},
		{`<!DOCTYPE HTML PUBLIC "-//W3C//DTD HTML 4.0 Transitional//EN" "http://www.w3.org/TR/REC-html40/loose.dtd">`, true},
		{`<!DOCTYPE html PUBLIC "-//W3C//DTD XHTML 1.0 Transitional//EN" "http://www.w3.org/TR/xhtml1/DTD/xhtml1-transitional.dtd">`, false},
		{`<!DOCTYPE HTML PUBLIC "-//W3C//DTD HTML 3.2 Final//EN">`, true},
		{`<!DOCTYPE html SYSTEM 'about:legacy-compat'>`, false},
		{`<!DOCTYPE html foo>`, true},
		{`<![CDATA[x]]><!DOCTYPE html>`, false},
		{`<!DOCTYPE html PUBLIC >`, true},
		{`<!DOCTYPE html PUBLIC "-//W3C//DTD HTML 4.01//EN`, true},
		{`<!DOCTYPE html PUBLIC "-//W3C//DTD HTML 4.01//EN" junk>`, true},
		{`<!DOCTYPE html SYSTEM>`, true},
		{`<!DOCTYPE html SYSTEM "about:legacy-compat" junk>`, false},
		{`<!DOCTYPE html PUBLIC "-//W3C//DTD HTML 4.01//EN" "http://www.w3.org/TR/html4/strict.dtd>`, true},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.quirks, Parse(tt.src).Quirks(), "%s", tt.src)
	}
	assert.False(t, Parse(`<p>`).Find("p").Quirks(), "only a document has a mode")
}

func TestTextMerging(t *testing.T) {
	body := Parse(`a</x>b</y>c<p>d</z>e</p>f<!--k-->g`).Find("body")
	assert.Equal(t, `body("abc" p("de") "f" <!--k--> "g")`, dump(body))
}

func TestNodeAPI(t *testing.T) {
	doc := Parse(`<div id=main class="  a b-c  d "><p>one <b>two</b></p><p>three</p><!--c--></div><span>s</span>`)
	div := doc.Find("div")
	require.NotNil(t, div, "Find(div)")
	require.Equal(t, "main", div.Attr("id"))
	assert.Equal(t, []string{"a", "b-c", "d"}, div.Classes())
	for c, want := range map[string]bool{"a": true, "b-c": true, "d": true, "b": false, "": false, "a b-c": false, "c": false} {
		assert.Equal(t, want, div.HasClass(c), "HasClass(%q)", c)
	}
	nbsp := Parse("<p class=\"a\u00a0b c\">").Find("p")
	assert.Equal(t, []string{"a\u00a0b", "c"}, nbsp.Classes(), "only ASCII whitespace separates classes")
	assert.False(t, nbsp.HasClass("a"))
	assert.True(t, div.HasAttr("id"))
	assert.False(t, div.HasAttr("nope"))
	assert.Empty(t, div.Attr("nope"))
	assert.Equal(t, "one twothree", div.Text())
	assert.Len(t, doc.FindAll("p"), 2)
	assert.Nil(t, doc.Find("table"), "Find should return nil for missing")
	assert.Nil(t, div.Find("div"), "Find should return nil for self")
	assert.Len(t, div.Children(), 3)

	var seen []string
	doc.Find("body").Walk(func(n *Node) bool {
		if n.Type == ElementNode {
			seen = append(seen, n.Tag)
		}
		return n.Tag != "p" // skip children of p
	})
	assert.Equal(t, []string{"body", "div", "p", "p", "span"}, seen, "Walk order")

	// Mutation.
	ul := NewElement("UL")
	require.Equal(t, "ul", ul.Tag)
	require.NotNil(t, ul.Attrs)
	a, b, c := NewElement("li"), NewElement("li"), NewText("t")
	a.Attrs["id"] = "a"
	b.Attrs["id"] = "b"
	ul.AppendChild(a)
	ul.AppendChild(c)
	ul.InsertBefore(b, a)
	assert.Equal(t, `ul(li[id="b"] li[id="a"] "t")`, dump(ul), "after inserts")
	ul.InsertBefore(b, nil) // move to end
	ul.InsertBefore(c, a)   // move to front
	assert.Equal(t, `ul("t" li[id="a"] li[id="b"])`, dump(ul), "after moves")
	checkLinks(t, ul)
	other := NewElement("ol")
	other.AppendChild(a) // reparent detaches
	assert.Equal(t, `ul("t" li[id="b"]) ol(li[id="a"])`, dump(ul)+" "+dump(other), "after reparent")
	ul.RemoveChild(a) // not a child: no-op
	ul.RemoveChild(c)
	ul.RemoveChild(b)
	assert.Nil(t, ul.FirstChild, "after removes")
	assert.Nil(t, ul.LastChild, "after removes")
	assert.Nil(t, b.Parent, "after removes")
	checkLinks(t, other)
}

// TestChildPosConcurrent computes sibling positions from several goroutines
// on a cold cache; run with -race.
func TestChildPosConcurrent(t *testing.T) {
	body := Parse(strings.Repeat("<p>a</p> <i>b</i>", 500)).Find("body")
	kids := body.Children()
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for _, k := range kids {
				_, ok := body.ChildPos(k)
				assert.Equal(t, k.Type == ElementNode, ok)
			}
		})
	}
	wg.Wait()
}

func TestChildPosInvalidated(t *testing.T) {
	ul := Parse(`<ul><li>a<li>b</ul>`).Find("ul")
	first := ul.FirstChild
	pos, ok := ul.ChildPos(first)
	require.True(t, ok)
	require.Equal(t, 1, pos.Index)

	li := NewElement("li")
	ul.InsertBefore(li, first)
	pos, ok = ul.ChildPos(li)
	assert.True(t, ok, "inserted child")
	assert.Equal(t, 1, pos.Index, "inserted child")
	pos, _ = ul.ChildPos(first)
	assert.Equal(t, 2, pos.Index, "old first child")

	ul.RemoveChild(first)
	_, ok = ul.ChildPos(first)
	assert.False(t, ok, "removed child")
}

func TestInsertAncestorRefused(t *testing.T) {
	body := Parse(`<div><p>x</p></div>`).Find("body")
	div := body.FirstChild
	p := div.FirstChild
	p.AppendChild(div)
	p.AppendChild(p)
	assert.Equal(t, `body(div(p("x")))`, dump(body))
	checkLinks(t, body)
}

// TestTextMergingLinear checks that text appended alternately to two text
// nodes (fostered text and white space inside a table) is not re-copied on
// every switch: the bytes allocated must grow linearly with the input.
func TestTextMergingLinear(t *testing.T) {
	allocated := func(src string) uint64 {
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		Parse(src)
		runtime.ReadMemStats(&after)
		return after.TotalAlloc - before.TotalAlloc
	}
	for _, wrap := range [][2]string{{"<table>", ""}, {`<svg xmlns="http://www.w3.org/2000/svg"><table>`, "</table></svg>"}} {
		small := allocated(wrap[0] + strings.Repeat("x</zz> </zz>", 10000) + wrap[1])
		large := allocated(wrap[0] + strings.Repeat("x</zz> </zz>", 40000) + wrap[1])
		assert.Less(t, large, 8*small, "%s: 4x the input allocated %d bytes vs %d", wrap[0], large, small)
	}
}

func TestDepthCap(t *testing.T) {
	doc := Parse(strings.Repeat("<div>", 5000) + "x")
	depth := 0
	for n := doc.Find("body"); n != nil; n = n.FirstChild {
		depth++
	}
	assert.LessOrEqual(t, depth, maxDepth+8, "depth exceeds cap")
	assert.Len(t, doc.FindAll("div"), 5000)
	assert.Equal(t, "x", doc.Text())
}

// TestGarbage feeds truncated and mutated documents through the parser and
// checks that it terminates with a well-formed tree.
func TestGarbage(t *testing.T) {
	seeds := []string{
		`<!DOCTYPE html><html lang="en"><head><meta charset="utf-8"><title>T &amp; t</title><style>p > a { color: red }</style>` +
			`<script>if (a < b) { document.write("</div>") }</script></head><body class="x y" onload='go()'>` +
			`<h1 id=top>Head<small>er</small></h1><p>Para <b>bold <i>both</b> italic</i> &lt;tag&gt; &#x1F600; &bogus; &#xFFFFFFFF;` +
			`<ul><li>a<li>b<ol><li>c</ol></ul><table border=1><caption>c<col><thead><tr><th>h<tbody><tr><td>d<td colspan=2>e` +
			`<table><td>n</table><tfoot><tr><td>f</table><!-- comment --><![CDATA[cdata]]><textarea>\nraw <b></textarea>` +
			`<select><option>1<optgroup><option>2</select><svg viewBox="0 0 1 1"><path d="M0 0"/><title>t</title></svg>` +
			`<pre>\n pre </pre><dl><dt>t<dd>d</dl><a href=x>l<a href=y>m</a><br/></p></br><img src="a.png" alt=''></body></html>`,
		`</></ ><<<>>><!><!-><!--><!---><?><? ?></p></br></table></td><td><tr><tbody><caption><col><colgroup></html></body></head>`,
		`<table><table><tr><tr><td><td><table></tr></td><caption><table><col></colgroup></tbody><thead><th></table></table>x</table>`,
		`<a b='c" d=e f="g' h=i j= k = l ==m "n" 'o' / p/ >x<q r=">s<t u='>v<w x=y`,
		"<p\x00a\x00=\x00b>\x00</p\x00><\x00>\xff\xfe<\xc3>\x80&\x00;&#0;&#x110000;&#;&#x;&;",
		`<script><!-- <script> </script> --></script><style></styl></style ><title></title/><textarea></textarea x="></textarea>">`,
		`<b><i><u><s><a><font><b><i></b></i></u></s></a></font></b></i><nobr><nobr><button><button><h1><h2></h1></h6>`,
		`<svg><foreignObject><div/><p><svg/><math/><math><mi/></math></p></foreignObject><br><p></svg></p>`,
	}
	// A hang shows up as a go test timeout; panics are reported with the
	// offending input.
	run := func(src string) {
		t.Helper()
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("panic on %q: %v", src, r)
			}
		}()
		doc := Parse(src)
		html := doc.FirstChild
		require.Equal(t, DocumentNode, doc.Type, "bad document shape for %q", src)
		require.NotNil(t, html, "bad document shape for %q", src)
		require.Same(t, doc.LastChild, html, "bad document shape for %q", src)
		require.Equal(t, "html", html.Tag, "bad document shape for %q", src)
		var tags []string
		for c := html.FirstChild; c != nil; c = c.NextSibling {
			tags = append(tags, c.Tag)
		}
		require.Equal(t, []string{"head", "body"}, tags, "html children for %q", src)
		checkLinks(t, doc)
		_ = doc.Text()
	}
	rng := rand.New(rand.NewSource(1))
	const alphabet = "<>/=\"'!-&;# \n\x00abptdrhlis[]?"
	for _, seed := range seeds {
		// Every truncation, including ones that split multi-byte runes.
		for i := 0; i <= len(seed); i++ {
			run(seed[:i])
		}
		// Every suffix: documents starting mid-tag.
		for i := 0; i < len(seed); i += 3 {
			run(seed[i:])
		}
		// Random byte mutations.
		for range 300 {
			b := []byte(seed)
			for k := rng.Intn(6) + 1; k > 0; k-- {
				pos := rng.Intn(len(b))
				switch rng.Intn(3) {
				case 0:
					b[pos] = alphabet[rng.Intn(len(alphabet))]
				case 1:
					b = append(b[:pos], b[pos+1:]...)
				default:
					b = append(b[:pos], append([]byte{alphabet[rng.Intn(len(alphabet))]}, b[pos:]...)...)
				}
			}
			run(string(b))
		}
	}
	// Pure noise.
	for range 500 {
		b := make([]byte, rng.Intn(200))
		for j := range b {
			b[j] = alphabet[rng.Intn(len(alphabet))]
		}
		run(string(b))
	}
}

// TestPathological checks that adversarial repetition stays roughly linear.
//
// The bound is relative to the speed of the machine: it is a multiple of the
// time this process takes to parse an ordinary document of similar size
// (so it scales with slow CI runners, the race detector and a loaded
// machine), with a floor of 10 seconds. The worst input here takes about 25
// times the baseline; a quadratic parser takes hundreds of times more.
func TestPathological(t *testing.T) {
	benign := strings.Repeat("<div><p>hello <b>world</b></p></div>\n", 20000)
	baseline := time.Duration(1<<63 - 1)
	for range 3 {
		start := time.Now()
		Parse(benign)
		baseline = min(baseline, time.Since(start))
	}
	bound := max(10*time.Second, 150*baseline)
	inputs := []string{
		strings.Repeat("<u>", 20000) + strings.Repeat("<i>", 20000) + strings.Repeat("</u>", 20000),
		strings.Repeat("x</zz>", 100000),
		strings.Repeat("<span>", 50000) + strings.Repeat("<div>", 50000),
		strings.Repeat("<table><tr><td>", 20000),
		strings.Repeat("<", 200000),
		strings.Repeat("<a b=c ", 100000),
		strings.Repeat("<script>", 50000),
		strings.Repeat("<!--", 100000),
		strings.Repeat("<p><b>", 50000) + strings.Repeat("</p>", 50000),
		"<table>" + strings.Repeat("x</zz> </zz>", 100000),
		strings.Repeat("<b><p>a</b>b</p>", 50000),
		strings.Repeat("<a><div>", 20000) + strings.Repeat("</a>x", 20000),
	}
	for i, src := range inputs {
		start := time.Now()
		doc := Parse(src)
		checkLinks(t, doc)
		assert.LessOrEqual(t, time.Since(start), bound, "input %d (150 x baseline %v)", i, baseline)
	}
}

// TestDeepStackLinear checks that the open elements' depth does not
// multiply the cost of each tag: every input below parses the same tokens
// under 1 and under 511 open elements.
func TestDeepStackLinear(t *testing.T) {
	const n = 1 << 16
	tests := []struct {
		name, deep, tail string
	}{
		{"p in divs", strings.Repeat("<div>", 511), strings.Repeat("<p>", n)},
		{"li in divs", strings.Repeat("<div>", 511), strings.Repeat("<li>", n)},
		{"li under object", "<p><object>" + strings.Repeat("<span>", 509), strings.Repeat("<li>", n)},
		{"unknown end tag in spans", strings.Repeat("<span>", 511), strings.Repeat("</x>", n)},
		{"stray p end in spans", strings.Repeat("<span>", 511), strings.Repeat("</p>", n)},
		{"tags in svg", "<svg>" + strings.Repeat("<g>", 510), strings.Repeat("<i>", n)},
	}
	timed := func(src string) time.Duration {
		start := time.Now()
		Parse(src)
		return time.Since(start)
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// Interleaved best-of-7 keeps a busy runner or a GC pause from
			// landing on one side only; a per-tag walk of the stack costs ~500x.
			shallow, deep := time.Duration(1<<63-1), time.Duration(1<<63-1)
			for range 7 {
				shallow = min(shallow, timed("<div>"+tt.tail))
				deep = min(deep, timed(tt.deep+tt.tail))
			}
			assert.Less(t, deep, 20*shallow+100*time.Millisecond, "deep %v, shallow %v", deep, shallow)
		})
	}
}
