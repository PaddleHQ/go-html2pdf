package css

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

var tokKindNames = map[tokKind]string{
	tkWhitespace: "ws", tkIdent: "ident", tkFunction: "func", tkAtKeyword: "at", tkHash: "hash",
	tkString: "str", tkBadString: "badstr", tkURL: "url", tkBadURL: "badurl", tkNumber: "num",
	tkPercentage: "pct", tkDimension: "dim", tkDelim: "delim", tkColon: ":", tkSemicolon: ";",
	tkComma: ",", tkOpenParen: "(", tkCloseParen: ")", tkOpenSquare: "[", tkCloseSquare: "]",
	tkOpenCurly: "{", tkCloseCurly: "}", tkCDO: "cdo", tkCDC: "cdc",
}

// fmtTokens renders the tokens of s as kind or kind:value, space-separated.
func fmtTokens(s string) string {
	var out []string
	for i := 0; ; {
		t, j := nextToken(s, i)
		if t.kind == tkEOF {
			return strings.Join(out, " ")
		}
		name := tokKindNames[t.kind]
		switch t.kind {
		case tkNumber, tkPercentage:
			name += fmt.Sprintf(":%g", t.num)
		case tkDimension:
			name += fmt.Sprintf(":%g%s", t.num, t.unit)
		default:
			if t.value != "" {
				name += ":" + t.value
			}
		}
		out = append(out, name)
		i = j
	}
}

func TestTokens(t *testing.T) {
	tests := []struct{ in, want string }{
		{"", ""},
		{"color: red;", "ident:color : ws ident:red ;"},
		{"a/* c */b /* open", "ident:a ident:b ws"},
		{`"a\"b" 'c\
d' "e`, `str:a"b ws str:cd ws str:e`},
		{"\"a\nb\"", `badstr:a ws ident:b str`},
		{`"\41 x\1F600"`, "str:Ax😀"},
		{"10px -1.5e2 +.5 50% 1e 3em", "dim:10px ws num:-150 ws num:0.5 ws pct:50 ws dim:1e ws dim:3em"},
		{"#fff #-x # @media @ -->", "hash:fff ws hash:-x ws delim:# ws at:media ws delim:@ ws cdc"},
		{"<!-- --x -x - \\41 b\\\n", "cdo ws ident:--x ws ident:-x ws delim:- ws ident:Ab delim:\\ ws"},
		{"calc(1px)", "func:calc dim:1px )"},
		{`url( a\)b.png ) URL("q") url(a b) url(x"y)`, `url:a)b.png ws func:URL str:q ) ws badurl:a b ws badurl:x"y`},
		{"url(a", "url:a"},
		{"[a]{b},", "[ ident:a ] { ident:b } ,"},
		{"été", "ident:été"},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, fmtTokens(tt.in), "%q", tt.in)
	}
}

func TestSkipBlock(t *testing.T) {
	tests := []struct {
		in   string
		want int // index just past the block that opened before in
	}{
		{"a)b", 2},
		{"(a)b)c", 5},
		{"]a)b", 3}, // a closer of another kind does not end the block
		{"f(x) [)] ) y", 10},
		{`")" ) y`, 5},
		{"/* ) */ ) y", 9},
		{"no end", 6},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, skipBlock(tt.in, 0, tkCloseParen), "%q", tt.in)
	}
}
