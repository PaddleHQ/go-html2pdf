package layout

// CSS keywords that the style computation and the layout both test for.
const (
	kwNone         = "none"
	kwAuto         = "auto"
	kwNormal       = "normal"
	kwInherit      = "inherit"
	kwInitial      = "initial"
	kwHidden       = "hidden"
	kwLeft         = "left"
	kwRight        = "right"
	kwCenter       = "center"
	kwTop          = "top"
	kwBottom       = "bottom"
	kwMiddle       = "middle"
	kwBaseline     = "baseline"
	kwSuper        = "super"
	kwSub          = "sub"
	kwStart        = "start"
	kwStretch      = "stretch"
	kwRTL          = "rtl"
	kwRow          = "row"
	kwFlexStart    = "flex-start"
	kwFlexEnd      = "flex-end"
	kwSpaceBetween = "space-between"
	kwSpaceAround  = "space-around"
	kwSpaceEvenly  = "space-evenly"
	kwStatic       = "static"
	kwAbsolute     = "absolute"
	kwPre          = "pre"
	kwPreWrap      = "pre-wrap"
	kwNowrap       = "nowrap"
)

// Values of the display property.
const (
	displayBlock            = "block"
	displayInline           = "inline"
	displayInlineBlock      = "inline-block"
	displayFlex             = "flex"
	displayInlineFlex       = "inline-flex"
	displayTable            = "table"
	displayInlineTable      = "inline-table"
	displayTableRow         = "table-row"
	displayTableRowGroup    = "table-row-group"
	displayTableHeaderGroup = "table-header-group"
	displayTableFooterGroup = "table-footer-group"
	displayTableCell        = "table-cell"
	displayTableCaption     = "table-caption"
)

// valignLength is Style.VAlign for a vertical-align given as a length or
// percentage (the offset is then in Style.VAlignLen).
const valignLength = "length"
