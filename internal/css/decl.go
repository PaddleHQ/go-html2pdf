package css

import (
	"strconv"
	"strings"

	"github.com/PaddleHQ/go-html2pdf/internal/ascii"
)

// Declaration is a single longhand property declaration.
type Declaration struct {
	Name, Value string
	Important   bool
	// Pending is set when Value holds var() and so cannot be expanded or
	// validated until the variables are known. It names the property as
	// declared (Name or a shorthand of it); Value is then the declared value,
	// unsubstituted. Computed.Resolve finishes the job.
	Pending string
	// Quirky is set when only a quirks-mode parser accepts Value, such as
	// a unitless length: a standards-mode cascade drops the declaration,
	// as QtWebKit's parser does, so an earlier one stays in force.
	Quirky bool
}

type rawDecl struct {
	name, value string // name lower-cased; value trimmed, otherwise as written
	important   bool
}

// splitDecls splits the contents of a declaration block into raw
// declarations, dropping malformed ones.
func splitDecls(s string) []rawDecl {
	var out []rawDecl
	for i := 0; i < len(s); {
		start := i
		var colon int
		var bad bool
		i, colon, bad = scanDecl(s, i)
		end := min(i, len(s))
		i = end + 1
		if colon < 0 || bad {
			continue
		}
		if d, ok := makeRawDecl(s[start:colon], s[colon+1:end]); ok {
			out = append(out, d)
		}
	}
	return out
}

// scanDecl scans the declaration starting at s[i] up to its terminating
// top-level ';' (or the end of s), returning the index of the terminator,
// the index of the first top-level ':' (-1 if none), and whether a
// top-level brace makes the declaration malformed. Blocks are skipped whole.
func scanDecl(s string, i int) (end, colon int, bad bool) {
	colon = -1
	for {
		t, j := nextToken(s, i)
		switch t.kind {
		case tkEOF:
			return len(s), colon, bad
		case tkSemicolon:
			return j - 1, colon, bad
		case tkColon:
			if colon < 0 {
				colon = j - 1 // i may still be before a comment
			}
		case tkOpenCurly, tkCloseCurly:
			bad = true
		default:
		}
		if c := closerOf(t.kind); c != tkEOF {
			j = skipBlock(s, j, c)
		}
		i = j
	}
}

// IsCustomProp reports whether name is a custom property name (--*).
func IsCustomProp(name string) bool { return len(name) > 2 && name[0] == '-' && name[1] == '-' }

// makeRawDecl builds a declaration from the text before and after its
// colon; ok is false if the name or value is invalid.
func makeRawDecl(rawName, rawValue string) (d rawDecl, ok bool) {
	name, ok := declName(rawName)
	if !ok {
		return d, false
	}
	custom := IsCustomProp(name)
	if !custom {
		name = ascii.ToLower(name)
	}
	value, important := splitImportant(strings.TrimSpace(stripComments(rawValue)))
	if !custom && (value == "" || strings.HasPrefix(name, "--")) {
		return d, false
	}
	return rawDecl{name, value, important}, true
}

// declName returns the property name in the text before a declaration's
// colon, which must be a single identifier.
func declName(s string) (string, bool) {
	name := ""
	for i := 0; ; {
		t, j := nextToken(s, i)
		switch {
		case t.kind == tkEOF:
			return name, name != ""
		case t.kind == tkWhitespace:
		case t.kind == tkIdent && name == "":
			name = t.value
		default:
			return "", false
		}
		i = j
	}
}

// splitImportant removes a trailing top-level "!important" from a
// declaration value.
func splitImportant(v string) (value string, important bool) {
	var prev, last token
	prevAt, lastAt := -1, -1
	for i := 0; ; {
		t, j := nextToken(v, i)
		if t.kind == tkEOF {
			break
		}
		if t.kind != tkWhitespace {
			prev, prevAt, last, lastAt = last, lastAt, t, j-len(t.raw)
			if c := closerOf(t.kind); c != tkEOF {
				j = skipBlock(v, j, c)
			}
		}
		i = j
	}
	if prevAt >= 0 && prev.kind == tkDelim && prev.value == "!" && last.kind == tkIdent && strings.EqualFold(last.value, "important") {
		return strings.TrimSpace(v[:prevAt]), true
	}
	return v, false
}

// ParseDeclarations parses a declaration block, such as a style attribute,
// into normalized, shorthand-expanded longhands. url() values are resolved
// against baseURL.
func ParseDeclarations(block, baseURL string) []Declaration {
	var out []Declaration
	for _, d := range splitDecls(normalizeNewlines(block)) {
		v := normValue(d.value, baseURL)
		if IsCustomProp(d.name) {
			// Custom properties cascade and inherit as written; var()
			// references in them are resolved per element (see Substitute).
			out = append(out, Declaration{Name: d.name, Value: v, Important: d.important})
			continue
		}
		if v == "" {
			continue
		}
		if strings.Contains(v, "var(") {
			out = pending(out, unprefix(d.name), v, d.important)
			continue
		}
		out = expand(out, unprefix(d.name), v, d.important)
	}
	return out
}

// unprefixable lists properties whose -webkit- prefixed form behaves like
// the standard property.
var unprefixable = ascii.Words(`border-radius border-top-left-radius border-top-right-radius border-bottom-right-radius
	border-bottom-left-radius box-sizing box-shadow background-size background-clip background-origin opacity
	transform transform-origin transition transition-property transition-duration transition-timing-function
	transition-delay animation animation-name animation-duration animation-timing-function animation-delay
	animation-iteration-count animation-direction animation-fill-mode column-count column-gap column-width columns
	column-rule column-span flex flex-direction flex-wrap flex-flow flex-grow flex-shrink flex-basis justify-content
	align-items align-self align-content order hyphens tab-size filter backface-visibility perspective
	font-feature-settings font-kerning text-size-adjust user-select appearance print-color-adjust`)

func unprefix(name string) string {
	if rest, ok := strings.CutPrefix(name, "-webkit-"); ok && unprefixable.Has(rest) {
		return rest
	}
	return name
}

// Sides names the four sides of a box in the order the box shorthands give
// them: top, right, bottom, left.
var Sides = [4]string{kwTop, kwRight, kwBottom, kwLeft}

// RadiusLonghands are the border-radius longhands, one per corner, starting
// at the top left and going clockwise.
var RadiusLonghands = [4]string{
	"border-top-left-radius", "border-top-right-radius",
	"border-bottom-right-radius", "border-bottom-left-radius",
}

// shorthands maps each shorthand to its longhands, in the order
// shorthandValues produces their values.
var shorthands = func() map[string][]string {
	m := map[string][]string{
		"border-radius":    RadiusLonghands[:],
		propFont:           {"font-style", "font-variant", "font-weight", "font-size", "line-height", "font-family"},
		propBackground:     {"background-color", "background-image", "background-repeat", "background-position", "background-size"},
		"list-style":       {"list-style-type", "list-style-position", "list-style-image"},
		propTextDecoration: {propTextDecorationLine},
		propOverflow:       {"overflow-x", "overflow-y"},
		"break-before":     {"page-break-before"},
		"break-after":      {"page-break-after"},
		propBreakInside:    {"page-break-inside"},
		"outline":          nil,
	}
	for _, s := range Sides {
		m["margin"] = append(m["margin"], "margin-"+s)
		m["padding"] = append(m["padding"], "padding-"+s)
		for _, p := range [3]string{propWidth, "style", propColor} {
			m["border-"+p] = append(m["border-"+p], "border-"+s+"-"+p)
			m["border-"+s] = append(m["border-"+s], "border-"+s+"-"+p)
			m["border"] = append(m["border"], "border-"+s+"-"+p)
		}
	}
	return m
}()

var (
	borderStyles = ascii.Words("none hidden dotted dashed solid double groove ridge inset outset")
	fontSizes    = ascii.Words("xx-small x-small small medium large x-large xx-large xxx-large larger smaller")
	fontStretch  = ascii.Words("ultra-condensed extra-condensed condensed semi-condensed semi-expanded expanded extra-expanded ultra-expanded")
	bgRepeats    = ascii.Words("repeat repeat-x repeat-y no-repeat space round")
	bgIgnored    = ascii.Words("scroll fixed local border-box padding-box content-box")
	bgPositions  = ascii.Words("left right top bottom center")
)

// expand appends the longhand declarations for name: v to dst. Invalid
// shorthand values are dropped.
func expand(dst []Declaration, name, v string, imp bool) []Declaration {
	longs, isShorthand := shorthands[name]
	if !isShorthand {
		if lv, ok := longhandValue(name, v); ok {
			lv, quirky := quirksValue(name, lv)
			if validLonghand(name, lv) {
				dst = append(dst, Declaration{Name: name, Value: lv, Important: imp, Quirky: quirky})
			}
		}
		return dst
	}
	if isWide(v) {
		return appendAll(dst, longs, v, imp)
	}
	var buf [12]string
	if vals, ok := shorthandValues(buf[:0], name, v); ok && len(vals) == len(longs) {
		quirky := quirkyLonghands(longs, vals)
		if !validLonghands(longs, vals) {
			return dst
		}
		n := len(dst)
		dst = appendLongs(dst, longs, vals, imp)
		if quirky {
			for i := n; i < len(dst); i++ {
				dst[i].Quirky = true // one quirky component makes the whole shorthand so
			}
		}
	}
	return dst
}

// longhandValue returns the value stored for the longhand name: v.
func longhandValue(name, v string) (value string, ok bool) {
	switch name {
	case RadiusLonghands[0], RadiusLonghands[1], RadiusLonghands[2], RadiusLonghands[3]:
		// Keep the horizontal radius only.
		if f := fields(v); len(f) > 0 {
			return f[0], true
		}
		return "", false
	case propTextDecorationLine:
		if isWide(v) {
			return v, true
		}
		return decorationLine(v), true
	default:
		return v, true
	}
}

// shorthandValues appends the values of the shorthand name: v to buf, in
// the order of its longhands in shorthands; ok is false if v is invalid.
func shorthandValues(buf []string, name, v string) (vals []string, ok bool) {
	switch name {
	case "margin", "padding", "border-width", "border-style", "border-color":
		return appendBox(buf, fields(v))
	case "border-radius":
		return appendBox(buf, fields(splitTop(v, '/')[0]))
	case "border", "border-top", "border-right", "border-bottom", "border-left":
		return appendBorder(buf, name, v)
	case propFont, propBackground, "list-style":
		return appendParts(buf, name, v)
	case propTextDecoration:
		return append(buf, decorationLine(v)), true
	case propOverflow:
		return appendOverflow(buf, fields(v))
	case "break-before", "break-after", propBreakInside:
		pb, ok := breakValue(name, v)
		return append(buf, pb), ok
	default: // outline: not rendered, so it has no longhands
		return buf, true
	}
}

// appendParts appends the values of the font, background or list-style
// shorthand.
func appendParts(buf []string, name, v string) (vals []string, ok bool) {
	switch name {
	case propFont:
		f, valid := fontParts(v)
		return append(buf, f[:]...), valid
	case propBackground:
		f, valid := backgroundParts(v)
		return append(buf, f[:]...), valid
	default: // list-style
		f, valid := listStyleParts(v)
		return append(buf, f[:]...), valid
	}
}

// appendBox appends the top, right, bottom and left values spread from one
// to four values f.
func appendBox(buf, f []string) (vals []string, ok bool) {
	q, ok := boxValues(f)
	return append(buf, q[:]...), ok
}

// appendBorder appends the width, style and color of border or a
// border-<side> shorthand, once per side it sets.
func appendBorder(buf []string, name, v string) (vals []string, ok bool) {
	w, s, c, ok := borderParts(v)
	n := 1
	if name == "border" {
		n = len(Sides)
	}
	for range n {
		buf = append(buf, w, s, c)
	}
	return buf, ok
}

// appendOverflow appends overflow-x and overflow-y from one or two values.
func appendOverflow(buf, f []string) (vals []string, ok bool) {
	if len(f) == 1 {
		return append(buf, f[0], f[0]), true
	}
	return append(buf, f...), len(f) == 2
}

// appendAll appends one declaration per longhand, all with the value v.
func appendAll(dst []Declaration, longs []string, v string, imp bool) []Declaration {
	for _, l := range longs {
		dst = append(dst, Declaration{Name: l, Value: v, Important: imp})
	}
	return dst
}

// appendLongs appends one declaration per longhand with the matching value.
func appendLongs(dst []Declaration, longs, vals []string, imp bool) []Declaration {
	for i, l := range longs {
		dst = append(dst, Declaration{Name: l, Value: vals[i], Important: imp})
	}
	return dst
}

// boxValues spreads one to four values over top, right, bottom and left.
func boxValues(f []string) (q [4]string, ok bool) {
	switch len(f) {
	case 1:
		return [4]string{f[0], f[0], f[0], f[0]}, true
	case 2:
		return [4]string{f[0], f[1], f[0], f[1]}, true
	case 3:
		return [4]string{f[0], f[1], f[2], f[1]}, true
	case 4:
		return [4]string{f[0], f[1], f[2], f[3]}, true
	}
	return q, false
}

// breakValue maps a break-before, break-after or break-inside value to the
// page-break-* value it stands for. ok is false for the column and region
// values and for invalid ones, which then leave an earlier page-break-*
// declaration in force.
func breakValue(name, v string) (pb string, ok bool) {
	switch v {
	case kwAuto:
		return kwAuto, true
	case kwAvoid, "avoid-page":
		return kwAvoid, true
	case "page", "always", kwLeft, kwRight, "recto", "verso":
		return "always", name != propBreakInside
	}
	return "", false
}

// setOnce stores t in *dst unless *seen is already set; it reports
// whether it stored the value.
func setOnce(dst *string, seen *bool, t string) bool {
	if *seen {
		return false
	}
	*dst, *seen = t, true
	return true
}

func isBorderWidth(t string) bool {
	return t == "thin" || t == kwMedium || t == "thick" || isLength(t)
}

func borderParts(v string) (w, s, c string, ok bool) {
	w, s, c = kwMedium, kwNone, "currentcolor"
	var hw, hs, hc bool
	f := fields(v)
	if len(f) == 0 || len(f) > 3 {
		return "", "", "", false
	}
	for _, t := range f {
		switch {
		case borderStyles.Has(t):
			ok = setOnce(&s, &hs, t)
		case isBorderWidth(t):
			ok = setOnce(&w, &hw, t)
		default:
			ok = setOnce(&c, &hc, t)
		}
		if !ok {
			return "", "", "", false
		}
	}
	return w, s, c, true
}

// fontWord is the kind of a word that may precede the size in the font
// shorthand.
type fontWord uint8

// The font word kinds.
const (
	fontWordOther fontWord = iota
	fontWordIgnored
	fontWordStyle
	fontWordVariant
	fontWordWeight
)

// fontWordKind classifies a word of the font shorthand before the size;
// fontWordOther covers numeric weights, which depend on their position.
func fontWordKind(f string) fontWord {
	switch {
	case f == kwNormal, fontStretch.Has(f), isAngle(f):
		return fontWordIgnored
	case f == "italic" || f == "oblique":
		return fontWordStyle
	case f == "small-caps":
		return fontWordVariant
	case f == kwBold || f == kwBolder || f == kwLighter:
		return fontWordWeight
	}
	return fontWordOther
}

// isAngle reports whether f is an angle in degrees, as after oblique.
func isAngle(f string) bool {
	t, whole := firstToken(f)
	return whole && t.kind == tkDimension && t.unit == "deg"
}

// isFontWeightNumber reports whether f is a numeric font weight.
func isFontWeightNumber(f string) bool {
	n, err := strconv.Atoi(f)
	return err == nil && n >= 1 && n <= 1000
}

// fontPrefix reads the style, variant and weight words that precede the
// size in the font shorthand t, returning the index of the first other
// token.
func fontPrefix(t []string) (style, variant, weight string, i int) {
	style, variant, weight = kwNormal, kwNormal, kwNormal
	for ; i < len(t); i++ {
		switch f := t[i]; fontWordKind(f) {
		case fontWordIgnored:
		case fontWordStyle:
			style = f
		case fontWordVariant:
			variant = f
		case fontWordWeight:
			weight = f
		default:
			// A bare number before the size is a weight.
			if isFontWeightNumber(f) && i+1 < len(t) {
				weight = f
				continue
			}
			return style, variant, weight, i
		}
	}
	return style, variant, weight, i
}

// fontParts parses the font shorthand into style, variant, weight, size,
// line-height and family.
func fontParts(v string) (out [6]string, ok bool) {
	lineHeight := kwNormal
	t := tokens(v, true)
	style, variant, weight, i := fontPrefix(t)
	if i >= len(t) {
		return out, false
	}
	size := t[i]
	i++
	if !fontSizes.Has(size) && !isLength(size) {
		return out, false
	}
	if i+1 < len(t) && t[i] == "/" {
		lineHeight = t[i+1]
		i += 2
	}
	if i >= len(t) {
		return out, false
	}
	family := strings.Join(t[i:], " ")
	return [6]string{style, variant, weight, size, lineHeight, family}, true
}

type bgLayer struct {
	color, image, repeat, position, size string
}

// bgSize reads the one or two size tokens following the '/' at t[i],
// returning them and the index of the last token used.
func bgSize(t []string, i int) (sz []string, last int) {
	for i+1 < len(t) && len(sz) < 2 {
		n := t[i+1]
		if n != kwAuto && n != "cover" && n != "contain" && !isLength(n) {
			break
		}
		sz = append(sz, n)
		i++
		if n == "cover" || n == "contain" {
			break
		}
	}
	return sz, i
}

// isBgImage reports whether a background token is an image (or none).
func isBgImage(f string) bool {
	if f == kwNone {
		return true
	}
	switch funcName(f) {
	case "image-set", "image":
		return true
	default:
		return isListImage(f)
	}
}

// setIfEmpty stores v in *dst unless it already holds a value; it reports
// whether it stored v.
func setIfEmpty(dst *string, v string) bool {
	if *dst != "" {
		return false
	}
	*dst = v
	return true
}

// bgToken is what addToken found: a token it stored in the layer (or
// ignored), a position or a repeat keyword.
type bgToken uint8

// The bgToken values.
const (
	bgStored bgToken = iota
	bgPosition
	bgRepeat
)

// addToken assigns the background token t[i] to the layer, or reports
// that it is a position or repeat keyword for the caller to collect. It
// returns the index of the last token used and false if the token makes
// the layer invalid.
func (l *bgLayer) addToken(t []string, i int) (kind bgToken, last int, ok bool) {
	switch f := t[i]; {
	case f == "/":
		sz, end := bgSize(t, i)
		if len(sz) == 0 || l.size != "" {
			return bgStored, end, false
		}
		l.size = strings.Join(sz, " ")
		return bgStored, end, true
	case isBgImage(f):
		return bgStored, i, setIfEmpty(&l.image, f)
	case bgRepeats.Has(f):
		return bgRepeat, i, true
	case bgIgnored.Has(f):
		return bgStored, i, true
	case bgPositions.Has(f) || isLength(f):
		return bgPosition, i, true
	default:
		return bgStored, i, setIfEmpty(&l.color, f)
	}
}

func parseBgLayer(layer string) (l bgLayer, ok bool) {
	t := tokens(layer, true)
	if len(t) == 0 {
		return l, false
	}
	var pos, rep []string
	for i := 0; i < len(t); i++ {
		var kind bgToken
		if kind, i, ok = l.addToken(t, i); !ok {
			return l, false
		}
		switch kind {
		case bgPosition:
			pos = append(pos, t[i])
		case bgRepeat:
			rep = append(rep, t[i])
		case bgStored:
		}
	}
	if len(pos) > 4 || len(rep) > 2 {
		return l, false
	}
	l.position = strings.Join(pos, " ")
	l.repeat = strings.Join(rep, " ")
	return l, true
}

// backgroundParts parses the background shorthand into color, image,
// repeat, position and size. With multiple layers the top (first) layer
// supplies the image and the final layer the color.
func backgroundParts(v string) (out [5]string, ok bool) {
	layers := splitTop(v, ',')
	l, ok := parseBgLayer(layers[0])
	if !ok {
		return out, false
	}
	if len(layers) > 1 {
		last, ok := parseBgLayer(layers[len(layers)-1])
		if !ok {
			return out, false
		}
		l.color = last.color
	}
	out = [5]string{"transparent", kwNone, "repeat", "0% 0%", kwAuto}
	for i, s := range [5]string{l.color, l.image, l.repeat, l.position, l.size} {
		if s != "" {
			out[i] = s
		}
	}
	return out, true
}

// isListImage reports whether a list-style token is an image.
func isListImage(t string) bool {
	name := funcName(t)
	return name == "url" || strings.HasSuffix(name, "gradient")
}

func listStyleParts(v string) (out [3]string, ok bool) {
	typ, pos, img := "", "outside", kwNone
	none := false
	f := fields(v)
	if len(f) == 0 {
		return out, false
	}
	for _, t := range f {
		switch {
		case t == "inside" || t == "outside":
			pos = t
		case t == kwNone:
			none = true
		case isListImage(t):
			img = t
		default:
			if typ != "" {
				return out, false
			}
			typ = t
		}
	}
	if typ == "" {
		typ = defaultListType(none)
	}
	return [3]string{typ, pos, img}, true
}

// defaultListType is the list-style-type set by a list-style shorthand
// without one: none if the shorthand said none, otherwise disc.
func defaultListType(none bool) string {
	if none {
		return kwNone
	}
	return kwDisc
}

// decorationLine reduces a text-decoration value to its line keywords.
func decorationLine(v string) string {
	var out []string
	for _, t := range fields(v) {
		if t != "underline" && t != "overline" && t != "line-through" {
			continue
		}
		dup := false
		for _, o := range out {
			dup = dup || o == t
		}
		if !dup {
			out = append(out, t)
		}
	}
	if len(out) == 0 {
		return kwNone
	}
	return strings.Join(out, " ")
}
