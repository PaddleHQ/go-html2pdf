package css

import (
	"sort"
	"strings"
	"testing"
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
	}
	for _, tt := range tests {
		if got := fmtDecls(ParseInline(tt.in, tt.base)); got != tt.want {
			t.Errorf("%s (base %q)\n got %s\nwant %s", tt.in, tt.base, got, tt.want)
		}
	}
}
