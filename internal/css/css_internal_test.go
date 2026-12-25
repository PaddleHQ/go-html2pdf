package css

import (
	"fmt"
	"math/rand"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/PaddleHQ/go-html2pdf/internal/dom"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fmtDecls renders declarations as "name:value" pairs sorted by name; an
// important declaration gets a trailing "!".
func fmtDecls(ds []Declaration) string {
	out := make([]string, 0, len(ds))
	for _, d := range ds {
		s := d.Name + ":" + d.Value.s
		if d.Pending != nil {
			s += " (pending " + d.Pending.Prop + ")"
		}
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
		{"color: var(--x); width: 1px; --x: 3px", "", "--x:3px; color:var(--x) (pending color); width:1px"},
		{"--Main-Color: Red; color: VAR(--Main-Color)", "", "--Main-Color:red; color:var(--Main-Color) (pending color)"},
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
		{"color: VAR(--Main-Color)", "", "color:var(--Main-Color) (pending color)"},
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
			"font-size:larger; height:inherit; line-height:1.5; width:var(--w) (pending width)",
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

const fixture = `<html id=h><body id=body>
<div id=d1 class="a b" lang="en-US" data-x="foo bar">
  <p id=p1 class=a>one<b id=b1>b</b></p>
  <p id=p2>two <span id=s1 class=b>s</span><a id=a1 href="http://x/y.pdf">l</a><a id=a2>n</a></p>
  <ul id=u1><li id=l1>1</li><li id=l2 class=sel>2</li><li id=l3>3</li><li id=l4>4</li></ul>
  <p id=p3></p>
</div>
<div id=d2><input id=i1 type=checkbox checked><input id=i2 type=TEXT disabled><span id=s2 class="x:y">x</span></div>
</body></html>`

// matchIDs returns the ids of the fixture elements a selector matches.
func matchIDs(t *testing.T, doc *dom.Node, sel string) string {
	t.Helper()
	c := NewCascade()
	c.Add(Parse(sel+" { -x-test: yes }", Options{}), OriginAuthor)
	var ids []string
	doc.Walk(func(n *dom.Node) bool {
		if n.Type == dom.ElementNode && n.Attr("id") != "" && c.Compute(n).strs()["-x-test"] == "yes" {
			ids = append(ids, n.Attr("id"))
		}
		return true
	})
	return strings.Join(ids, " ")
}

func TestSelectors(t *testing.T) {
	doc := dom.Parse(fixture)
	const all = "h body d1 p1 b1 p2 s1 a1 a2 u1 l1 l2 l3 l4 p3 d2 i1 i2 s2"
	tests := []struct{ sel, want string }{
		{"*", all},
		{"p", "p1 p2 p3"},
		{"P", "p1 p2 p3"},
		{"UL LI", "l1 l2 l3 l4"},
		{".a", "d1 p1"},
		{".A", ""},
		{"p.a", "p1"},
		{".a.b", "d1"},
		{".b.a", "d1"},
		{"#p2", "p2"},
		{"#P2", ""},
		{"div#d1.a", "d1"},
		{"p#d1", ""},
		{"#p1#p2", ""},
		{`.x\:y`, "s2"},
		{`.x\3a y`, "s2"},

		{"[lang]", "d1"},
		{"[LANG]", "d1"},
		{"p[class]", "p1"},
		{`[data-x="foo bar"]`, "d1"},
		{`[data-x='foo bar']`, "d1"},
		{"[data-x=foo]", ""},
		{"[data-x~=bar]", "d1"},
		{"[data-x~=ba]", ""},
		{"[lang|=en]", "d1"},
		{"[lang|=e]", ""},
		{"[href^=http]", "a1"},
		{`[href$=".pdf"]`, "a1"},
		{`[href*="x/y"]`, "a1"},
		{`[href*="X/Y"]`, ""},
		{`[href*="X/Y" i]`, "a1"},
		{`[data-x="FOO BAR"i]`, "d1"},
		{"[type=text]", "i2"},
		{`[ type = "checkbox" ]`, "i1"},
		{`[class="x:y"]`, "s2"},
		{"input[type][disabled]", "i2"},

		{"div p", "p1 p2 p3"},
		{"body p", "p1 p2 p3"},
		{"html body div ul li", "l1 l2 l3 l4"},
		{"body > p", ""},
		{"div > p", "p1 p2 p3"},
		{"div>p", "p1 p2 p3"},
		{"div span", "s1 s2"},
		{"#d1 > p > span", "s1"},
		{"#d1 > span", ""},
		{"div *", "p1 b1 p2 s1 a1 a2 u1 l1 l2 l3 l4 p3 i1 i2 s2"},
		{"p + p", "p2"},
		{"p+ul", "u1"},
		{"p ~ p", "p2 p3"},
		{"li.sel ~ li", "l3 l4"},
		{"li.sel + li", "l3"},
		{"p + ul > li.sel", "l2"},
		{"div p ~ ul li + li", "l2 l3 l4"},
		{"p.a, #s1", "p1 s1"},
		{" p.a\n,\t#s1 ", "p1 s1"},

		{"li:first-child", "l1"},
		{"li:last-child", "l4"},
		{":only-child", "h b1"},
		{"li:nth-child(odd)", "l1 l3"},
		{"li:nth-child(EVEN)", "l2 l4"},
		{"li:nth-child(2n+1)", "l1 l3"},
		{"li:nth-child( 2n + 1 )", "l1 l3"},
		{"li:nth-child(n+3)", "l3 l4"},
		{"li:nth-child(-n+2)", "l1 l2"},
		{"li:nth-child(3)", "l3"},
		{"li:nth-child(n)", "l1 l2 l3 l4"},
		{"li:nth-child(0)", ""},
		{"li:nth-child(3n)", "l3"},
		{"li:nth-last-child(1)", "l4"},
		{"li:nth-last-child(2n)", "l1 l3"},
		{"p:first-of-type", "p1"},
		{"p:last-of-type", "p3"},
		{"p:nth-of-type(2)", "p2"},
		{"a:nth-of-type(2)", "a2"},
		{"p:nth-last-of-type(1)", "p3"},
		{"span:first-of-type", "s1 s2"},
		{"ul:only-of-type", "u1"},
		{"p:not(.a)", "p2 p3"},
		{"li:not(:first-child)", "l2 l3 l4"},
		{"li:not(.sel):not(:last-child)", "l1 l3"},
		{"div :not(li):not(p)", "b1 s1 a1 a2 u1 i1 i2 s2"},
		{":root", "h"},
		{"p:empty", "p3"},
		{":link", "a1"},
		{"a:any-link", "a1"},
		{":checked", "i1"},
		{":disabled", "i2"},
		{"input:enabled", "i1"},
		{"a:hover", ""},
		{"a:visited", ""},
		{"a:active", ""},
		{":focus", ""},
		{":target", ""},
		{"a:not(:hover)", "a1 a2"},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, matchIDs(t, doc, tt.sel), "%q matched", tt.sel)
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

// legacyDisplay names Computed.LegacyDisplay in property-keyed test tables.
const legacyDisplay = "(legacy display)"

// prop returns the cascaded value of name in r, or r.LegacyDisplay.
func prop(r *Computed, name string) string {
	if name == legacyDisplay {
		return r.LegacyDisplay
	}
	return r.strs()[name]
}

// computeT parses html, applies the author sheet and returns the cascaded
// style of the element with id "t".
func computeT(t *testing.T, html, author string) *Computed {
	t.Helper()
	c := NewCascade()
	c.Add(DefaultUA(), OriginUA)
	c.Add(Parse(author, Options{Media: "screen", ViewportWidth: 800}), OriginAuthor)
	return c.Compute(findID(t, dom.Parse(html), "t"))
}

func findID(t *testing.T, doc *dom.Node, id string) *dom.Node {
	t.Helper()
	var found *dom.Node
	doc.Walk(func(n *dom.Node) bool {
		if found == nil && n.Type == dom.ElementNode && n.Attr("id") == id {
			found = n
		}
		return found == nil
	})
	require.NotNil(t, found, "no element with id %q", id)
	return found
}

func TestCascade(t *testing.T) {
	tests := []struct {
		name, html, css, prop, want string
	}{
		{"source order", `<p id=t>`, `p{color:red} p{color:blue}`, "color", "blue"},
		{"id beats type", `<p id=t>`, `#t{color:red} p{color:blue}`, "color", "red"},
		{"class beats type", `<p id=t class=c>`, `.c{color:red} p{color:blue}`, "color", "red"},
		{"id beats classes", `<p id=t class="c d">`, `#t{color:red} p.c.d{color:blue}`, "color", "red"},
		{"two types beat one", `<div><p id=t></div>`, `div p{color:red} p{color:blue}`, "color", "red"},
		{"later declaration in rule", `<p id=t>`, `p{color:red; color:blue}`, "color", "blue"},
		{"legacy display in rule", `<p id=t>`, `p{display:-webkit-box; display:flex}`, legacyDisplay, "-webkit-box"},
		{"legacy display across rules", `<p id=t>`, `#t{display:-webkit-box} p{display:block} p{display:flex}`, legacyDisplay, "-webkit-box"},
		{"legacy display overridden", `<p id=t>`, `p{display:-webkit-box; display:block; display:flex}`, legacyDisplay, "block"},
		{"legacy display not settable", `<p id=t>`, `p{-html2pdf-legacy-display:table}`, legacyDisplay, "block"},
		{"legacy display ignores var", `<p id=t>`, `p{display:-webkit-box; display:var(--d)}`, legacyDisplay, "-webkit-box"},
		{"important beats specificity", `<p id=t>`, `p{color:red !important} #t{color:blue}`, "color", "red"},
		{"important specificity", `<p id=t>`, `#t{color:red !important} p{color:blue !important}`, "color", "red"},
		{"important in same rule", `<p id=t>`, `p{color:red !important; color:blue}`, "color", "red"},
		{"inline beats id", `<p id=t style="color: GREEN">`, `#t{color:red}`, "color", "green"},
		{"author important beats inline", `<p id=t style="color:green">`, `p{color:red!important}`, "color", "red"},
		{"inline important beats author important", `<p id=t style="color:green !important">`, `#t{color:red!important}`, "color", "green"},
		{"inline shorthand", `<p id=t style="margin: 0 auto">`, ``, "margin-left", "auto"},
		{"inline shorthand overrides longhand", `<p id=t style="margin: 0">`, `#t{margin-top:5px}`, "margin-top", "0"},
		{"longhand after shorthand", `<p id=t>`, `p{margin:0; margin-top:5px}`, "margin-top", "5px"},
		{"shorthand after longhand", `<p id=t>`, `p{margin-top:5px; margin:0}`, "margin-top", "0"},
		{"ua default", `<p id=t>`, ``, "margin-top", "1__qem"},
		{"author beats ua", `<p id=t>`, `*{margin-top:0}`, "margin-top", "0"},
		{"inherit passed through", `<p id=t>`, `p{color:INHERIT; display:initial}`, "color", "inherit"},
		{"initial passed through", `<p id=t>`, `p{color:INHERIT; display:initial}`, "display", "initial"},
		{"undeclared absent", `<p id=t>`, `p{color:red}`, "width", ""},
		{"invalid shorthand keeps earlier", `<p id=t>`, `p{margin:1px; margin: 1px 2px 3px 4px 5px}`, "margin-top", "1px"},

		{"hint width", `<table><tr><td id=t width=50>`, ``, "width", "50px"},
		{"hint width percent", `<table id=t width="80%">`, ``, "width", "80%"},
		{"hint height", `<img id=t height=" 12.5 ">`, ``, "height", "12.5px"},
		{"hint width of col", `<table><col id=t width=50>`, ``, "width", "50px"},
		{"hint width of colgroup", `<table><colgroup id=t width="20%">`, ``, "width", "20%"},
		{"hint relative width ignored", `<table><col id=t width="2*">`, ``, "width", ""},
		{"hint ignored on other tags", `<div id=t width=50>`, ``, "width", ""},
		{"hint garbage ignored", `<img id=t width=abc>`, ``, "width", ""},
		{"author beats hint", `<table><tr><td id=t width=50>`, `td{width:10px}`, "width", "10px"},
		{"universal author beats hint", `<img id=t width=50>`, `*{width:auto}`, "width", "auto"},
		{"hint beats ua", `<table><tr><th id=t align=left>`, ``, "text-align", "-webkit-left"},
		{"bgcolor", `<table><tr><td id=t bgcolor=FF0000>`, ``, "background-color", "#ff0000"},
		{"bgcolor name", `<body id=t bgcolor=Silver text="#123">`, ``, "background-color", "silver"},
		{"body text", `<body id=t bgcolor=Silver text="#123">`, ``, "color", "#123"},
		{"align div", `<div id=t align=CENTER>`, ``, "text-align", "-webkit-center"},
		{"align p justify", `<p id=t align=justify>`, ``, "text-align", "justify"},
		{"body marginwidth", `<body id=t marginwidth=0 topmargin=3>`, ``, "margin-right", "0px"},
		{"body topmargin", `<body id=t marginwidth=0 topmargin=3>`, ``, "margin-top", "3px"},
		{"body leftmargin only left", `<body id=t leftmargin=4>`, ``, "margin-right", "8px"},
		{"img border", `<img id=t border=2>`, ``, "border-left-style", "solid"},
		{"img hspace", `<img id=t hspace=5>`, ``, "margin-right", "5px"},
		{"img vspace", `<img id=t vspace=6>`, ``, "margin-bottom", "6px"},
		{"cell width 0 ignored", `<table><tr><td id=t width=0>`, ``, "width", ""},
		{"cell height 0 ignored", `<table><tr><td id=t height="0%">`, ``, "height", ""},
		{"cell width 1 kept", `<table><tr><td id=t width=1>`, ``, "width", "1px"},
		{"img width 0 kept", `<img id=t width=0>`, ``, "width", "0px"},
		{"align table center", `<table id=t align=center>`, ``, "margin-left", "auto"},
		{"align table right", `<table id=t align=right>`, ``, "float", "right"},
		{"align img left", `<img id=t align=left>`, ``, "float", "left"},
		{"valign", `<table><tr><td id=t valign=top>`, ``, "vertical-align", "top"},
		{"valign row", `<table><tr id=t valign=bottom><td>`, ``, "vertical-align", "bottom"},
		{"nowrap", `<table><tr><td id=t nowrap>`, ``, "white-space", "nowrap"},
		{"table border width", `<table id=t border=3>`, ``, "border-left-width", "3px"},
		{"table border style", `<table id=t border=3>`, ``, "border-top-style", "solid"},
		{"table border valueless", `<table id=t border>`, ``, "border-top-width", "1px"},
		{"table border zero", `<table id=t border=0>`, ``, "border-top-width", ""},
		{"cell border", `<table border=3><tr><td id=t>`, ``, "border-bottom-width", "1px"},
		{"cell border style", `<table border=3><thead><tr><th id=t>`, ``, "border-bottom-style", "solid"},
		{"cell border color", `<table border=3><tr><td id=t>`, ``, "border-right-color", "gray"},
		{"cell no border", `<table><tr><td id=t>`, ``, "border-bottom-width", ""},
		{"nested table cell ignores outer border", `<table border=1><tr><td><table><tr><td id=t>`, ``, "border-top-style", ""},
		{"cellspacing", `<table id=t cellspacing=0>`, ``, "border-spacing", "0px"},
		{"cellpadding", `<table cellpadding=7><tr><td id=t>`, ``, "padding-left", "7px"},
		{"cellpadding default", `<table><tr><td id=t>`, ``, "padding-left", "1px"},
		{"font color", `<font id=t color=red face="Arial, Helvetica" size=5>`, ``, "color", "red"},
		{"font face", `<font id=t color=red face="Arial, Helvetica" size=5>`, ``, "font-family", "arial, helvetica"},
		{"font size", `<font id=t size=5>`, ``, "font-size", "24px"},
		{"font size 1", `<font id=t size=1>`, ``, "font-size", "10px"},
		{"font size relative", `<font id=t size=+1>`, ``, "font-size", "18px"},
		{"font size negative", `<font id=t size=-1>`, ``, "font-size", "13px"},
		{"font size clamped", `<font id=t size=+9>`, ``, "font-size", "48px"},
		{"hidden", `<div id=t hidden>`, ``, "display", "none"},
		{"hidden overridable", `<div id=t hidden>`, `div{display:block}`, "display", "block"},
		{"colspan is not style", `<table><tr><td id=t colspan=2 rowspan=3>`, ``, "colspan", ""},
		{"ol type", `<ol id=t type=A>`, ``, "list-style-type", "upper-alpha"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, prop(computeT(t, tt.html, tt.css), tt.prop), "%s", tt.prop)
		})
	}
}

func TestCascadeOrigins(t *testing.T) {
	type sheet struct {
		css    string
		origin Origin
	}
	tests := []struct {
		name   string
		html   string
		sheets []sheet
		prop   string
		want   string
	}{
		{"author beats user", `<p id=t>`, []sheet{{`p{color:blue}`, OriginAuthor}, {`#t{color:red}`, OriginUser}}, "color", "blue"},
		{"user beats ua", `<p id=t>`, []sheet{{`#t{color:red}`, OriginUA}, {`p{color:blue}`, OriginUser}}, "color", "blue"},
		{"hint beats user", `<table id=t cellspacing=5>`, []sheet{{`#t{border-spacing:0}`, OriginUser}}, "border-spacing", "5px"},
		{"author beats hint", `<table id=t cellspacing=5>`, []sheet{{`table{border-spacing:1px}`, OriginAuthor}}, "border-spacing", "1px"},
		{
			"user important beats author important", `<p id=t style="color:green!important">`,
			[]sheet{{`p{color:red!important}`, OriginUser}, {`#t{color:blue!important}`, OriginAuthor}},
			"color", "red",
		},
		{
			"author important beats user normal", `<p id=t>`,
			[]sheet{{`p{color:blue!important}`, OriginAuthor}, {`#t{color:red}`, OriginUser}},
			"color", "blue",
		},
		{"hint beats user", `<img id=t width=50>`, []sheet{{`img{width:5px}`, OriginUser}}, "width", "50px"},
		{"hint beats ua", `<img id=t width=50>`, []sheet{{`#t{width:5px}`, OriginUA}}, "width", "50px"},
		{"later sheet wins tie", `<p id=t>`, []sheet{{`p{color:red}`, OriginAuthor}, {`p{color:blue}`, OriginAuthor}}, "color", "blue"},
		{"earlier sheet wins on specificity", `<p id=t>`, []sheet{{`#t{color:red}`, OriginAuthor}, {`p{color:blue}`, OriginAuthor}}, "color", "red"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := NewCascade()
			for _, s := range tt.sheets {
				c.Add(Parse(s.css, Options{}), s.origin)
			}
			assert.Equal(t, tt.want, c.Compute(findID(t, dom.Parse(tt.html), "t")).strs()[tt.prop], "%s", tt.prop)
		})
	}
}

func TestComputeNonElement(t *testing.T) {
	c := NewCascade()
	c.Add(DefaultUA(), OriginUA)
	c.Add(nil, OriginAuthor)
	assert.Equal(t, &Computed{}, c.Compute(dom.NewText("x")), "Compute(text)")
	assert.Equal(t, &Computed{}, c.Compute(nil), "Compute(nil)")
	assert.Nil(t, c.ComputePseudo(dom.NewText("x"), "before"), "ComputePseudo(text)")
}

func TestInlineBaseURL(t *testing.T) {
	doc := dom.Parse(`<p id=t style="background: url(img/a.png)">`)
	c := NewCascade()
	c.SetBaseURL("http://ex.com/dir/page.html")
	assert.Equal(t, `url("http://ex.com/dir/img/a.png")`, c.Compute(findID(t, doc, "t")).strs()["background-image"])
}

func TestComputePseudo(t *testing.T) {
	doc := dom.Parse(`<p id=t class=c>x</p><q id=q>y</q><div id=d></div>`)
	c := NewCascade()
	c.Add(DefaultUA(), OriginUA)
	c.Add(Parse(`
		p::before { content: "a"; color: red }
		p.c:before { content: "b" }
		#t::before { color: blue }
		p:after { color: red }
		div:first-child::after { content: "no" }
		div:last-child::after { content: 'yes' !important; margin: 1px }
		div::after { content: "later" }
		p::first-line { color: green }
	`, Options{}), OriginAuthor)
	p, q, d := findID(t, doc, "t"), findID(t, doc, "q"), findID(t, doc, "d")

	assert.Equal(t, &Computed{decls: map[string]Value{"content": {`"b"`}, "color": {"blue"}}}, c.ComputePseudo(p, "before"), "p::before")
	assert.Nil(t, c.ComputePseudo(p, "after"), "p::after without content")
	assert.Nil(t, c.ComputePseudo(p, "first-line"), "unsupported pseudo")
	assert.Equal(t, `"“"`, c.ComputePseudo(q, "before").strs()["content"], "q::before content")
	assert.Equal(t, `"”"`, c.ComputePseudo(q, "after").strs()["content"], "q::after content")
	assert.Nil(t, c.ComputePseudo(d, "before"), "div::before")
	after := c.ComputePseudo(d, "after").strs()
	assert.Equal(t, `"yes"`, after["content"], "div::after content")
	assert.Equal(t, "1px", after["margin-top"], "div::after margin-top")
	// Pseudo-element rules must not leak into the element itself.
	assert.Empty(t, c.Compute(p).strs()["color"], "p color")
}

func TestSheetParsing(t *testing.T) {
	tests := []struct {
		name, css, prop, want string
	}{
		{"comments", `/* a { */ p /* x */ { /* y */ color /* z */ : red /* } */ } /* unterminated`, "color", "red"},
		{"comment marker in string", `p { content: "/* not a comment */"; color: red }`, "content", `"/* not a comment */"`},
		{"comment marker in url", `p { background-image: url(http://x/*.png); color: red } /* c */`, "background-image", `url("http://x/*.png")`},
		{"string with braces", `p { content: "}{;" ; color: red } `, "color", "red"},
		{"selector string with brace", `p[title="{"] { color: blue } p { color: red }`, "color", "red"},
		{"cdo cdc", `<!-- p { color: red } -->`, "color", "red"},
		{"bom", "\xEF\xBB\xBFp { color: red }", "color", "red"},
		{"unclosed block at eof", `p { color: red`, "color", "red"},
		{"unclosed string at eof", `p { color: red; content: "abc`, "color", "red"},
		{"stray close brace", `} p { color: red }`, "color", "red"},
		{"invalid rule then valid", `p:bogus { color: blue } p { color: red }`, "color", "red"},
		{"bad declaration recovery", `p { color: red; width: ; 12px; height: 5px;; }`, "height", "5px"},
		{"garbage statement", `foo bar; baz { color: blue } p { color: red }`, "color", "red"},
		{"charset", `@charset "utf-8"; p { color: red }`, "color", "red"},
		{"page skipped", `@page :first { margin: 1cm; @top-left { content: "x" } } p { color: red }`, "color", "red"},
		{"page not applied", `p { color: red } @page { p { color: blue } }`, "color", "red"},
		{"keyframes skipped", `@keyframes x { from { color: blue } to { color: green } } p { color: red }`, "color", "red"},
		{"keyframes body not applied", `p { color: red } @-webkit-keyframes x { p { color: blue } }`, "color", "red"},
		{"supports skipped", `p { color: red } @supports (display: grid) { p { color: blue } }`, "color", "red"},
		{"unknown at-rule statement", `@foo bar "x;y" (a;b); p { color: red }`, "color", "red"},
		{"unknown at-rule block", `@foo { p { color: blue } } p { color: red }`, "color", "red"},
		{"namespace", `@namespace svg url(http://www.w3.org/2000/svg); p { color: red }`, "color", "red"},

		{"media match", `@media screen { p { color: red } }`, "color", "red"},
		{"media no match", `p { color: red } @media print { p { color: blue } }`, "color", "red"},
		{"media uppercase", `@MEDIA SCREEN { p { color: red } }`, "color", "red"},
		{"media width", `p { color: blue } @media (min-width: 600px) and (max-width: 50em) { p { color: red } }`, "color", "red"},
		{"media width no match", `p { color: red } @media (max-width: 600px) { p { color: blue } }`, "color", "red"},
		{"media nested", `@media screen { @media (min-width: 100px) { p { color: red } } }`, "color", "red"},
		{"media nested no match", `p { color: red } @media screen { @media print { p { color: blue } } }`, "color", "red"},
		{"media nested skip keeps parsing", `@media screen { @media print { p { color: blue } } p { color: red } }`, "color", "red"},
		{"rules after media", `@media print { p { color: blue } } p { color: red }`, "color", "red"},
		{"rules after unclosed nested rule", `@media screen { p { color: red }`, "color", "red"},
		{"media empty block", `@media screen {} p { color: red }`, "color", "red"},
		{"media garbage in block", `@media screen { foo } p { color: red }`, "color", "red"},
		{"font-face not a rule", `@font-face { font-family: x; src: url(x.ttf); color: blue } p { color: red }`, "color", "red"},
		{"selector list", `h1, p, div { color: red }`, "color", "red"},
		{"important", `p { color: red !important } p { color: blue }`, "color", "red"},
		{"escaped selector", `\70 { color: red }`, "color", "red"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := NewCascade()
			c.Add(Parse(tt.css, Options{Media: "screen", ViewportWidth: 800}), OriginAuthor)
			assert.Equal(t, tt.want, c.Compute(findID(t, dom.Parse(`<p id=t>`), "t")).strs()[tt.prop], "%s", tt.prop)
		})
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

func TestSheetURLResolution(t *testing.T) {
	c := NewCascade()
	c.SetBaseURL("http://page.com/doc/index.html")
	c.Add(Parse(`p { background: url(../img/bg.png) no-repeat; list-style-image: url( "dot.gif" ) }`,
		Options{BaseURL: "http://static.com/css/site.css"}), OriginAuthor)
	m := c.Compute(findID(t, dom.Parse(`<p id=t>`), "t")).strs()
	assert.Equal(t, `url("http://static.com/img/bg.png")`, m["background-image"], "background-image")
	assert.Equal(t, `url("http://static.com/css/dot.gif")`, m["list-style-image"], "list-style-image")
}

func TestDefaultUA(t *testing.T) {
	ua := DefaultUA()
	assert.Same(t, ua, DefaultUA(), "DefaultUA is not cached")
	tests := []struct {
		html, prop, want string
	}{
		{`<div id=t>`, "display", "block"},
		{`<span id=t>`, "display", ""},
		{`<title id=t>x</title>`, "display", "none"},
		{`<p>x<script id=t></script>`, "display", "none"},
		{`<p>x<style id=t></style>`, "display", "none"},
		{`<p>x<noscript id=t>`, "display", "block"},
		{`<div id=t hidden>`, "display", "none"},
		{`<body id=t>`, "margin-top", "8px"},
		{`<body id=t>`, "margin-left", "8px"},
		{`<h1 id=t>`, "font-size", "2em"},
		{`<h1 id=t>`, "margin-top", "0.67__qem"},
		{`<h1 id=t>`, "margin-left", "0"},
		{`<h1 id=t>`, "font-weight", "bold"},
		{`<h2 id=t>`, "font-size", "1.5em"},
		{`<h2 id=t>`, "margin-bottom", "0.83em"},
		{`<h3 id=t>`, "font-size", "1.17em"},
		{`<h4 id=t>`, "margin-top", "1.33__qem"},
		{`<h5 id=t>`, "font-size", "0.83em"},
		{`<h6 id=t>`, "font-size", "0.67em"},
		{`<h6 id=t>`, "margin-top", "2.33__qem"},
		{`<p id=t>`, "margin-bottom", "1__qem"},
		{`<blockquote id=t>`, "margin-left", "40px"},
		{`<blockquote id=t>`, "margin-top", "1__qem"},
		{`<figure id=t>`, "margin-right", "40px"},
		{`<pre id=t>`, "white-space", "pre"},
		{`<pre id=t>`, "font-family", "monospace"},
		{`<ul id=t>`, "list-style-type", "disc"},
		{`<ul id=t>`, "padding-left", "40px"},
		{`<ul id=t>`, "margin-top", "1__qem"},
		{`<ol id=t>`, "list-style-type", "decimal"},
		{`<ul><li><ul id=t>`, "list-style-type", "circle"},
		{`<ul><li><ul id=t>`, "margin-top", "0"},
		{`<ol><li><ul><li><ul id=t>`, "list-style-type", "square"},
		{`<ul><li><ol id=t>`, "list-style-type", "decimal"},
		{`<ul><li id=t>`, "display", "list-item"},
		{`<dl><dd id=t>`, "margin-left", "40px"},
		{`<hr id=t>`, "display", "block"},
		{`<hr id=t>`, "border-top-width", "1px"},
		{`<hr id=t>`, "margin-left", "auto"},
		{`<hr id=t>`, "margin-top", "0.5em"},
		{`<em id=t>`, "font-style", "italic"},
		{`<address id=t>`, "font-style", "italic"},
		{`<strong id=t>`, "font-weight", "bold"},
		{`<code id=t>`, "font-family", "monospace"},
		{`<small id=t>`, "font-size", "smaller"},
		{`<big id=t>`, "font-size", "larger"},
		{`<sub id=t>`, "vertical-align", "sub"},
		{`<sup id=t>`, "vertical-align", "super"},
		{`<sup id=t>`, "font-size", "smaller"},
		{`<u id=t>`, "text-decoration-line", "underline"},
		{`<del id=t>`, "text-decoration-line", "line-through"},
		{`<a id=t href=x>`, "color", "#0000ee"},
		{`<a id=t href=x>`, "text-decoration-line", "underline"},
		{`<a id=t>`, "color", ""},
		{`<center id=t>`, "text-align", "-webkit-center"},
		{`<center id=t>`, "display", "block"},
		{`<mark id=t>`, "background-color", "yellow"},
		{`<table id=t>`, "display", "table"},
		{`<table id=t>`, "border-collapse", "separate"},
		{`<table id=t>`, "border-spacing", "2px"},
		{`<table id=t>`, "border-top-color", "gray"},
		{`<table id=t>`, "text-indent", "0"},
		{`<table><thead id=t>`, "display", "table-header-group"},
		{`<table><tbody id=t>`, "display", "table-row-group"},
		{`<table><tbody id=t>`, "vertical-align", "middle"},
		{`<table><tfoot id=t>`, "display", "table-footer-group"},
		{`<table><tr id=t>`, "display", "table-row"},
		{`<table><tr id=t>`, "vertical-align", "inherit"},
		{`<table><tr><td id=t>`, "display", "table-cell"},
		{`<table><tr><td id=t>`, "padding-top", "1px"},
		{`<table><tr><td id=t>`, "vertical-align", "inherit"},
		{`<table><tr><th id=t>`, "font-weight", "bold"},
		{`<table><tr><th id=t>`, "text-align", "center"},
		{`<table><caption id=t>`, "display", "table-caption"},
		{`<table><caption id=t>`, "text-align", "center"},
		{`<table><col id=t>`, "display", "table-column"},
		{`<table><colgroup id=t>`, "display", "table-column-group"},
		{`<img id=t>`, "display", "inline"},
		{`<input id=t>`, "display", "inline-block"},
		{`<input id=t type=hidden>`, "display", "none"},
		{`<button id=t>`, "display", "inline-block"},
		{`<select id=t>`, "display", "inline-block"},
		{`<textarea id=t>`, "display", "inline-block"},
		{`<fieldset id=t>`, "display", "block"},
		{`<fieldset id=t>`, "border-top-style", "solid"},
		{`<fieldset><legend id=t>`, "display", "block"},
		{`<details><summary id=t>`, "display", "block"},
		{`<details><p id=t>`, "display", "none"},
		{`<details open><p id=t>`, "display", "block"},
		{`<section id=t>`, "display", "block"},
		{`<figcaption id=t>`, "display", "block"},
		{`<form id=t>`, "display", "block"},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, computeT(t, tt.html, "").strs()[tt.prop], "%s: %s", tt.html, tt.prop)
	}
	for _, tag := range []string{"nav", "section", "article", "aside", "header", "footer", "main", "div", "address", "dl", "dt", "menu", "dir", "h3"} {
		assert.Equal(t, "block", computeT(t, "<"+tag+" id=t>", "").strs()["display"], "%s display", tag)
	}
	for _, tag := range []string{"meta", "link", "base"} {
		doc := dom.Parse("<" + tag + ">")
		c := NewCascade()
		c.Add(DefaultUA(), OriginUA)
		assert.Equal(t, "none", c.Compute(doc.Find(tag)).strs()["display"], "%s display", tag)
	}
	// Every UA declaration must already be a longhand.
	for _, r := range DefaultUA().rules {
		for _, d := range r.decls {
			_, ok := shorthands[d.Name]
			assert.False(t, ok, "UA sheet leaks shorthand %s", d.Name)
		}
	}
}

// TestLargeDocument checks that rule indexing keeps the cascade fast for
// big documents and sheets.
func TestLargeDocument(t *testing.T) {
	var html, sheet strings.Builder
	html.WriteString("<table>")
	for i := range 2500 {
		fmt.Fprintf(&html, `<tr class="row r%d"><td class="c%d">a</td><td id="cell%d"><span class=x>b</span></td><td><a href=x>c</a></td></tr>`, i%50, i%7, i)
	}
	html.WriteString("</table>")
	for i := range 5000 {
		switch i % 4 {
		case 0:
			fmt.Fprintf(&sheet, ".r%d td.c%d { color: #%06x }\n", i%50, i%7, i)
		case 1:
			fmt.Fprintf(&sheet, "#cell%d > span.x { margin: %dpx }\n", i, i%10)
		case 2:
			fmt.Fprintf(&sheet, "div.unused%d p a:link { padding: 1px }\n", i)
		default:
			fmt.Fprintf(&sheet, "table tr.r%d:nth-child(odd) td { background: red }\n", i%50)
		}
	}
	doc := dom.Parse(html.String())
	c := NewCascade()
	c.Add(DefaultUA(), OriginUA)
	c.Add(Parse(sheet.String(), Options{}), OriginAuthor)
	start := time.Now()
	n, styled := 0, 0
	doc.Walk(func(e *dom.Node) bool {
		if e.Type == dom.ElementNode {
			n++
			if m := c.Compute(e).strs(); m["color"] != "" || m["margin-top"] != "" {
				styled++
			}
		}
		return true
	})
	require.True(t, n >= 10000 && styled != 0, "elements = %d, styled = %d", n, styled)
	// A guard against quadratic blow-ups, not a benchmark: this takes a few
	// seconds normally and around ten times longer under the race detector.
	assert.LessOrEqual(t, time.Since(start), 3*time.Minute, "Compute over %d elements", n)
}

// TestGarbage feeds truncated and mutated stylesheets through the parser
// and cascade, checking for termination without panics.
func TestGarbage(t *testing.T) {
	seeds := []string{
		`@charset "utf-8"; @import url("a.css") screen and (min-width: 10px); /* c */
		 @font-face { font-family: 'F'; src: url(a.ttf) format("truetype"), local(x); font-weight: 700 }
		 html, body > div.a#b[c~="d" i]:not(.e):nth-child(2n+1)::before { content: "\201C}\"{"; margin: 1px 2px 3px }
		 @media only screen and (max-width: 50em), print { p + p ~ a:link { font: italic bold 12px/1.5 "A B", serif !important } }
		 @page :first { margin: 1in } @supports (a: b) { x { y: z } } @unknown foo; <!-- td { background: #fff url(i.png) no-repeat 0 0 / cover } -->
		 ul li:last-child, [x|=y], [x^='y'], [x$=y], [x*=y] { border: 1px solid rgba(0, 0, 0, .5); list-style: square inside; border-radius: 1px 2px / 3px }`,
		`}}{{;;@@::[[((""''\\//**<!---->!important`,
		`a{b:c;d:e!important;f:url(g;h:"i;j:k}l{m:n}@media{o{p:q}}@media x{@media y{@import "z"}}`,
		`:not(:not(:not(a))) :nth-child(-n+-1) :nth-child(n-) :nth-child(+ +1) [a=b c] [a="b] a\ b \31 23 .\-x #\  {x:\}`,
	}
	doc := dom.Parse(fixture)
	var nodes []*dom.Node
	doc.Walk(func(n *dom.Node) bool {
		if n.Type == dom.ElementNode {
			nodes = append(nodes, n)
		}
		return true
	})
	// A hang shows up as a go test timeout; panics are reported with the
	// offending input.
	run := func(src string) {
		t.Helper()
		defer func() {
			if r := recover(); r != nil {
				t.Fatalf("panic on %q: %v", src, r)
			}
		}()
		for _, media := range []string{"screen", "print"} {
			c := NewCascade()
			c.Add(Parse(src, Options{Media: media, ViewportWidth: 800, BaseURL: "http://x/y/"}), OriginAuthor)
			for _, n := range nodes {
				c.Compute(n)
				c.ComputePseudo(n, "before")
				c.ComputePseudo(n, "after")
			}
		}
		ParseDeclarations(src, "http://x/y/")
		matchMedia(src, Options{Media: "screen"})
		parseSelectorList(src)
		n := dom.NewElement("p")
		n.Attrs["style"] = src
		n.Attrs["width"] = src
		n.Attrs["align"] = src
		NewCascade().Compute(n)
	}
	rng := rand.New(rand.NewSource(1))
	const alphabet = "{}()[];:,.#@!\"'\\/*<>+~=|^$- \nanpx0%"
	for _, seed := range seeds {
		for i := 0; i <= len(seed); i++ {
			run(seed[:i])
		}
		for i := 0; i < len(seed); i += 5 {
			run(seed[i:])
		}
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
	for range 500 {
		b := make([]byte, rng.Intn(120))
		for j := range b {
			b[j] = alphabet[rng.Intn(len(alphabet))]
		}
		run(string(b))
	}
	// Deep nesting must not overflow the stack.
	run(strings.Repeat("@media screen {", 100000) + "p{color:red}")
	run(strings.Repeat(":not(", 100000))
	run(strings.Repeat(":not(", 100000) + "a" + strings.Repeat(")", 100000) + "{color:red}")
	run("p" + strings.Repeat(",p", 100000) + "{color:red}")
	run(strings.Repeat("p{color:red}", 100000))
	run("p{" + strings.Repeat("margin:1px;", 100000))
	run("(" + strings.Repeat(" (a", 100000))
	run("p" + strings.Repeat(" > p", 100000) + "{color:red}")
}
