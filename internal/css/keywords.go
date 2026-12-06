package css

// CSS keywords that the parser, shorthand expansion and presentational
// hints compare against or produce.
const (
	kwAll     = "all"
	kwAuto    = "auto"
	kwAvoid   = "avoid"
	kwBold    = "bold"
	kwBolder  = "bolder"
	kwBottom  = "bottom"
	kwCenter  = "center"
	kwDisc    = "disc"
	kwLeft    = "left"
	kwLighter = "lighter"
	kwMedium  = "medium"
	kwMiddle  = "middle"
	kwNone    = "none"
	kwNormal  = "normal"
	kwNot     = "not"
	kwRight   = "right"
	kwTop     = "top"
)

// Property and media feature names.
const (
	propBackground         = "background"
	propBreakInside        = "break-inside"
	propColor              = "color"
	propFont               = "font"
	propHeight             = "height"
	propOverflow           = "overflow"
	propTextDecoration     = "text-decoration"
	propTextDecorationLine = "text-decoration-line"
	propWidth              = "width"
)

// Pseudo-element names, as stored in selector.pseudo and accepted by
// Cascade.ComputePseudo.
const (
	pseudoBefore = "before"
	pseudoAfter  = "after"
)

// HTML tag names with presentational hints of their own.
const (
	tagFont  = "font"
	tagTable = "table"
)
