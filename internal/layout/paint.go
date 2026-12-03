package layout

import (
	"github.com/PaddleHQ/go-html2pdf/internal/font"
)

// ItemKind identifies a display list entry.
type ItemKind uint8

// The display list item kinds.
const (
	INone    ItemKind = iota // placeholder, ignored
	IRect                    // background and/or borders
	IText                    // a run of text on one line
	IImage                   // replaced image
	ILink                    // hyperlink area (URL)
	IAnchor                  // named destination (URL = name) at Y
	IHeading                 // h1–h6 (Level, Text) at Y
	IEllipse                 // filled (Level 0) or stroked (Level 1) ellipse
	ICheck                   // checkbox (Level 0) or radio button (Level 1)
	IField                   // form field: Level 0 text, 1 multi-line text, 2 checkbox
	// IClipPush starts clipping the items that follow to its rectangle,
	// rounded by Deco.Radius when Deco is set (overflow other than visible);
	// a matching IClipPop ends it. Pairs nest and are balanced in a layout
	// result and on every page of a Pager.
	IClipPush
	IClipPop
)

// Deco holds the less common decoration of a rectangle.
type Deco struct {
	BW     [4]float64
	BS     [4]BorderStyle
	BC     [4]Color
	Radius [4][2]float64 // horizontal and vertical radius per corner, from the top left
	Alpha  float64
	// background image
	Img, Repeat, Pos, Size string
	IW, IH                 float64
}

// Item is one entry of the display list, in document pixel coordinates.
type Item struct {
	Kind       ItemKind
	X, Y, W, H float64
	Color      Color
	Text       string
	Face       *font.Face
	Size, Base float64
	LetterSp   float64
	WordSp     float64
	URL        string
	Level      int
	On         bool
	Kern       bool // IText: apply the face's pair kerning
	Deco       *Deco
}
