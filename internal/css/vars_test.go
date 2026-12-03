package css_test

import (
	"strings"
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/css"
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
		got, ok := css.Substitute(tt.in, lookupIn(vars))
		assert.Equal(t, tt.want, got, "Substitute(%q)", tt.in)
		assert.Equal(t, tt.ok, ok, "Substitute(%q) ok", tt.in)
	}
}

func TestSubstituteBounded(t *testing.T) {
	vars := map[string]string{"--big": strings.Repeat("x", css.MaxVarLength/2+1)}
	_, ok := css.Substitute("var(--big) var(--big)", lookupIn(vars))
	assert.False(t, ok, "oversized substitution succeeded")
	_, ok = css.Substitute("var(--big)", lookupIn(vars))
	assert.True(t, ok, "substitution under the limit failed")
	deep := strings.Repeat("var(--x, ", 100) + "1px" + strings.Repeat(")", 100)
	_, ok = css.Substitute(deep, lookupIn(nil))
	assert.False(t, ok, "deeply nested fallbacks were accepted")
}

func TestResolvePending(t *testing.T) {
	vars := map[string]string{
		"--m": "1px 2px", "--w": "3px", "--c": "blue", "--font": "bold 12px/1.5 serif",
		"--bad": "1px 2px 3px 4px 5px",
	}
	decls := func(s string) map[string]string {
		m := map[string]string{}
		for _, d := range css.ParseInline(s, "") {
			m[d.Name] = d.Value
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
		v, ok := decls(tt.decl)[tt.prop]
		if !assert.True(t, ok && css.IsPending(v), "%s: %s = %q, want a pending value", tt.decl, tt.prop, v) {
			continue
		}
		got, ok := css.ResolvePending(tt.prop, v, lookupIn(vars))
		assert.Equal(t, tt.want, got, "%s: %s", tt.decl, tt.prop)
		assert.Equal(t, tt.ok, ok, "%s: %s ok", tt.decl, tt.prop)
	}
	// A longhand declared after a shorthand with var() still wins.
	d := decls("margin: var(--m); margin-top: 9px")
	assert.Equal(t, "9px", d["margin-top"], "cascade order lost")
	assert.True(t, css.IsPending(d["margin-left"]), "cascade order lost: margin-left not pending")
}

func TestCustomPropertyCascade(t *testing.T) {
	doc := dom.Parse(`<html><body><div id=a class=x style="--inline: 3px; --Imp: no"></div><p id=p></p></body></html>`)
	c := css.NewCascade()
	c.Add(css.Parse(`
		:root { --root: 1px }
		.x { --Imp: yes !important; --inline: 2px; --cls: var(--root) }
		@media print { #a { --media: print } }
		@media screen { #a { --media: screen } }
		#a::before { content: var(--label, "x"); --label: "b" }
	`, css.Options{Media: "print"}), css.OriginAuthor)
	c.Add(css.Parse(`#p { --user: u }`, css.Options{}), css.OriginUser)
	a := c.Compute(findID(t, doc, "a"))
	for k, want := range map[string]string{"--inline": "3px", "--Imp": "yes", "--cls": "var(--root)", "--media": "print"} {
		assert.Equal(t, want, a[k], "%s", k)
	}
	assert.Equal(t, "1px", c.Compute(doc.Find("html"))["--root"], ":root --root")
	assert.Equal(t, "u", c.Compute(findID(t, doc, "p"))["--user"], "user sheet --user")
	b := c.ComputePseudo(findID(t, doc, "a"), "before")
	assert.Equal(t, `"b"`, b["--label"], "::before --label")
	assert.True(t, css.IsPending(b["content"]), "::before content is not pending")
}

func TestPendingNotForged(t *testing.T) {
	for _, s := range []string{"width: \x01height:5px", "width:\x01width:var(--nope, 7px)", "--x: a\x01width:1px"} {
		assert.Empty(t, css.ParseInline(s, ""), "%q", s)
	}
}
