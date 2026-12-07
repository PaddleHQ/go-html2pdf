package css

import (
	"strings"
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/dom"

	"github.com/stretchr/testify/assert"
)

func lookupIn(m map[string]string) func(string) (string, bool) {
	return func(n string) (string, bool) {
		v, ok := m[n]
		return v, ok
	}
}

func TestSubstitute(t *testing.T) {
	vars := map[string]string{"--a": "10px", "--b": "red", "--Case": "1em", "--list": "1px, 2px", "--n": "2"}
	tests := []struct {
		in, want string
		ok       bool
	}{
		{"var(--a)", "10px", true},
		{"calc(var(--a) * 2)", "calc(10px * 2)", true},
		{"var(--a) solid var(--b)", "10px solid red", true},
		{"var(--Case)", "1em", true},
		{"var(--case)", "", false}, // names are case-sensitive
		{"var(--missing)", "", false},
		{"var(--missing, 3px)", "3px", true},
		{"var(--missing, var(--b))", "red", true},
		{"var(--missing, var(--other, a, b))", "a, b", true},
		{"var(--missing,)", "", true},
		{"rgb(var(--missing, 1, 2, 3))", "rgb(1, 2, 3)", true},
		{"var(--a, ignored)", "10px", true},
		{"var(--missing, var(--gone))", "", false},
		{`"var(--a)" var(--b)`, `"var(--a)" red`, true},
		{"var(--n)px", "2 px", true}, // substituted tokens never fuse
		{"var( --a )", "10px", true},
		{"var(a)", "", false},
		{"var(--a", "10px", true}, // unterminated functions close at the end
		{"nothing to do", "nothing to do", true},
	}
	for _, tt := range tests {
		got, ok := Substitute(tt.in, lookupIn(vars))
		assert.Equal(t, tt.want, got, "Substitute(%q)", tt.in)
		assert.Equal(t, tt.ok, ok, "Substitute(%q) ok", tt.in)
	}
}

func TestSubstituteBounded(t *testing.T) {
	vars := map[string]string{"--big": strings.Repeat("x", maxVarLength/2+1)}
	_, ok := Substitute("var(--big) var(--big)", lookupIn(vars))
	assert.False(t, ok, "oversized substitution succeeded")
	_, ok = Substitute("var(--big)", lookupIn(vars))
	assert.True(t, ok, "substitution under the limit failed")
	deep := strings.Repeat("var(--x, ", 100) + "1px" + strings.Repeat(")", 100)
	_, ok = Substitute(deep, lookupIn(nil))
	assert.False(t, ok, "deeply nested fallbacks were accepted")
}

func TestResolvePending(t *testing.T) {
	vars := map[string]string{
		"--m": "1px 2px", "--w": "3px", "--c": "blue", "--font": "bold 12px/1.5 serif",
		"--bad": "1px 2px 3px 4px 5px",
	}
	decls := func(s string) map[string]Declaration {
		m := map[string]Declaration{}
		for _, d := range ParseDeclarations(s, "") {
			m[d.Name] = d
		}
		return m
	}
	tests := []struct {
		decl, prop, want string
		ok               bool
	}{
		{"margin: var(--m)", "margin-top", "1px", true},
		{"margin: var(--m)", "margin-left", "2px", true},
		{"margin: var(--m) 7px 8px", "margin-bottom", "7px", true}, // 1px 2px 7px 8px
		{"border: var(--w) solid var(--c)", "border-left-color", "blue", true},
		{"border: var(--w) solid var(--c)", "border-top-width", "3px", true},
		{"font: var(--font)", "line-height", "1.5", true},
		{"font: var(--font)", "font-size", "12px", true},
		{"margin: var(--bad)", "margin-top", "", false},
		{"color: var(--c)", "color", "blue", true},
		{"color: var(--none)", "color", "", false},
		{"color: var(--none, green)", "color", "green", true},
		{"border-top-left-radius: var(--m)", "border-top-left-radius", "1px", true},
		{"-webkit-box-sizing: var(--x, border-box)", "box-sizing", "border-box", true},
		{"text-decoration: var(--x, underline red)", "text-decoration-line", "underline", true},
		{"padding: var(--x, inherit)", "padding-right", "inherit", true},
	}
	for _, tt := range tests {
		d, ok := decls(tt.decl)[tt.prop]
		if !assert.True(t, ok && d.Pending != nil, "%s: %s = %+v, want a pending declaration", tt.decl, tt.prop, d) {
			continue
		}
		c := &Computed{decls: map[string]Value{tt.prop: d.Value}, pending: map[string]*VarDecl{tt.prop: d.Pending}}
		got, ok := c.Resolve(tt.prop, lookupIn(vars))
		assert.Equal(t, tt.want, got.s, "%s: %s", tt.decl, tt.prop)
		assert.Equal(t, tt.ok, ok, "%s: %s ok", tt.decl, tt.prop)
	}
	// A longhand declared after a shorthand with var() still wins.
	d := decls("margin: var(--m); margin-top: 9px")
	assert.Equal(t, Declaration{Name: "margin-top", Value: Value{"9px"}}, d["margin-top"], "cascade order lost")
	assert.Equal(t, &VarDecl{Prop: "margin", Value: Value{"var(--m)"}}, d["margin-left"].Pending, "cascade order lost: margin-left not pending")
}

// pendingProps maps each pending longhand of c to the property its var()
// declaration was declared as.
func pendingProps(c *Computed) map[string]string {
	out := map[string]string{}
	for k, vd := range c.pending {
		out[k] = vd.Prop
	}
	return out
}

func TestCustomPropertyCascade(t *testing.T) {
	doc := dom.Parse(`<html><body><div id=a class=x style="--inline: 3px; --Imp: no"></div><p id=p></p></body></html>`)
	c := NewCascade()
	c.Add(Parse(`
		:root { --root: 1px }
		.x { --Imp: yes !important; --inline: 2px; --cls: var(--root) }
		@media print { #a { --media: print } }
		@media screen { #a { --media: screen } }
		#a::before { content: var(--label, "x"); --label: "b" }
	`, Options{Media: "print"}), OriginAuthor)
	c.Add(Parse(`#p { --user: u }`, Options{}), OriginUser)
	a := c.Compute(findID(t, doc, "a")).strs()
	for k, want := range map[string]string{"--inline": "3px", "--Imp": "yes", "--cls": "var(--root)", "--media": "print"} {
		assert.Equal(t, want, a[k], "%s", k)
	}
	assert.Equal(t, "1px", c.Compute(doc.Find("html")).strs()["--root"], ":root --root")
	assert.Equal(t, "u", c.Compute(findID(t, doc, "p")).strs()["--user"], "user sheet --user")
	b := c.ComputePseudo(findID(t, doc, "a"), "before")
	assert.Equal(t, `"b"`, b.strs()["--label"], "::before --label")
	assert.Equal(t, map[string]string{"content": "content"}, pendingProps(b), "::before content is not pending")
}

// TestResolve checks Computed.Resolve on a cascaded result, where a later
// plain declaration overrides an earlier pending one and vice versa.
func TestResolve(t *testing.T) {
	c := NewCascade()
	c.Add(Parse(`p { margin: var(--m); margin-top: 9px; color: red } #t { color: var(--c, green) }`, Options{}), OriginAuthor)
	r := c.Compute(findID(t, dom.Parse(`<p id=t>`), "t"))
	assert.Equal(t, map[string]string{"margin-right": "margin", "margin-bottom": "margin", "margin-left": "margin", "color": "color"}, pendingProps(r))
	assert.Same(t, r.Pending("margin-right"), r.Pending("margin-left"), "the longhands of one shorthand share its VarDecl")
	assert.Nil(t, r.Pending("margin-top"), "margin-top: 9px is not pending")
	lookup := lookupIn(map[string]string{"--m": "1px 2px"})
	for prop, want := range map[string]string{"margin-top": "9px", "margin-left": "2px", "color": "green"} {
		got, ok := r.Resolve(prop, lookup)
		assert.True(t, ok, prop)
		assert.Equal(t, want, got.s, prop)
	}
	_, ok := r.Resolve("width", lookup)
	assert.False(t, ok, "undeclared")
	_, ok = r.Resolve("margin-left", lookupIn(nil))
	assert.False(t, ok, "missing variable")
}
