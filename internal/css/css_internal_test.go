package css

import (
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fmtDecls renders declarations as "name:value" pairs sorted by name; an
// important declaration gets a trailing "!".
func fmtDecls(ds []Declaration) string {
	out := make([]string, 0, len(ds))
	for _, d := range ds {
		s := d.Name + ":" + d.Value
		if d.Important {
			s += "!"
		}
		out = append(out, s)
	}
	sort.Strings(out)
	return strings.Join(out, "; ")
}

// box builds the expected expansion of a four-sided property.
func box(format string, top, right, bottom, left string) string {
	vals := []string{bottom, left, right, top} // sorted side order
	out := make([]string, 0, len(vals))
	for i, side := range []string{"bottom", "left", "right", "top"} {
		out = append(out, fmt.Sprintf(format, side)+":"+vals[i])
	}
	return strings.Join(out, "; ")
}

func TestShorthands(t *testing.T) {
	borderAll := func(w, s, c string) string {
		out := make([]string, 0, 12)
		for _, side := range []string{"bottom", "left", "right", "top"} {
			out = append(out, "border-"+side+"-color:"+c, "border-"+side+"-style:"+s, "border-"+side+"-width:"+w)
		}
		return strings.Join(out, "; ")
	}
	tests := []struct{ in, want string }{
		{"margin: 1px", box("margin-%s", "1px", "1px", "1px", "1px")},
		{"margin: 1px 2px", box("margin-%s", "1px", "2px", "1px", "2px")},
		{"margin: 1px 2px 3px", box("margin-%s", "1px", "2px", "3px", "2px")},
		{"margin: 1px 2px 3px 4px", box("margin-%s", "1px", "2px", "3px", "4px")},
		{"margin: 0 AUTO", box("margin-%s", "0", "auto", "0", "auto")},
		{"margin: calc(1px + 2px) -3em", box("margin-%s", "calc(1px + 2px)", "-3em", "calc(1px + 2px)", "-3em")},
		{"margin: inherit", box("margin-%s", "inherit", "inherit", "inherit", "inherit")},
		{"margin: 1px 2px 3px 4px 5px", ""},
		{"margin: 1px !important", box("margin-%s", "1px!", "1px!", "1px!", "1px!")},
		{"padding: 1em 2em", box("padding-%s", "1em", "2em", "1em", "2em")},
		{"padding-left: 3px", "padding-left:3px"},
		{"margin: 1px 5dvw", ""},
		{"padding: calc(1px + 2svh)", ""},
		{"border: 2lh solid red", ""},
		{"font: 12qem serif", ""},
		// QtWebKit takes only the weights 100 to 900 in steps of 100.
		{"font-weight: 600", "font-weight:600"},
		{"font-weight: BOLDER", "font-weight:bolder"},
		{"font-weight: 650", ""},
		{"font-weight: 1000", ""},
		{"font-weight: 50", ""},
		{"font-weight: 600.5", ""},
		{"font-weight: heavy", ""},
		{"font-weight: 12px", ""},
		{"font-weight: calc(300 * 2)", "font-weight:calc(300 * 2)"},
		{"font: 650 12px serif", ""},

		{"border: 1px solid red", borderAll("1px", "solid", "red")},
		{"border: solid", borderAll("medium", "solid", "currentcolor")},
		{"border: RED dashed THICK", borderAll("thick", "dashed", "red")},
		{"border: 2px rgb(1, 2, 3)", borderAll("2px", "none", "rgb(1, 2, 3)")},
		{"border: none", borderAll("medium", "none", "currentcolor")},
		{"border: 0", borderAll("0", "none", "currentcolor")},
		{"border: initial", borderAll("initial", "initial", "initial")},
		{"border: 1px solid red blue", ""},
		{"border: 1px 2px solid", ""},
		{"border-top: 3px dotted #FFF", "border-top-color:#fff; border-top-style:dotted; border-top-width:3px"},
		{"border-left: .5em double", "border-left-color:currentcolor; border-left-style:double; border-left-width:.5em"},
		{"border-bottom: inherit", "border-bottom-color:inherit; border-bottom-style:inherit; border-bottom-width:inherit"},
		{"border-width: 1px 2px", box("border-%s-width", "1px", "2px", "1px", "2px")},
		{"border-width: thin", box("border-%s-width", "thin", "thin", "thin", "thin")},
		{"border-style: solid dashed dotted", box("border-%s-style", "solid", "dashed", "dotted", "dashed")},
		{"border-color: red green blue black", box("border-%s-color", "red", "green", "blue", "black")},
		{"border-right-color: Red", "border-right-color:red"},

		{"border-radius: 5px", "border-bottom-left-radius:5px; border-bottom-right-radius:5px; border-top-left-radius:5px; border-top-right-radius:5px"},
		{"border-radius: 1px 2px", "border-bottom-left-radius:2px; border-bottom-right-radius:1px; border-top-left-radius:1px; border-top-right-radius:2px"},
		{"border-radius: 1px 2px 3px", "border-bottom-left-radius:2px; border-bottom-right-radius:3px; border-top-left-radius:1px; border-top-right-radius:2px"},
		{"border-radius: 1px 2px 3px 4px / 9px 8px", "border-bottom-left-radius:4px; border-bottom-right-radius:3px; border-top-left-radius:1px; border-top-right-radius:2px"},
		{"border-top-left-radius: 4px 8px", "border-top-left-radius:4px"},
		{"-webkit-border-radius: 50%", "border-bottom-left-radius:50%; border-bottom-right-radius:50%; border-top-left-radius:50%; border-top-right-radius:50%"},

		{"font: 12px Arial", "font-family:arial; font-size:12px; font-style:normal; font-variant:normal; font-weight:normal; line-height:normal"},
		{
			`font: italic small-caps bold 12px/1.5 "Helvetica Neue", Arial, sans-serif`,
			`font-family:"Helvetica Neue", arial, sans-serif; font-size:12px; font-style:italic; font-variant:small-caps; font-weight:bold; line-height:1.5`,
		},
		{"font: 700 1.2em / 20px Times New Roman", "font-family:times new roman; font-size:1.2em; font-style:normal; font-variant:normal; font-weight:700; line-height:20px"},
		{"font: normal normal 400 condensed large serif", "font-family:serif; font-size:large; font-style:normal; font-variant:normal; font-weight:400; line-height:normal"},
		{"font: oblique 80% monospace", "font-family:monospace; font-size:80%; font-style:oblique; font-variant:normal; font-weight:normal; line-height:normal"},
		{"font: inherit", "font-family:inherit; font-size:inherit; font-style:inherit; font-variant:inherit; font-weight:inherit; line-height:inherit"},
		{"font: 12px", ""},
		{"font: bold", ""},
		{"font: bold Arial", ""},
		{"font: menu", ""},

		{"background: red", "background-color:red; background-image:none; background-position:0% 0%; background-repeat:repeat; background-size:auto"},
		{"background: none", "background-color:transparent; background-image:none; background-position:0% 0%; background-repeat:repeat; background-size:auto"},
		{
			"background: #FFF url(a.png) no-repeat center top",
			`background-color:#fff; background-image:url("a.png"); background-position:center top; background-repeat:no-repeat; background-size:auto`,
		},
		{
			"background: url('a b.png') 10px 20% / cover repeat-x fixed rgba(0, 0, 0, .5)",
			`background-color:rgba(0, 0, 0, .5); background-image:url("a b.png"); background-position:10px 20%; background-repeat:repeat-x; background-size:cover`,
		},
		{"background: left/50% auto no-repeat", "background-color:transparent; background-image:none; background-position:left; background-repeat:no-repeat; background-size:50% auto"},
		{
			"background: linear-gradient(to right, red, blue)",
			"background-color:transparent; background-image:linear-gradient(to right, red, blue); background-position:0% 0%; background-repeat:repeat; background-size:auto",
		},
		{
			"background: url(top.png) no-repeat, url(bottom.png) blue",
			`background-color:blue; background-image:url("top.png"); background-position:0% 0%; background-repeat:no-repeat; background-size:auto`,
		},
		{"background: transparent", "background-color:transparent; background-image:none; background-position:0% 0%; background-repeat:repeat; background-size:auto"},
		{"background: inherit", "background-color:inherit; background-image:inherit; background-position:inherit; background-repeat:inherit; background-size:inherit"},
		{"background: red blue", ""},
		{"background-color: Blue", "background-color:blue"},

		{"list-style: square", "list-style-image:none; list-style-position:outside; list-style-type:square"},
		{"list-style: none", "list-style-image:none; list-style-position:outside; list-style-type:none"},
		{"list-style: inside", "list-style-image:none; list-style-position:inside; list-style-type:disc"},
		{"list-style: lower-roman inside url(dot.gif)", `list-style-image:url("dot.gif"); list-style-position:inside; list-style-type:lower-roman`},
		{"list-style: none inside", "list-style-image:none; list-style-position:inside; list-style-type:none"},
		{"list-style: initial", "list-style-image:initial; list-style-position:initial; list-style-type:initial"},

		{"text-decoration: underline", "text-decoration-line:underline"},
		{"text-decoration: none", "text-decoration-line:none"},
		{"text-decoration: underline overline", "text-decoration-line:underline overline"},
		{"text-decoration: line-through dotted red", "text-decoration-line:line-through"},
		{"text-decoration: wavy blue", "text-decoration-line:none"},
		{"text-decoration: inherit", "text-decoration-line:inherit"},
		{"text-decoration-line: Underline LINE-THROUGH", "text-decoration-line:underline line-through"},

		{"overflow: hidden", "overflow-x:hidden; overflow-y:hidden"},
		{"overflow: hidden auto", "overflow-x:hidden; overflow-y:auto"},
		{"overflow-x: scroll", "overflow-x:scroll"},
		{"outline: 1px solid red", ""},

		{"break-before: page", "page-break-before:always"},
		{"break-before: always", "page-break-before:always"},
		{"break-after: left", "page-break-after:always"},
		{"break-after: right", "page-break-after:always"},
		{"break-after: column", ""},
		{"break-before: auto", "page-break-before:auto"},
		{"break-inside: avoid", "page-break-inside:avoid"},
		{"break-inside: avoid-page", "page-break-inside:avoid"},
		{"break-inside: avoid-column", ""},
		{"break-inside: always", ""},
		{"break-after: foo", ""},
		{"page-break-inside: avoid; break-inside: avoid-column", "page-break-inside:avoid"},
		{"page-break-before: always; break-before: column", "page-break-before:always"},
		{"overflow: hidden auto scroll", ""},
		{"border-top-left-radius: 4px 8px; border-top-right-radius: /**/", "border-top-left-radius:4px"},
		{"break-inside: auto", "page-break-inside:auto"},
		{"page-break-before: always", "page-break-before:always"},

		{"border-spacing: 2px 4px", "border-spacing:2px 4px"},
		{"border-spacing: 3px", "border-spacing:3px"},
		{"border-collapse: COLLAPSE", "border-collapse:collapse"},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, fmtDecls(ParseDeclarations(tt.in, "")), "%s", tt.in)
	}
}

func TestDeclarationsAndValues(t *testing.T) {
	const base = "http://ex.com/css/main.css"
	tests := []struct{ in, base, want string }{
		{"COLOR:  RED ;", "", "color:red"},
		{"color:red;;; width : 10px", "", "color:red; width:10px"},
		{"color: red; garbage; : x; 5px; width: 10px", "", "color:red; width:10px"},
		{"color: red !important; width: 1px ! IMPORTANT", "", "color:red!; width:1px!"},
		{"color: red /* c: d; */; /* x */ width: 1px", "", "color:red; width:1px"},
		{"width: CALC( 100%  -\n\t10PX )", "", "width:calc( 100% - 10px )"},
		{`font-family: "Times New Roman" ,  Arial`, "", `font-family:"Times New Roman" , arial`},
		{`font-family: 'Courier New', Monospace`, "", `font-family:"Courier New", monospace`},
		{`content: "a;b}c:d"; color: red`, "", `color:red; content:"a;b}c:d"`},
		{`content: 'It\'s "x"'`, "", `content:"It's \"x\""`},
		{`content: "\201C \A9 x\41"`, "", `content:"“©xA"`},
		{`content: "A  B" attr(TITLE)`, "", `content:"A  B" attr(title)`},
		{"--empty:; --x: { a }; --2: 1px", "", "--2:1px; --empty:"},
		{"-webkit-box-sizing: border-box; -webkit-line-clamp: 2", "", "-webkit-line-clamp:2; box-sizing:border-box"},
		{"color: {red}; width: 1px", "", "width:1px"},
		{"color: {red; x: y}; width: 1px", "", "width:1px"},
		{"x:(}); color:red", "", "color:red; x:(})"},
		{"a:(;); b:[;]; c: f(;)", "", "a:(;); b:[;]; c:f(;)"},
		{"/* n */ width /* m */: 1px", "", "width:1px"},
		{"wid th: 1px; 5: 1px; w\\49 dth: 2px", "", "width:2px"},
		{"color: red ! /* c */ important", "", "color:red!"},
		{"content: '!important'", "", `content:"!important"`},
		{"transform: f(1px !important)", "", "transform:f(1px !important)"},
		{"color: VAR(--Main-Color)", "", "color:var(--Main-Color)"},
		{"color: #ABC", "", "color:#abc"},
		{"content: \"a \\\r\nb\"; color: red;\r\nwidth: 5px", "", `color:red; content:"a b"; width:5px`},
		{"content: \"a \\\rb\\\fc\"; color: red", "", `color:red; content:"a bc"`},
		{"x: 12px/*c*/serif; y: 1px/**/2px", "", "x:12px serif; y:1px 2px"},
		{"x: calc(1px/**/+/**/2px); y: a/**/(b)", "", "x:calc(1px+ 2px); y:a (b)"},
		{`content: "a\c b\d c"`, "", `content:"a\c b\d c"`},
		{"width: 10px; width: 100dvw", "", "width:10px"},
		{"width: 10px; width: calc(100dvw - 1px)", "", "width:10px"},
		{"height: 5px; height: 'x'; height: #123; height: 1px 2px; height: url(a)", "", "height:5px"},
		{"width: 10px; width: banana; margin-top: thick; padding-left: auto", "", "width:10px"},
		{
			"border-top-width: THIN; vertical-align: middle; top: auto; max-height: none; letter-spacing: normal", "",
			"border-top-width:thin; letter-spacing:normal; max-height:none; top:auto; vertical-align:middle",
		},
		{
			"width: 1Q; height: 2VMIN; margin-top: -webkit-calc(1px + 1em); max-width: none", "",
			"height:2vmin; margin-top:-webkit-calc(1px + 1em); max-width:none; width:1q",
		},
		{
			"width: var(--w); height: inherit; line-height: 1.5; font-size: larger", "",
			"font-size:larger; height:inherit; line-height:1.5; width:var(--w)",
		},
		{"color:", "", ""},
		{"", "", ""},

		{"background-image: URL( 'img/a.png' )", base, `background-image:url("http://ex.com/css/img/a.png")`},
		{"background-image: url(../A.png)", base, `background-image:url("http://ex.com/A.png")`},
		{`background-image: url("/abs/a.png")`, base, `background-image:url("http://ex.com/abs/a.png")`},
		{"background-image: url(//cdn.com/a.png)", "https://ex.com/x/", `background-image:url("https://cdn.com/a.png")`},
		{"background-image: url(https://Other.com/A.png)", base, `background-image:url("https://Other.com/A.png")`},
		{"background-image: url(data:image/png;base64,AbC=)", base, `background-image:url("data:image/png;base64,AbC=")`},
		{"background-image: url(Img/a.png)", "", `background-image:url("Img/a.png")`},
		{"background-image: url(a.png)", "/var/www/site/index.html", `background-image:url("/var/www/site/a.png")`},
		{"background-image: url(a.png)", "file:///var/www/index.html", `background-image:url("file:///var/www/a.png")`},
		{"list-style-image: url(x\\)y.png)", "", `list-style-image:url("x)y.png")`},
		{`fill: url("#a)b")`, "", `fill:url("#a)b")`},
		{`fill: url( "a" junk )`, "", `fill:url("a")`},
		{"background-image: url(a b.png)", "", `background-image:url("a b.png")`},
		{"background-image: url(/*x*/a.png)", "", `background-image:url("/*x*/a.png")`},
		{"background: url(a.png) no-repeat", base, `background-color:transparent; background-image:url("http://ex.com/css/a.png"); background-position:0% 0%; background-repeat:no-repeat; background-size:auto`},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, fmtDecls(ParseDeclarations(tt.in, tt.base)), "%s (base %q)", tt.in, tt.base)
	}
}

func TestInvalidSelectorsDropRule(t *testing.T) {
	for _, sel := range []string{
		"p:unknown", "p::first-line", "p:first-letter", "p::selection", "p >", "> p", "p..a", "p[", "p[a=]",
		"p[=a]", "p:nth-child(foo)", "p:nth-child()", ":not(p, div)", "p:not()", ":not(:not(p))", "a|b", "#", ".5", "p:",
		"p, :bogus", "p,", ",p", "p::before span", "p:before.x", "p:first-child()", "p:not(a b)", "p % q", "",
	} {
		s := Parse(sel+" { color: red }", Options{})
		assert.Empty(t, s.rules, "selector %q should invalidate its rule", sel)
	}
}

func TestSpecificity(t *testing.T) {
	tests := []struct {
		sel     string
		a, b, c uint32
	}{
		{"*", 0, 0, 0},
		{"li", 0, 0, 1},
		{"ul li", 0, 0, 2},
		{"ul ol+li", 0, 0, 3},
		{"h1 + *[rel=up]", 0, 1, 1},
		{"ul ol li.red", 0, 1, 3},
		{"li.red.level", 0, 2, 1},
		{"#x34y", 1, 0, 0},
		{"#s12:not(foo)", 1, 0, 1},
		{":not(.a)", 0, 1, 0},
		{"a:hover", 0, 1, 1},
		{"li:nth-child(2n+1)", 0, 1, 1},
		{"p::before", 0, 0, 2},
		{"div#a.b.c[d] > p:first-child", 1, 4, 2},
	}
	for _, tt := range tests {
		sel, ok := parseSelector(tt.sel)
		if !assert.True(t, ok, "%q did not parse", tt.sel) {
			continue
		}
		assert.Equal(t, tt.a<<20|tt.b<<10|tt.c, sel.spec, "%q specificity", tt.sel)
	}
}

// An id selector and an unquoted attribute value must be identifiers, as in
// CSS and the WebKit of wkhtmltopdf, which drops the rule otherwise.
func TestSelectorIdentifiers(t *testing.T) {
	for _, s := range []string{"#1a", "td[colspan=2]", "a[x=-1]", "#", "p:not(a", "a[x='y'"} {
		_, ok := parseSelector(s)
		assert.False(t, ok, "%q should be invalid", s)
	}
	for _, s := range []string{"#a1", `#\31 a`, "td[colspan='2']", "a[x=-y]", "#-a", `a[x="a]b"]`, `p:not([x=")"])`} {
		_, ok := parseSelector(s)
		assert.True(t, ok, "%q should be valid", s)
	}
}

// :not() takes one simple selector; QtWebKit drops a rule with more.
func TestNotTakesASimpleSelector(t *testing.T) {
	for _, s := range []string{"p:not(.a.b)", "p:not(div.a)", "p:not(#a#a)", "p:not(a[href])", "p:not(.a:first-child)"} {
		_, ok := parseSelector(s)
		assert.False(t, ok, "%q should be invalid", s)
	}
	for _, s := range []string{"p:not(div)", "p:not(*)", "p:not(*.a)", "p:not([x])", "p:not(:first-child)", "p:not(#a)"} {
		_, ok := parseSelector(s)
		assert.True(t, ok, "%q should be valid", s)
	}
}

func TestAttributeValueFolding(t *testing.T) {
	tests := []struct {
		sel, val string
		fold     bool
	}{
		{"[lang|=EN]", "en", true},
		{"[rel=NoFollow]", "nofollow", true},
		{"[target=_Blank]", "_blank", true},
		{"[data-k=K]", "K", false},
		{"[data-k=\"\u212a\" i]", "\u212a", true},
		{"[title=Ab]", "Ab", false},
	}
	for _, tt := range tests {
		sel, ok := parseSelector(tt.sel)
		require.True(t, ok, tt.sel)
		require.Len(t, sel.parts[0].attrs, 1, tt.sel)
		a := sel.parts[0].attrs[0]
		assert.Equal(t, tt.val, a.val, tt.sel)
		assert.Equal(t, tt.fold, a.fold, tt.sel)
	}
}

// A '}' inside () or [] does not end a rule's block, in a sheet as in a
// style attribute.
func TestBlockNesting(t *testing.T) {
	s := Parse("p{x:(}); color:red} q{color:blue} r[a='}']{color:green}", Options{})
	got := make([]string, 0, len(s.rules))
	for _, r := range s.rules {
		got = append(got, fmtDecls(r.decls))
	}
	assert.Equal(t, []string{"color:red; x:(})", "color:blue", "color:green"}, got)
	assert.Equal(t, "color:red; x:(})", fmtDecls(ParseDeclarations("x:(}); color:red", "")))
}

// A CR LF after a backslash in a string is one line continuation, so it
// neither ends the string nor swallows the rules after it.
func TestSheetNewlines(t *testing.T) {
	for _, nl := range []string{"\n", "\r\n", "\r", "\f"} {
		s := Parse("p { content: \"long \\"+nl+"text\"; color: red }"+nl+"q { width: 5px }"+nl, Options{})
		got := make([]string, 0, len(s.rules))
		for _, r := range s.rules {
			got = append(got, fmtDecls(r.decls))
		}
		assert.Equal(t, []string{`color:red; content:"long text"`, "width:5px"}, got, "newline %q", nl)
	}
}

func TestImports(t *testing.T) {
	s := Parse(`
		@charset "utf-8";
		@import "a.css";
		@import 'b.css' screen;
		@import url(c.css);
		@import url("d.css") print;
		@import URL( '../e.css' ) screen and (min-width: 100px), print;
		@import url(f.css) (max-width: 100px);
		@import "https://other.com/g.css" all;
		@import;
		@import foo;
		@import "h.css" { }
		p { color: red }
		@import "late.css";
	`, Options{Media: "screen", ViewportWidth: 800, BaseURL: "http://ex.com/css/main.css"})
	want := []string{
		"http://ex.com/css/a.css", "http://ex.com/css/b.css", "http://ex.com/css/c.css",
		"http://ex.com/e.css", "https://other.com/g.css",
	}
	assert.Equal(t, want, s.Imports, "Imports (none after a rule)")
	assert.Len(t, s.rules, 1)
	s = Parse(`@import "a.css"; @media screen { @import "b.css"; p { color: red } } @import "c.css";`, Options{Media: "screen"})
	assert.Equal(t, []string{"a.css"}, s.Imports, "no @import inside @media or after a block")
	assert.Equal(t, []string{"a.css", "b/c.css"}, Parse(`@import "a.css"; @import url(b/c.css)`, Options{}).Imports, "unresolved Imports")
}

func TestFontFaces(t *testing.T) {
	s := Parse(`
		@font-face {
			font-family: "My Font";
			src: url(my.eot);
			src: url(my.eot?#iefix) format("embedded-opentype"),
			     url(my.woff2) format("woff2"),
			     url('my.woff') format('woff'),
			     local("My Font"),
			     url(fonts/my.ttf) format("truetype"),
			     url("my.otf")format("OpenType"),
			     url(my.svg#f) format("svg"),
			     url(/abs/plain);
			font-weight: bold;
			font-style: italic;
		}
		@font-face { font-family: Plain  Name; src: url(https://cdn.com/p.ttf); font-weight: 400; font-style: normal }
		@font-face { font-family: heavy; src: url(h.ttf); font-weight: 600 }
		@font-face { font-family: light; src: url(l.ttf); font-weight: 500; font-style: oblique 10deg }
		@font-face { font-family: woffonly; src: url(w.woff) format("woff") }
		@font-face { src: url(nofamily.ttf) }
		@font-face { font-family: Lato; font-weight: 300; src: local('Lato Light'), url(lato.woff2) format('woff2') }
		@font-face { font-family: badfirst; src: url(b.eot) format('embedded-opentype'), local(B), url(b.ttf) }
		@media print { @font-face { font-family: printonly; src: url(p.ttf) } }
		@media screen { @font-face { font-family: screenonly; src: url(s.ttf) } }
	`, Options{Media: "screen", BaseURL: "http://ex.com/css/main.css"})
	want := []FontFace{
		{Family: "My Font", Italic: true, MinWeight: 700, MaxWeight: 700, Sources: []string{
			"http://ex.com/css/my.woff2", "http://ex.com/css/my.woff",
			"http://ex.com/css/fonts/my.ttf", "http://ex.com/css/my.otf", "http://ex.com/abs/plain",
		}},
		{Family: "Plain Name", MinWeight: 400, MaxWeight: 400, Sources: []string{"https://cdn.com/p.ttf"}},
		{Family: "heavy", MinWeight: 600, MaxWeight: 600, Sources: []string{"http://ex.com/css/h.ttf"}},
		{Family: "light", Italic: true, MinWeight: 500, MaxWeight: 500, Sources: []string{"http://ex.com/css/l.ttf"}},
		{Family: "woffonly", MinWeight: 400, MaxWeight: 400, Sources: []string{"http://ex.com/css/w.woff"}},
		{Family: "Lato", MinWeight: 300, MaxWeight: 300, Local: true},
		{Family: "badfirst", MinWeight: 400, MaxWeight: 400, Local: true},
		{Family: "screenonly", MinWeight: 400, MaxWeight: 400, Sources: []string{"http://ex.com/css/s.ttf"}},
	}
	assert.Equal(t, want, s.FontFaces)
}
