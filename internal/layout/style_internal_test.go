package layout

import (
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/css"

	"github.com/stretchr/testify/assert"
)

func TestFontWeight(t *testing.T) {
	c := &ctx{cfg: Config{Width: 800}, remSize: 16}
	root := c.computeStyle(nil, nil)
	assert.Equal(t, 400, root.FontWeight())
	assert.Equal(t, 400, (&Style{}).FontWeight(), "zero Style")
	for _, tc := range []struct {
		parent, decl string
		want         int
	}{
		{"", "normal", 400},
		{"", "bold", 700},
		{"", "300", 300},
		{"", "550", 550},
		{"", "calc(250 * 2)", 500},
		{"", "0", 400},
		{"", "1001", 400},
		{"", "heavy", 400},
		{"300", "bolder", 400},
		{"400", "bolder", 700},
		{"700", "bolder", 900},
		{"700", "lighter", 400},
		{"500", "lighter", 100},
		{"800", "inherit", 800},
		{"800", "", 800},
	} {
		p := root
		if tc.parent != "" {
			p = c.computeStyle(cascaded(map[string]string{"font-weight": tc.parent}), root)
		}
		var decl map[string]string
		if tc.decl != "" {
			decl = map[string]string{"font-weight": tc.decl}
		}
		got := c.computeStyle(cascaded(decl), p).FontWeight()
		assert.Equal(t, tc.want, got, "font-weight %q under %q", tc.decl, tc.parent)
	}
}

func TestKeywordProperties(t *testing.T) {
	c := &ctx{cfg: Config{Width: 800}, remSize: 16}
	root := c.computeStyle(nil, nil)
	parent := c.computeStyle(cascaded(map[string]string{
		"display": "table-cell", "position": "relative", "float": "left", "clear": "both", "visibility": "hidden",
		"text-align": "-webkit-center", "white-space": "pre-wrap", "text-transform": "uppercase",
		"vertical-align": "1em", "list-style-type": "lower-latin",
	}), root)
	assert.Equal(t, Style{
		// A floated table cell is blockified.
		Display: displayBlock, Position: posRelative, Float: floatLeft, Clear: clearBoth, Visibility: visHidden,
		TextAlign: alignCenter, WebkitAlign: true, WhiteSpace: wsPreWrap, TextTransform: transformUppercase,
		VAlign: valignLength, VAlignLen: 16, ListType: listLowerAlpha,
	}, Style{
		Display: parent.Display, Position: parent.Position, Float: parent.Float, Clear: parent.Clear,
		Visibility: parent.Visibility, TextAlign: parent.TextAlign, WebkitAlign: parent.WebkitAlign,
		WhiteSpace: parent.WhiteSpace, TextTransform: parent.TextTransform, VAlign: parent.VAlign,
		VAlignLen: parent.VAlignLen, ListType: parent.ListType,
	})

	// Inherited properties carry over; the others start from their initial values.
	child := c.computeStyle(nil, parent)
	assert.Equal(t, displayInline, child.Display)
	assert.Equal(t, posStatic, child.Position)
	assert.Equal(t, floatNone, child.Float)
	assert.Equal(t, clearNone, child.Clear)
	assert.Equal(t, valignBaseline, child.VAlign)
	assert.Equal(t, visHidden, child.Visibility)
	assert.Equal(t, alignCenter, child.TextAlign)
	assert.Equal(t, wsPreWrap, child.WhiteSpace)
	assert.Equal(t, transformUppercase, child.TextTransform)
	assert.Equal(t, listLowerAlpha, child.ListType)

	// An unknown keyword is an invalid declaration: the property keeps the
	// value it would have had.
	bad := c.computeStyle(cascaded(map[string]string{
		"display": "ruby", "position": "sticky", "float": "inline-start", "visibility": "maybe",
		"text-align": "-webkit-auto", "white-space": "break-spaces", "list-style-type": "klingon",
	}), parent)
	assert.Equal(t, displayInline, bad.Display)
	assert.Equal(t, posStatic, bad.Position)
	assert.Equal(t, floatNone, bad.Float)
	assert.Equal(t, visHidden, bad.Visibility)
	assert.Equal(t, alignCenter, bad.TextAlign)
	assert.True(t, bad.WebkitAlign)
	assert.Equal(t, wsPreWrap, bad.WhiteSpace)
	assert.Equal(t, listLowerAlpha, bad.ListType)

	for in, want := range map[string]Display{
		"block": displayBlock, "list-item": displayListItem, "inline-table": displayInlineTable,
		"table-column": displayNone, "none": displayNone,
	} {
		assert.Equal(t, want, c.computeStyle(cascaded(map[string]string{"display": in}), root).Display, in)
	}
	assert.Equal(t, "table-row-group", displayTableRowGroup.String())
	assert.Equal(t, "hidden", visHidden.String())
}

func TestWideKeywords(t *testing.T) {
	c := &ctx{cfg: Config{Width: 800}, remSize: 16}
	root := c.computeStyle(nil, nil)
	parent := c.computeStyle(cascaded(map[string]string{
		"color": "red", "font-size": "20px", "text-align": "-webkit-center", "font-family": "Arial",
		"display": "table-cell", "background-color": "blue", "position": "relative",
	}), root)

	initial := c.computeStyle(cascaded(map[string]string{
		"color": "initial", "font-size": "initial", "text-align": "initial", "font-family": "initial",
	}), parent)
	assert.Equal(t, Color{A: 1}, initial.Color, "color: initial is black")
	assert.InDelta(t, 16, initial.FontSize, 1e-9, "font-size: initial is medium")
	assert.Equal(t, alignStart, initial.TextAlign, "text-align: initial")
	assert.False(t, initial.WebkitAlign, "text-align: initial clears -webkit-center")
	assert.Equal(t, []string{"serif"}, initial.Family, "font-family: initial")

	inherit := c.computeStyle(cascaded(map[string]string{
		"display": "inherit", "background-color": "inherit", "position": "inherit",
	}), parent)
	assert.Equal(t, displayTableCell, inherit.Display, "display: inherit")
	assert.Equal(t, blue, inherit.BgColor, "background-color: inherit")
	assert.Equal(t, posRelative, inherit.Position, "position: inherit")

	unset := c.computeStyle(cascaded(map[string]string{"color": "unset", "background-color": "unset"}), parent)
	assert.Equal(t, red, unset.Color, "color: unset inherits")
	assert.Equal(t, Color{}, unset.BgColor, "background-color: unset is initial")
}

func TestLineHeightNumbersAreBounded(t *testing.T) {
	c := &ctx{cfg: Config{Width: 800}, remSize: 16}
	root := c.computeStyle(nil, nil)
	for v, want := range map[string]LineHeight{
		"1.5": {lhNumber, 1.5}, "1e308": {lhNumber, maxLength}, "calc(1e300 * 1e8)": {lhNumber, maxLength},
		"-1": {}, "-1e308": {}, "calc(-2)": {},
	} {
		got := c.computeStyle(cascaded(map[string]string{"line-height": v}), root).LH
		assert.Equal(t, want, got, "line-height: %s", v)
	}
}

func TestBackgroundImageURL(t *testing.T) {
	c := &ctx{cfg: Config{Width: 800}, remSize: 16}
	root := c.computeStyle(nil, nil)
	for v, want := range map[string]string{
		`url("http://ex.com/a\"b.png")`: `http://ex.com/a"b.png`,
		`url("http://ex.com/a\\b.png")`: `http://ex.com/a\b.png`,
		`url(a.png), url(b.png)`:        "a.png",
		"linear-gradient(red, blue)":    "",
		"none":                          "",
	} {
		got := c.computeStyle(cascaded(map[string]string{"background-image": v}), root).BgImage
		assert.Equal(t, want, got, "background-image: %s", v)
	}
}

func TestFlexKeywords(t *testing.T) {
	c := &ctx{cfg: Config{Width: 800}, remSize: 16}
	root := c.computeStyle(nil, nil)
	style := func(decl map[string]string) *Style { return c.computeStyle(cascaded(decl), root) }

	s := style(map[string]string{"display": "inline-flex", "flex-flow": "column-reverse wrap", "justify-content": "space-evenly"})
	assert.Equal(t, displayInlineFlex, s.Display)
	assert.Equal(t, flexColumnReverse, s.FlexDir)
	assert.True(t, s.FlexWrap)
	assert.Equal(t, flexSpaceEvenly, s.Justify)
	assert.Equal(t, flexStretch, s.AlignItems)
	assert.Equal(t, flexAuto, s.AlignSelf)
	assert.False(t, s.Legacy)

	// The 2009 syntax: its own properties and keywords, and only those.
	s = style(map[string]string{
		"display": "-webkit-box", "-webkit-box-orient": "vertical", "-webkit-box-direction": "reverse",
		"-webkit-box-pack": "justify", "-webkit-box-align": "end", "justify-content": "center",
	})
	assert.Equal(t, displayFlex, s.Display)
	assert.True(t, s.Legacy)
	assert.Equal(t, flexColumnReverse, s.FlexDir)
	assert.Equal(t, flexSpaceBetween, s.Justify)
	assert.Equal(t, flexEnd, s.AlignItems)

	// display: flex over -webkit-box is still a 2009 box in wkhtmltopdf.
	flexOverBox := css.NewComputed(map[string]string{"display": "flex"})
	flexOverBox.LegacyDisplay = "-webkit-box"
	s = c.computeStyle(flexOverBox, root)
	assert.Equal(t, displayFlex, s.Display)
	assert.True(t, s.Legacy)

	s = style(map[string]string{"-ms-flex-pack": "distribute", "-ms-flex-align": "baseline", "align-self": "start"})
	assert.Equal(t, flexSpaceAround, s.Justify)
	assert.Equal(t, flexBaseline, s.AlignItems)
	assert.Equal(t, flexStart, s.AlignSelf)

	s = style(map[string]string{"justify-content": "auto", "align-self": "sideways", "flex-direction": "diagonal"})
	assert.Equal(t, flexStart, s.Justify, "auto is not a justify-content keyword")
	assert.Equal(t, flexAuto, s.AlignSelf)
	assert.Equal(t, flexRow, s.FlexDir)

	for in, want := range map[string]Display{
		"-moz-inline-box": displayInlineFlex, "grid": displayBlock, "inline-grid": displayInlineBlock,
		"table-column-group": displayNone,
	} {
		assert.Equal(t, want, style(map[string]string{"display": in}).Display, in)
	}
	assert.Equal(t, displayFlex, style(map[string]string{"display": "-webkit-inline-box", "float": "left"}).Display,
		"a floated inline box is blockified")
	assert.Equal(t, "column-reverse", flexColumnReverse.String())
	assert.Equal(t, "space-between", flexSpaceBetween.String())
}

func TestBorderRadii(t *testing.T) {
	c := &ctx{cfg: Config{Width: 800}, remSize: 16}
	root := c.computeStyle(nil, nil)
	s := c.computeStyle(cascaded(map[string]string{
		"border-top-left-radius": "50%", "border-top-right-radius": "10px 20%",
		"border-bottom-right-radius": "1em", "border-bottom-left-radius": "-1px",
	}), root)
	assert.True(t, s.rounded())
	assert.Equal(t, [4][2]float64{{20, 10}, {10, 4}, {16, 16}, {}}, s.radii(40, 20))
	assert.False(t, root.rounded())
}

func TestWideKeywordsOnTheBox(t *testing.T) {
	c := &ctx{cfg: Config{Width: 800}, remSize: 16}
	root := c.computeStyle(nil, nil)
	parent := c.computeStyle(cascaded(map[string]string{
		"width": "50%", "margin-left": "7px", "border-top-style": "solid", "border-top-width": "5px",
		"border-top-color": "blue", "z-index": "3", "overflow-x": "hidden",
	}), root)
	s := c.computeStyle(cascaded(map[string]string{
		"width": "inherit", "margin-left": "inherit", "border-top-style": "inherit", "border-top-width": "inherit",
		"border-top-color": "inherit", "z-index": "inherit", "overflow-x": "inherit",
	}), parent)
	assert.Equal(t, Length{V: 50, U: UPct}, s.W, "width")
	assert.Equal(t, Length{V: 7}, s.Margin[left], "margin-left")
	assert.Equal(t, borderSolid, s.BorderS[top], "border-top-style")
	assert.InDelta(t, 5, s.BorderW[top], 1e-9, "border-top-width")
	assert.Equal(t, blue, s.BorderC[top], "border-top-color")
	assert.Equal(t, 3, s.Z, "z-index")
	assert.True(t, s.Clip, "overflow-x")
}

// opacity: inherit takes the parent's own opacity, which then multiplies
// with the parent's effective one, as nested opacity groups do.
func TestOpacityInherit(t *testing.T) {
	c := &ctx{cfg: Config{Width: 800}, remSize: 16}
	root := c.computeStyle(nil, nil)
	parent := c.computeStyle(cascaded(map[string]string{"opacity": "0.5"}), root)
	assert.InDelta(t, 0.5, parent.Alpha, 1e-9)
	assert.InDelta(t, 0.25, c.computeStyle(cascaded(map[string]string{"opacity": "inherit"}), parent).Alpha, 1e-9)
	assert.InDelta(t, 0.5, c.computeStyle(cascaded(map[string]string{"opacity": "initial"}), parent).Alpha, 1e-9)
	assert.InDelta(t, 0.5, c.computeStyle(nil, parent).Alpha, 1e-9, "not inherited")
}
