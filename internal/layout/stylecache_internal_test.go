package layout

import (
	"reflect"
	"testing"
	"unsafe"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// perturb changes v (which must be settable) to a different value.
func perturb(v reflect.Value) {
	if !v.CanSet() {
		v = reflect.NewAt(v.Type(), unsafe.Pointer(v.UnsafeAddr())).Elem()
	}
	switch v.Kind() {
	case reflect.String:
		v.SetString(v.String() + "-x")
	case reflect.Bool:
		v.SetBool(!v.Bool())
	case reflect.Float64, reflect.Float32:
		v.SetFloat(v.Float()*2 + 3)
	case reflect.Int, reflect.Int64, reflect.Int16:
		v.SetInt(v.Int() + 3)
	case reflect.Uint8:
		v.SetUint(v.Uint() ^ 0x5)
	case reflect.Pointer:
		if v.IsNil() {
			v.Set(reflect.New(v.Type().Elem()))
		} else {
			v.SetZero()
		}
	case reflect.Slice:
		s := reflect.MakeSlice(v.Type(), 1, 1)
		perturb(s.Index(0))
		v.Set(s)
	case reflect.Array:
		for i := 0; i < v.Len(); i++ {
			perturb(v.Index(i))
		}
	case reflect.Struct:
		for _, field := range v.Fields() {
			perturb(field)
		}
	default:
		panic("perturb: unhandled kind " + v.Kind().String())
	}
}

// TestStyleCacheKeyCoversParent guards styleKey: for every Style field, a
// parent differing only in that field must either produce a different cache
// key or an identical computed style. If this fails after computeStyle
// starts reading a new parent field, add that field to inheritedKey.
func TestStyleCacheKeyCoversParent(t *testing.T) {
	c := &ctx{cfg: Config{Width: 800, ViewportHeight: 600}, remSize: 16}
	parent := rootStyle()
	parent.LH = LineHeight{lhNumber, 1.2}
	decls := []map[string]string{
		nil,
		{"font-size": "2em", "line-height": "1.5em", "margin-top": "1em", "opacity": "0.5"},
		{"font-size": "larger", "vertical-align": "inherit", "border-top-style": "solid"},
		{"display": "table-cell", "color": "inherit", "font-family": "inherit", "text-align": "inherit"},
		{"border-top-color": "inherit", "border-left-color": "inherit", "border-left-style": "solid"},
	}
	typ := reflect.TypeFor[Style]()
	for i := 0; i < typ.NumField(); i++ {
		p2 := *parent
		perturb(reflect.ValueOf(&p2).Elem().Field(i))
		if inheritedOf(parent) != inheritedOf(&p2) {
			continue
		}
		for _, d := range decls {
			assert.Equal(t, c.computeStyle(cascaded(d), parent), c.computeStyle(cascaded(d), &p2), "computeStyle depends on parent field %s, which inheritedKey omits (decl %v)", typ.Field(i).Name, d)
		}
	}
}

// The UA style sheet's rows and cells inherit vertical-align and border
// colors: their styles are still cached.
func TestStyleCacheKeepsRowsAndCells(t *testing.T) {
	c := &ctx{cfg: Config{Width: 800}, remSize: 16}
	p := rootStyle()
	c.style(cascaded(map[string]string{"vertical-align": "inherit"}), p)
	c.style(cascaded(map[string]string{"vertical-align": "inherit", "border-top-color": "inherit"}), p)
	c.style(cascaded(map[string]string{"opacity": "inherit"}), p)
	assert.Len(t, c.styles, 2)
}

func TestStyleCacheReturnsCopies(t *testing.T) {
	c := &ctx{cfg: Config{Width: 800}, remSize: 16}
	decl := cascaded(map[string]string{"display": "block", "margin-left": "4px", "color": "red"})
	p := rootStyle()
	a := c.style(decl, p)
	a.Display = displayInlineBlock // callers adjust the styles they are given
	a.Margin[left] = Length{}
	b := c.style(decl, p)
	require.NotSame(t, a, b, "cache returned the same *Style twice")
	assert.Equal(t, c.computeStyle(decl, p), b, "cached style")
	assert.Len(t, c.styles, 1, "cache entries")

	// a different parent or root font size is a different entry
	p2 := *p
	p2.FontSize = 20
	assert.InDelta(t, 20, c.style(cascaded(map[string]string{"margin-left": "1em"}), &p2).Margin[left].V, 1e-9, "margin-left")
	rem := cascaded(map[string]string{"margin-left": "2rem"})
	assert.InDelta(t, 32, c.style(rem, p).Margin[left].V, 1e-9, "margin-left")
	c.remSize = 10
	assert.InDelta(t, 20, c.style(rem, p).Margin[left].V, 1e-9, "margin-left after rem change")
}

// The style cache never hands one parent's result to another parent whose
// fields computeStyle reads differently.
func TestStyleCacheParentsThatDiffer(t *testing.T) {
	c := &ctx{cfg: Config{Width: 800}, remSize: 16}
	root := rootStyle()
	flex := c.computeStyle(cascaded(map[string]string{"display": "flex"}), root)
	box := c.computeStyle(cascaded(map[string]string{"display": "-webkit-box"}), root)
	box.Display = displayFlex // as the 2009 box is laid out
	wide := c.computeStyle(cascaded(map[string]string{"width": "50%"}), root)
	narrow := c.computeStyle(cascaded(map[string]string{"width": "10px"}), root)
	for _, tc := range []struct {
		name    string
		decl    map[string]string
		parents []*Style
	}{
		{"2009 box items", map[string]string{"flex-grow": "1"}, []*Style{flex, box, flex}},
		{"width: inherit", map[string]string{"width": "inherit"}, []*Style{wide, narrow, wide}},
	} {
		decl := cascaded(tc.decl)
		for i, p := range tc.parents {
			assert.Equal(t, c.computeStyle(decl, p), c.style(decl, p), "%s: parent %d", tc.name, i)
		}
	}
}

// Layouts that share a StyleCache reuse each other's styles only where the
// result cannot differ between them.
func TestStyleCacheSharedBetweenLayouts(t *testing.T) {
	shared := NewStyleCache()
	layoutWith := func(cfg Config) *ctx {
		cfg.Styles = shared
		c := &ctx{cfg: cfg, remSize: 16}
		c.attachStyles()
		return c
	}
	paged := layoutWith(Config{Width: 800, ViewportHeight: 600})
	screen := layoutWith(Config{})
	p := rootStyle()

	plain := cascaded(map[string]string{"margin-left": "4px"})
	assert.Equal(t, paged.style(plain, p), screen.style(plain, p), "plain style")
	assert.Len(t, screen.styles, 1, "screen reuses the print layout's entry")

	vw := cascaded(map[string]string{"margin-left": "50vw"})
	assert.InDelta(t, 400, paged.style(vw, p).Margin[left].V, 1e-9, "print margin")
	assert.InDelta(t, 0, screen.style(vw, p).Margin[left].V, 1e-9, "screen margin")
	assert.InDelta(t, 400, paged.style(vw, p).Margin[left].V, 1e-9, "print margin again")

	text := cascaded(map[string]string{"color": "-webkit-text"})
	red, blue := Color{R: 1, A: 1}, Color{B: 1, A: 1}
	paged.bodyColor, screen.bodyColor = &red, &blue
	assert.Equal(t, red, paged.style(text, p).Color, "print text color")
	assert.Equal(t, blue, screen.style(text, p).Color, "screen text color")

	small := cascaded(map[string]string{"font-size": "10px"})
	assert.InDelta(t, 10, paged.style(small, p).FontSize, 1e-9, "font size")
	assert.InDelta(t, 20, layoutWith(Config{MinFontSize: 20}).style(small, p).FontSize, 1e-9, "font size with a minimum")

	fam := cascaded(map[string]string{"font-family": "Arial, serif"})
	assert.Same(t, sliceData(paged.style(fam, p).Family), sliceData(layoutWith(Config{Width: 1}).computeStyle(fam, p).Family), "interned family")
}
