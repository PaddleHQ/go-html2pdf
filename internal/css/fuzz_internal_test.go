package css

import (
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/dom"
)

var fuzzSeeds = []string{
	"", "{", "}", "p{", "p{color", "p{color:", "p{color:red", "@", "@media", "@media print{", "@import", "@import url(", "/*", "/* x */p{}",
	`p { color: red } .a > b + c ~ d e { margin: 1px 2px 3px 4px !important }`,
	`@charset "utf-8"; @import url("d.css") print; @import 'b.css' screen and (min-width: 100px), print;`,
	`@media screen and (min-width: 100px) { p { color: blue } @media (max-width:50px){ b{x:y} } } @font-face{font-family:"F";src:url(a.ttf) format("truetype"),url(b.woff);font-weight:bold}`,
	`p { background: url(img/a.png) no-repeat 10px 20px / cover, linear-gradient(to right, red 10%, rgba(0,0,0,.5)); }`,
	`a[href^="http"], a[href$='.pdf' i], a[x~=y], a[x|=y], a[x*=y], a[x] { content: "\201C" attr(href) counter(c) }`,
	`li:nth-child(2n+1), li:nth-last-child(-n+3), p:nth-of-type(odd), p:first-of-type, p:not(.a):not(#b), :is(a,b) > :where(c), p::before, p:after, p:hover, ::selection`,
	`p{font:italic bold 12px/1.5 "Times New Roman",serif;margin:1px;padding:0 auto;border:1px solid #fff;border-radius:3px 4px / 5px;list-style:square inside url(x.png)}`,
	`*{flex:1 1 0;grid-template-columns:repeat(3,1fr);transform:rotate(10deg) scale(2);width:calc(100% - (2*3px))}`,
	"color:red;background:url(a.png);margin:1px 2px", "color: red !important; ;; :; a:; :b; width: calc(", `content: "\`, "\x00\xff{\xfe:\x00}",
	"p:nth-child(", "p:nth-child(99999999999999999999n+99999999999999999999)", "a[", `a[x="`, ":not(:not(:not(:not(:not(a)))))", "((((((((((", "))))",
	`@page { size: A5 landscape; margin: 5mm 1cm; @top-center { content: "x" } } @page :first { margin: 0 } @media print { @page { size: 4in } }`, "@page", "@page{@", `@page{"`,
}

func fuzzDOM() []*dom.Node {
	doc := dom.Parse(`<html><body><div id=a class="x y" style="color:red"><p class=x>one<b id=b>two</b><i>three</i></p>
		<ul><li>1<li class=y>2<li>3</ul><a href="http://a/b.pdf" lang=en>l</a><table><tr><td>c</table><input type=text disabled></div></body></html>`)
	var nodes []*dom.Node
	doc.Walk(func(n *dom.Node) bool {
		if n.Type == dom.ElementNode {
			nodes = append(nodes, n)
		}
		return true
	})
	return nodes
}

// FuzzParse parses an arbitrary stylesheet (which also exercises selector
// parsing and media queries) and matches it against a small DOM.
func FuzzParse(f *testing.F) {
	for _, s := range fuzzSeeds {
		f.Add(s)
	}
	nodes := fuzzDOM()
	f.Fuzz(func(_ *testing.T, src string) {
		for _, o := range []Options{
			{Media: "print", ViewportWidth: 800, BaseURL: "http://x/y/z.css"},
			{Media: "screen"},
		} {
			c := NewCascade()
			c.Add(Parse(src, o), OriginAuthor)
			c.Page()
			for _, n := range nodes {
				c.Compute(n)
				c.ComputePseudo(n, "before")
				c.ComputePseudo(n, "after")
			}
		}
	})
}

// FuzzParseInline covers style attributes, the selector parser used on its
// own, media queries and the presentational-hint attributes.
func FuzzParseInline(f *testing.F) {
	for _, s := range fuzzSeeds {
		f.Add(s)
	}
	f.Fuzz(func(_ *testing.T, src string) {
		ParseDeclarations(src, "")
		ParseDeclarations(src, "http://x/y/")
		parseSelectorList(src)
		matchMedia(src, Options{Media: "print", ViewportWidth: 600})
		MatchMediaAttr(src, Options{ViewportHeight: 600, DeviceWidth: 1366, DeviceHeight: 768})
		n := dom.NewElement("td")
		n.Attrs["style"] = src
		n.Attrs["width"] = src
		n.Attrs["bgcolor"] = src
		n.Attrs["align"] = src
		n.Attrs["border"] = src
		NewCascade().Compute(n)
	})
}
