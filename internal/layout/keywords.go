package layout

import "maps"

// CSS keywords that the style computation and the layout both test for.
const (
	kwNone     = "none"
	kwAuto     = "auto"
	kwNormal   = "normal"
	kwInherit  = "inherit"
	kwInitial  = "initial"
	kwUnset    = "unset"
	kwRevert   = "revert"
	kwHidden   = "hidden"
	kwLeft     = "left"
	kwRight    = "right"
	kwCenter   = "center"
	kwTop      = "top"
	kwBottom   = "bottom"
	kwMiddle   = "middle"
	kwBaseline = "baseline"
	kwSuper    = "super"
	kwSub      = "sub"
	kwStart    = "start"
	kwRTL      = "rtl"
	kwStatic   = "static"
	kwAbsolute = "absolute"
	kwPre      = "pre"
	kwPreWrap  = "pre-wrap"
	kwNowrap   = "nowrap"
)

// HTML element names.
const (
	elemHTML     = "html"
	elemBody     = "body"
	elemTable    = "table"
	elemImg      = "img"
	elemSVG      = "svg"
	elemWbr      = "wbr"
	elemBr       = "br"
	elemA        = "a"
	elemInput    = "input"
	elemSelect   = "select"
	elemTextarea = "textarea"
	elemButton   = "button"
)

// keywordTable maps the CSS keywords of a property to the values of the
// enum T that the layout computes it to.
type keywordTable[T ~uint8] map[string]T

// newKeywordTable returns the table of names, indexed by value, with the
// extra keywords that compute to the same value as another.
func newKeywordTable[T ~uint8](names []string, aliases map[string]T) keywordTable[T] {
	t := make(keywordTable[T], len(names)+len(aliases))
	for v, name := range names {
		if name != "" {
			t[name] = T(v)
		}
	}
	maps.Copy(t, aliases)
	return t
}

// Display is a computed display value. The zero value is inline, the
// initial value.
type Display uint8

// The display values the layout distinguishes.
const (
	displayInline Display = iota
	displayBlock
	displayInlineBlock
	displayListItem
	displayFlex
	displayInlineFlex
	displayTable
	displayInlineTable
	displayTableRow
	displayTableRowGroup
	displayTableHeaderGroup
	displayTableFooterGroup
	displayTableCell
	displayTableCaption
	displayNone
)

var displayNames = [...]string{
	displayInline: "inline", displayBlock: "block", displayInlineBlock: "inline-block", displayListItem: "list-item",
	displayFlex: "flex", displayInlineFlex: "inline-flex", displayTable: "table", displayInlineTable: "inline-table",
	displayTableRow: "table-row", displayTableRowGroup: "table-row-group", displayTableHeaderGroup: "table-header-group",
	displayTableFooterGroup: "table-footer-group", displayTableCell: "table-cell", displayTableCaption: "table-caption",
	displayNone: kwNone,
}

func (d Display) String() string { return displayNames[d] }

// The other display values lay out like one the layout implements: the
// vendor flexbox values (including the 2009 box, see Style.Legacy) as flex,
// grid and the like as block, and table columns, which generate no boxes
// here, as none.
var displayKeywords = newKeywordTable(displayNames[:], map[string]Display{
	"-webkit-box": displayFlex, "-moz-box": displayFlex, "box": displayFlex,
	"-ms-flexbox": displayFlex, "-webkit-flex": displayFlex,
	"-webkit-inline-box": displayInlineFlex, "-moz-inline-box": displayInlineFlex,
	"-ms-inline-flexbox": displayInlineFlex, "-webkit-inline-flex": displayInlineFlex,
	"grid": displayBlock, "flow-root": displayBlock, "run-in": displayBlock,
	"inline-grid": displayInlineBlock, "table-column": displayNone, "table-column-group": displayNone,
})

// Position is a computed position value; the zero value is static.
type Position uint8

// The position values.
const (
	posStatic Position = iota
	posRelative
	posAbsolute
	posFixed
)

var positionNames = [...]string{posStatic: kwStatic, posRelative: "relative", posAbsolute: kwAbsolute, posFixed: "fixed"}

func (p Position) String() string { return positionNames[p] }

var positionKeywords = newKeywordTable[Position](positionNames[:], nil)

// Float is a computed float value; the zero value is none.
type Float uint8

// The float values.
const (
	floatNone Float = iota
	floatLeft
	floatRight
)

var floatNames = [...]string{floatNone: kwNone, floatLeft: kwLeft, floatRight: kwRight}

func (f Float) String() string { return floatNames[f] }

var floatKeywords = newKeywordTable[Float](floatNames[:], nil)

// Clear is a computed clear value; the zero value is none.
type Clear uint8

// The clear values.
const (
	clearNone Clear = iota
	clearLeft
	clearRight
	clearBoth
)

var clearNames = [...]string{clearNone: kwNone, clearLeft: kwLeft, clearRight: kwRight, clearBoth: "both"}

func (c Clear) String() string { return clearNames[c] }

var clearKeywords = newKeywordTable[Clear](clearNames[:], nil)

// Visibility is a computed visibility value; the zero value is visible.
type Visibility uint8

// The visibility values.
const (
	visVisible Visibility = iota
	visHidden
	visCollapse
)

var visibilityNames = [...]string{visVisible: "visible", visHidden: kwHidden, visCollapse: "collapse"}

func (v Visibility) String() string { return visibilityNames[v] }

var visibilityKeywords = newKeywordTable[Visibility](visibilityNames[:], nil)

// TextAlign is a computed text-align value; the zero value is start.
type TextAlign uint8

// The text-align values.
const (
	alignStart TextAlign = iota
	alignEnd
	alignLeft
	alignRight
	alignCenter
	alignJustify
)

var textAlignNames = [...]string{
	alignStart: kwStart, alignEnd: "end", alignLeft: kwLeft, alignRight: kwRight, alignCenter: kwCenter, alignJustify: "justify",
}

func (a TextAlign) String() string { return textAlignNames[a] }

var textAlignKeywords = newKeywordTable[TextAlign](textAlignNames[:], nil)

// WhiteSpace is a computed white-space value; the zero value is normal.
type WhiteSpace uint8

// The white-space values.
const (
	wsNormal WhiteSpace = iota
	wsPre
	wsNowrap
	wsPreWrap
	wsPreLine
)

var whiteSpaceNames = [...]string{wsNormal: kwNormal, wsPre: kwPre, wsNowrap: kwNowrap, wsPreWrap: kwPreWrap, wsPreLine: "pre-line"}

func (w WhiteSpace) String() string { return whiteSpaceNames[w] }

var whiteSpaceKeywords = newKeywordTable[WhiteSpace](whiteSpaceNames[:], nil)

// TextTransform is a computed text-transform value; the zero value is
// none.
type TextTransform uint8

// The text-transform values.
const (
	transformNone TextTransform = iota
	transformCapitalize
	transformUppercase
	transformLowercase
)

var textTransformNames = [...]string{
	transformNone: kwNone, transformCapitalize: "capitalize", transformUppercase: "uppercase", transformLowercase: "lowercase",
}

func (t TextTransform) String() string { return textTransformNames[t] }

var textTransformKeywords = newKeywordTable[TextTransform](textTransformNames[:], nil)

// VAlign is a computed vertical-align value; the zero value is baseline.
type VAlign uint8

// The vertical-align values. valignLength is a length or percentage, whose
// offset is then in Style.VAlignLen.
const (
	valignBaseline VAlign = iota
	valignSub
	valignSuper
	valignTop
	valignBottom
	valignMiddle
	valignTextTop
	valignTextBottom
	valignLength
)

var valignNames = [...]string{
	valignBaseline: kwBaseline, valignSub: kwSub, valignSuper: kwSuper, valignTop: kwTop, valignBottom: kwBottom,
	valignMiddle: kwMiddle, valignTextTop: "text-top", valignTextBottom: "text-bottom", valignLength: "",
}

func (v VAlign) String() string { return valignNames[v] }

var valignKeywords = newKeywordTable[VAlign](valignNames[:], nil)

// BorderStyle is a computed border style; the zero value is none.
type BorderStyle uint8

// The border styles.
const (
	borderNone BorderStyle = iota
	borderHidden
	borderDotted
	borderDashed
	borderSolid
	borderDouble
	borderGroove
	borderRidge
	borderInset
	borderOutset
)

var borderStyleNames = [...]string{
	borderNone: kwNone, borderHidden: kwHidden, borderDotted: "dotted", borderDashed: "dashed", borderSolid: "solid",
	borderDouble: "double", borderGroove: "groove", borderRidge: "ridge", borderInset: "inset", borderOutset: "outset",
}

func (b BorderStyle) String() string { return borderStyleNames[b] }

var borderStyleKeywords = newKeywordTable[BorderStyle](borderStyleNames[:], nil)

// ListStyle is a computed list-style-type; the zero value is disc.
type ListStyle uint8

// The list-style-type values.
const (
	listDisc ListStyle = iota
	listCircle
	listSquare
	listDecimal
	listDecimalLeadingZero
	listLowerAlpha
	listUpperAlpha
	listLowerRoman
	listUpperRoman
	listNone
)

var listStyleNames = [...]string{
	listDisc: "disc", listCircle: "circle", listSquare: "square", listDecimal: "decimal",
	listDecimalLeadingZero: "decimal-leading-zero", listLowerAlpha: "lower-alpha", listUpperAlpha: "upper-alpha",
	listLowerRoman: "lower-roman", listUpperRoman: "upper-roman", listNone: kwNone,
}

func (l ListStyle) String() string { return listStyleNames[l] }

// The CSS 2.1 numbering systems not implemented here count in decimal.
var listStyleKeywords = newKeywordTable(listStyleNames[:], map[string]ListStyle{
	"lower-latin": listLowerAlpha, "upper-latin": listUpperAlpha,
	"lower-greek": listDecimal, "armenian": listDecimal, "georgian": listDecimal,
})

// FontKerning is a computed font-kerning value; the zero value is auto.
type FontKerning uint8

// The font-kerning values.
const (
	kerningAuto FontKerning = iota
	kerningNormal
	kerningNone
)

var fontKerningKeywords = newKeywordTable[FontKerning]([]string{kerningAuto: kwAuto, kerningNormal: kwNormal, kerningNone: kwNone}, nil)

// TextRendering is a computed text-rendering value; the zero value is
// auto.
type TextRendering uint8

// The text-rendering values, in lower case.
const (
	renderingAuto TextRendering = iota
	renderingOptimizeSpeed
	renderingOptimizeLegibility
	renderingGeometricPrecision
)

var textRenderingKeywords = newKeywordTable[TextRendering]([]string{
	renderingAuto: kwAuto, renderingOptimizeSpeed: "optimizespeed", renderingOptimizeLegibility: "optimizelegibility",
	renderingGeometricPrecision: "geometricprecision",
}, nil)

// FlexDirection is a computed flex-direction; the zero value is row.
type FlexDirection uint8

// The flex directions.
const (
	flexRow FlexDirection = iota
	flexRowReverse
	flexColumn
	flexColumnReverse
)

var flexDirectionNames = [...]string{
	flexRow: "row", flexRowReverse: "row-reverse", flexColumn: "column", flexColumnReverse: "column-reverse",
}

func (d FlexDirection) String() string { return flexDirectionNames[d] }

var flexDirectionKeywords = newKeywordTable[FlexDirection](flexDirectionNames[:], nil)

// reversed returns the reverse of a forward direction, as the 2009
// box-direction: reverse makes it.
func reversed(d FlexDirection) FlexDirection {
	if d == flexColumn {
		return flexColumnReverse
	}
	return flexRowReverse
}

// FlexAlign is a computed justify-content, align-items or align-self; the
// zero value is flex-start.
type FlexAlign uint8

// The flexbox alignments. flexAuto, align-self's initial value, defers to
// the container's align-items.
const (
	flexStart FlexAlign = iota
	flexEnd
	flexCenter
	flexSpaceBetween
	flexSpaceAround
	flexSpaceEvenly
	flexStretch
	flexBaseline
	flexAuto
)

var flexAlignNames = [...]string{
	flexStart: "flex-start", flexEnd: "flex-end", flexCenter: kwCenter, flexSpaceBetween: "space-between",
	flexSpaceAround: "space-around", flexSpaceEvenly: "space-evenly", flexStretch: "stretch", flexBaseline: kwBaseline,
	flexAuto: kwAuto,
}

func (a FlexAlign) String() string { return flexAlignNames[a] }

// flexAlignKeywords also maps the keywords of the 2009 box-pack and
// box-align and the 2012 -ms-flex-pack and -ms-flex-align. auto is left to
// align-self, the one property that takes it.
var flexAlignKeywords = func() keywordTable[FlexAlign] {
	t := newKeywordTable(flexAlignNames[:], map[string]FlexAlign{
		kwStart: flexStart, kwLeft: flexStart, kwNormal: flexStart, "end": flexEnd, kwRight: flexEnd,
		"justify": flexSpaceBetween, "distribute": flexSpaceAround,
	})
	delete(t, kwAuto)
	return t
}()

// PDF standard structure types and table header scopes used by the tagger.
const (
	structFigure = "Figure"
	structDiv    = "Div"
	scopeColumn  = "Column"
	scopeRow     = "Row"
)
