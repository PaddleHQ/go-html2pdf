package css

import (
	"maps"
	"testing"

	"github.com/stretchr/testify/assert"
)

// strs returns c's declarations as CSS text, for comparing with strings.
func (c *Computed) strs() map[string]string {
	out := make(map[string]string, len(c.decls))
	for k, v := range c.decls {
		out[k] = v.s
	}
	return out
}

func TestComputedAccessors(t *testing.T) {
	t.Parallel()
	c := NewComputed(map[string]string{"color": " red ", "--x": "1px"})
	v, ok := c.Get("color")
	assert.Equal(t, "red", v.String())
	assert.True(t, ok)
	assert.True(t, c.Has("--x"))
	assert.False(t, c.Has("margin-top"))
	assert.Equal(t, map[string]Value{"color": {"red"}, "--x": {"1px"}}, maps.Collect(c.All()))
	assert.Nil(t, c.Pending("color"))

	var none *Computed
	_, ok = none.Get("color")
	assert.False(t, ok, "nil Get")
	assert.False(t, none.Has("color"), "nil Has")
	assert.Empty(t, maps.Collect(none.All()), "nil All")
	assert.Nil(t, none.Pending("color"), "nil Pending")
	_, ok = none.Resolve("color", nil)
	assert.False(t, ok, "nil Resolve")
}

func TestValueIdents(t *testing.T) {
	t.Parallel()
	tests := []struct {
		in   string
		want []string
		ok   bool
	}{
		{"Foo  Sans", []string{"Foo", "Sans"}, true},
		{"bold", []string{"bold"}, true},
		{`"Foo"`, nil, false},
		{"1px solid", nil, false},
		{"", nil, false},
	}
	for _, tt := range tests {
		got, ok := ValueOf(tt.in).Idents()
		assert.Equal(t, tt.ok, ok, "%q ok", tt.in)
		assert.Equal(t, tt.want, got, "%q", tt.in)
	}
}

func TestValueList(t *testing.T) {
	t.Parallel()
	got := ValueOf(`foo sans, "Bar, Baz", f(a, b),serif`).List(',')
	texts := make([]string, len(got))
	for i, v := range got {
		texts[i] = v.String()
	}
	assert.Equal(t, []string{"foo sans", `"Bar, Baz"`, "f(a, b)", "serif"}, texts)
	assert.Equal(t, []Value{{"a"}, {""}}, ValueOf("a /").List('/'), "empty items are kept")
}

func TestValueLength(t *testing.T) {
	t.Parallel()
	tests := []struct {
		in   string
		n    float64
		unit string
		ok   bool
	}{
		{"12px", 12, "px", true},
		{"-1.5em", -1.5, "em", true},
		{"50%", 50, "%", true},
		{"0", 0, "", true},
		{"1px 2px", 0, "", false},
		{"auto", 0, "", false},
		{"calc(1px)", 0, "", false},
	}
	for _, tt := range tests {
		n, unit, ok := ValueOf(tt.in).Length()
		assert.Equal(t, tt.ok, ok, "%q ok", tt.in)
		assert.InDelta(t, tt.n, n, 1e-9, "%q n", tt.in)
		assert.Equal(t, tt.unit, unit, "%q unit", tt.in)
	}
}

func TestValueURLAndStr(t *testing.T) {
	t.Parallel()
	u, ok := ValueOf(`url("#a)b")`).URL()
	assert.True(t, ok)
	assert.Equal(t, "#a)b", u)
	_, ok = ValueOf(`url(#g) red`).URL()
	assert.False(t, ok, "url() followed by more")

	for in, want := range map[string]string{
		`url("a\"b.png")`:            `a"b.png`,
		`url(a.png), url(b.png)`:     "a.png",
		`image-set(url("x.png") 1x)`: "x.png",
		`url(a\)b.png) no-repeat`:    "a)b.png",
	} {
		got, ok := ValueOf(in).FirstURL()
		assert.True(t, ok, "%s", in)
		assert.Equal(t, want, got, "%s", in)
	}
	for _, in := range []string{"none", "linear-gradient(red, blue)", "url(a b)", ""} {
		_, ok := ValueOf(in).FirstURL()
		assert.False(t, ok, "%s", in)
	}

	s, ok := ValueOf(`"It\'s"`).Str()
	assert.True(t, ok)
	assert.Equal(t, "It's", s)
	_, ok = ValueOf(`"a" "b"`).Str()
	assert.False(t, ok, "two strings")
	_, ok = ValueOf("a").Str()
	assert.False(t, ok, "an identifier")
}
