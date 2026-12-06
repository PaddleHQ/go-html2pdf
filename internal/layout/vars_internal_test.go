package layout

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/PaddleHQ/go-html2pdf/internal/css"
	"github.com/PaddleHQ/go-html2pdf/internal/dom"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// decls parses a declaration block the way the cascade does.
func decls(s string) *css.Computed {
	c := &css.Computed{Decls: map[string]string{}, Pending: map[string]string{}}
	for _, d := range css.ParseDeclarations(s, "") {
		c.Decls[d.Name] = d.Value
		if d.Pending != "" {
			c.Pending[d.Name] = d.Pending
		}
	}
	return c
}

func TestCustomEnv(t *testing.T) {
	c := &ctx{cfg: Config{Width: 800}, remSize: 16}
	env := func(d string, pv *varEnv) *varEnv {
		_, e := c.computeStyleEnv(decls(d), nil, pv)
		return e
	}
	root := env("--a: 1px; --b: var(--a) 2px; --c: var(--missing); --d: var(--missing, x)", nil)
	for name, want := range map[string]string{"--a": "1px", "--b": "1px 2px", "--d": "x"} {
		got, ok := root.lookup(name)
		if assert.True(t, ok, "%s", name) {
			assert.Equal(t, want, got, "%s", name)
		}
	}
	v, ok := root.lookup("--c")
	assert.False(t, ok, "--c = %q, want invalid (unset)", v)

	// Children inherit, override and see their own overrides.
	kid := env("--a: 5px; --e: var(--b) var(--a); --f: inherit; --b: initial", root)
	for name, want := range map[string]string{"--a": "5px", "--d": "x"} {
		got, _ := kid.lookup(name)
		assert.Equal(t, want, got, "kid %s", name)
	}
	v, ok = kid.lookup("--b")
	assert.False(t, ok, "--b: initial = %q, want unset", v)
	v, ok = kid.lookup("--e")
	assert.False(t, ok, "--e references the unset --b without fallback: %q", v)

	// Cycles invalidate every member, even with fallbacks; properties
	// outside the cycle that reference it use their fallback.
	cyc := env("--x: var(--y, 1px); --y: var(--z, 2px); --z: var(--x, 3px); --self: var(--self, 4px); --out: var(--x, ok)", root)
	for _, n := range []string{"--x", "--y", "--z", "--self"} {
		v, ok := cyc.lookup(n)
		assert.False(t, ok, "cyclic %s = %q, want invalid", n, v)
	}
	v, _ = cyc.lookup("--out")
	assert.Equal(t, "ok", v, "--out, want the fallback")
	v, _ = cyc.lookup("--a")
	assert.Equal(t, "1px", v, "inherited --a")

	// Equal environments are interned; elements without custom properties
	// share their parent's.
	assert.Same(t, root, env("--a: 1px", root), "redeclaring an inherited value created a new environment")
	assert.Same(t, kid, env("color: red", kid), "element without custom properties does not share its parent's environment")
	a, b := env("--q: 1", nil), env("--q: 1", nil)
	assert.NotNil(t, a, "environment with custom properties")
	assert.Same(t, a, b, "equal environments not interned")
}

func TestVarSubstitutionInStyle(t *testing.T) {
	c := &ctx{cfg: Config{Width: 800}, remSize: 16}
	p, pv := c.computeStyleEnv(decls("--w: 50px; --c: rgb(0, 0, 255); --m: 1px 2px; --font: italic bold 20px/2 serif; color: green; --pad: 10%"), nil, nil)
	s, _ := c.computeStyleEnv(decls(`
		width: calc(var(--w) * 2);
		border: var(--bw, 3px) solid var(--c);
		margin: var(--m);
		margin-top: 7px;
		font: var(--font);
		color: var(--nope);
		background-color: var(--nope);
		padding: var(--pad) var(--missing);
	`), p, pv)
	assert.InDelta(t, 100, s.W.px(0), 0.01, "width")
	assert.InDelta(t, 3, s.BorderW[left], 1e-9, "border width")
	assert.Equal(t, blue, s.BorderC[left], "border color")
	assert.Equal(t, borderSolid, s.BorderS[left], "border style")
	assert.InDelta(t, 7, s.Margin[top].V, 1e-9, "margin-top")
	assert.InDelta(t, 2, s.Margin[right].V, 1e-9, "margin-right")
	assert.InDelta(t, 1, s.Margin[bottom].V, 1e-9, "margin-bottom")
	assert.True(t, s.Italic, "font italic")
	assert.Equal(t, 700, s.FontWeight(), "font bold")
	assert.InDelta(t, 20, s.FontSize, 1e-9, "font size")
	assert.Equal(t, LineHeight{lhNumber, 2}, s.LH, "line height")
	// Invalid at computed-value time: inherited properties inherit,
	// others take their initial value.
	assert.Equal(t, Color{G: 128.0 / 255, A: 1}, s.Color, "color, want inherited green")
	assert.Zero(t, s.BgColor.A, "background-color alpha, want initial transparent")
	assert.Equal(t, [4]Length{}, s.Padding, "padding, want initial 0")
}

// An element declaring one custom property costs its own declarations, not
// every custom property in scope.
func TestCustomEnvCostsOwnDeclarations(t *testing.T) {
	timed := func(vars int) time.Duration {
		c := &ctx{cfg: Config{Width: 800}, remSize: 16}
		var sb strings.Builder
		for i := range vars {
			fmt.Fprintf(&sb, "--v%d: %d; ", i, i)
		}
		_, root := c.computeStyleEnv(decls(sb.String()+"--x: 1"), nil, nil)
		kids := make([]*css.Computed, 4000)
		for i := range kids {
			kids[i] = decls(fmt.Sprintf("--own: %d", i))
		}
		start := time.Now()
		for _, d := range kids {
			_, e := c.computeStyleEnv(d, nil, root)
			v, ok := e.lookup("--x")
			require.True(t, ok)
			require.Equal(t, "1", v)
		}
		return time.Since(start)
	}
	few, many := timed(0), timed(500)
	assert.Less(t, many, 3*few+20*time.Millisecond, "4,000 elements: %v under 500 properties, %v under none", many, few)
}

func TestCustomEnvDeepChain(t *testing.T) {
	c := &ctx{cfg: Config{Width: 800}, remSize: 16}
	var env *varEnv
	for i := range 100 {
		_, env = c.computeStyleEnv(decls(fmt.Sprintf("--d%d: %d; --last: %d", i, i, i)), nil, env)
	}
	for _, name := range []string{"--d0", "--d50", "--d99"} {
		_, ok := env.lookup(name)
		assert.True(t, ok, name)
	}
	v, _ := env.lookup("--last")
	assert.Equal(t, "99", v)
	_, env = c.computeStyleEnv(decls("--d0: initial"), nil, env)
	_, ok := env.lookup("--d0")
	assert.False(t, ok, "an invalid value hides the inherited one")
	assert.Len(t, env.all(), 100, "every valid property in scope")
}

// TestStyleCacheVarEnvironments checks that the style cache never hands a
// style computed under one set of custom properties to an element under
// another: the cascade shares one declarations map between elements that
// match the same rules, whatever variables they inherit.
func TestStyleCacheVarEnvironments(t *testing.T) {
	c := &ctx{cfg: Config{Width: 800}, remSize: 16}
	shared := decls("width: var(--w); color: var(--c, red); --own: var(--w)")
	root := rootStyle()
	pa, ea := c.styleEnv(decls("--w: 100px; --c: blue"), root, nil)
	pb, eb := c.styleEnv(decls("--w: 200px"), root, nil)
	pc, ec := c.styleEnv(decls("--w: 100px; --c: blue"), root, nil)
	require.Same(t, ea, ec, "environments a and c, want a == c")
	require.NotSame(t, ea, eb, "environments a and b, want a != b")
	a, va := c.styleEnv(shared, pa, ea)
	b, vb := c.styleEnv(shared, pb, eb)
	a2, va2 := c.styleEnv(shared, pc, ec)
	assert.InDelta(t, 100, a.W.V, 1e-9, "under a: width")
	assert.Equal(t, blue, a.Color, "under a: color")
	assert.InDelta(t, 200, b.W.V, 1e-9, "under b: width (stale cache entry?)")
	assert.Equal(t, red, b.Color, "under b: color (stale cache entry?)")
	assert.InDelta(t, 100, a2.W.V, 1e-9, "under an equal environment: width")
	assert.Same(t, va, va2, "under an equal environment: env")
	v, _ := vb.lookup("--own")
	assert.Equal(t, "200px", v, "child environment under b: --own (stale cache entry?)")
	assert.Len(t, c.styles, 5, "style cache entries") // 3 parents and 2 children
	// Only the environment differs between these parents: the inherited
	// Style fields are identical, so the key must include it.
	assert.Equal(t, inheritedOf(pa), inheritedOf(pb), "test parents differ in inherited fields; the test no longer isolates the environment")
}

func TestVarLayout(t *testing.T) {
	r := run(t, reset+`<style>
		:root { --gutter: 40px; --fill: red }
		.box { width: calc(100% - var(--gutter)); height: 10px; background: var(--fill) }
		.wide { --gutter: 0px }
		.box::before { content: var(--label, "none"); --label: "B" }
		@media screen { :root { --h: 20px } }
		.tall { height: var(--h) }
	</style>
	<div style="width:400px">
		<div class="box"></div>
		<div class="wide"><div class="box" style="--fill: blue"></div></div>
		<div class="box tall" style="--gutter: calc(50% + 10px)"></div>
	</div>`, 800, 0)
	rs := rects(r, red)
	require.Len(t, rs, 2, "red boxes")
	assert.InDelta(t, 360, rs[0].W, 0.01, "first red box w")
	assert.InDelta(t, 190, rs[1].W, 0.01, "second red box w")
	assert.InDelta(t, 20, rs[1].H, 0.01, "second red box h")
	bs := rects(r, blue)
	require.Len(t, bs, 1, "blue boxes")
	assert.InDelta(t, 400, bs[0].W, 0.01, "blue box w")
	find(t, r, "B")
}

// TestImagesSeesVariables checks that the prefetch walk resolves var() the
// way layout does, so background images named through custom properties
// are prefetched, each under its own ancestor's value.
func TestImagesSeesVariables(t *testing.T) {
	doc := dom.Parse(`<html><body>
		<div class="a"><div class="bg"></div></div>
		<div class="b"><div class="bg"></div></div>
		<div class="bg" style="--img: url(c.png)"></div>
		<div class="none"><div class="bg"></div></div></body></html>`)
	cas := css.NewCascade()
	cas.Add(css.DefaultUA(), css.OriginUA)
	cas.Add(css.Parse(`.a { --img: url(a.png) } .b { --img: url(b.png) }
		.bg { height: 10px; background: var(--img) }`, css.Options{}), css.OriginAuthor)
	got := strings.Join(images(doc, cas), " ")
	assert.Equal(t, "a.png b.png c.png", got, "Images")
}

func images(doc *dom.Node, cas *css.Cascade) []string {
	im, _ := Resources(doc, Config{Cascade: cas})
	return im
}
