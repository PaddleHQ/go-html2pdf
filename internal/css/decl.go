package css

import (
	"strconv"
	"strings"
)

// Declaration is a single longhand property declaration.
type Declaration struct {
	Name, Value string
	Important   bool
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
// the index of the first top-level ':' (-1 if none), and whether a brace
// makes the declaration malformed.
func scanDecl(s string, i int) (end, colon int, bad bool) {
	colon, depth := -1, 0
	for i < len(s) {
		if j, skipped := skipQuoted(s, i); skipped {
			i = j
			continue
		}
		switch c := s[i]; c {
		case '{', '}':
			bad = true
		case '(', '[':
			depth++
		case ')', ']':
			depth = max(depth-1, 0)
		case ';', ':':
			if depth != 0 {
				break
			}
			if c == ';' {
				return i, colon, bad
			}
			if colon < 0 {
				colon = i
			}
		}
		i++
	}
	return i, colon, bad
}

// makeRawDecl builds a declaration from the text before and after its
// colon; ok is false if the name or value is invalid.
func makeRawDecl(rawName, rawValue string) (d rawDecl, ok bool) {
	name := strings.TrimSpace(rawName)
	custom := IsCustomProp(name)
	if !custom {
		name = lower(name)
	}
	value := strings.TrimSpace(rawValue)
	important := false
	if k := strings.LastIndexByte(value, '!'); k >= 0 && strings.EqualFold(strings.TrimSpace(value[k+1:]), "important") {
		important = true
		value = strings.TrimSpace(value[:k])
	}
	if custom {
		if !validCustomName(name) {
			return d, false
		}
	} else if !validPropName(name) || value == "" {
		return d, false
	}
	return rawDecl{name, value, important}, true
}

func validPropName(s string) bool {
	if s == "" || strings.HasPrefix(s, "--") {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c < 'a' || c > 'z') && !isDigit(c) && c != '-' && c != '_' {
			return false
		}
	}
	return true
}

// parseDecls parses a declaration block into normalised longhands.
func parseDecls(block, base string) []Declaration {
	var out []Declaration
	for _, d := range splitDecls(block) {
		v := normValue(d.value, base)
		if IsCustomProp(d.name) {
			// Custom properties cascade and inherit as written; var()
			// references in them are resolved per element (see Substitute).
			out = append(out, Declaration{d.name, v, d.important})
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

// ParseInline parses the contents of a style attribute into
// shorthand-expanded declarations.
func ParseInline(style string, baseURL string) []Declaration {
	return parseDecls(stripComments(style), baseURL)
}

// unprefixable lists properties whose -webkit- prefixed form behaves like
// the standard property.
var unprefixable = wordSet(`border-radius border-top-left-radius border-top-right-radius border-bottom-right-radius
	border-bottom-left-radius box-sizing box-shadow background-size background-clip background-origin opacity
	transform transform-origin transition transition-property transition-duration transition-timing-function
	transition-delay animation animation-name animation-duration animation-timing-function animation-delay
	animation-iteration-count animation-direction animation-fill-mode column-count column-gap column-width columns
	column-rule column-span flex flex-direction flex-wrap flex-flow flex-grow flex-shrink flex-basis justify-content
	align-items align-self align-content order hyphens tab-size filter backface-visibility perspective
	font-feature-settings font-kerning text-size-adjust user-select appearance print-color-adjust`)

func wordSet(s string) map[string]bool {
	m := map[string]bool{}
	for w := range strings.FieldsSeq(s) {
		m[w] = true
	}
	return m
}

func unprefix(name string) string {
	if rest, ok := strings.CutPrefix(name, "-webkit-"); ok && unprefixable[rest] {
		return rest
	}
	return name
}

var sides = [4]string{kwTop, kwRight, kwBottom, kwLeft}

var corners = [4]string{
	"border-top-left-radius", "border-top-right-radius",
	"border-bottom-right-radius", "border-bottom-left-radius",
}

// shorthands maps each shorthand to its longhands, used when the value is a
// CSS-wide keyword such as inherit.
var shorthands = func() map[string][]string {
	m := map[string][]string{
		"border-radius":    corners[:],
		propFont:           {"font-style", "font-variant", "font-weight", "font-size", "line-height", "font-family"},
		propBackground:     {"background-color", "background-image", "background-repeat", "background-position", "background-size"},
		"list-style":       {"list-style-type", "list-style-position", "list-style-image"},
		propTextDecoration: {propTextDecorationLine},
		propOverflow:       {"overflow-x", "overflow-y"},
		"break-before":     {"page-break-before"},
		"break-after":      {"page-break-after"},
		propBreakInside:    {"page-break-inside"},
	}
	for _, s := range sides {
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
	borderStyles = wordSet("none hidden dotted dashed solid double groove ridge inset outset")
	fontSizes    = wordSet("xx-small x-small small medium large x-large xx-large xxx-large larger smaller")
	fontStretch  = wordSet("ultra-condensed extra-condensed condensed semi-condensed semi-expanded expanded extra-expanded ultra-expanded")
	bgRepeats    = wordSet("repeat repeat-x repeat-y no-repeat space round")
	bgIgnored    = wordSet("scroll fixed local border-box padding-box content-box")
	bgPositions  = wordSet("left right top bottom center")
)

// expand appends the longhand declarations for name: v to dst. Invalid
// shorthand values are dropped.
//
// The helpers are called directly, not through a table of functions, so
// that escape analysis can keep a caller's scratch dst on the stack (see
// ResolvePending).
func expand(dst []Declaration, name, v string, imp bool) []Declaration {
	longs, isShorthand := shorthands[name]
	if isShorthand && isWide(v) {
		return appendAll(dst, longs, v, imp)
	}
	switch name {
	case "margin", "padding", "border-width", "border-style", "border-color":
		return expandBox(dst, longs, fields(v), imp)
	case "border", "border-top", "border-right", "border-bottom", "border-left":
		return expandBorder(dst, longs, v, imp)
	case "border-radius":
		return expandBox(dst, longs, fields(splitTop(v, '/')[0]), imp)
	case corners[0], corners[1], corners[2], corners[3]:
		return expandCorner(dst, name, v, imp)
	case propFont, propBackground, "list-style":
		return expandParts(dst, name, longs, v, imp)
	case propTextDecoration, propTextDecorationLine, propOverflow, "outline":
		return expandSimple(dst, name, longs, v, imp)
	case "break-before", "break-after", propBreakInside:
		return append(dst, Declaration{"page-" + name, breakValue(name, v), imp})
	}
	return append(dst, Declaration{name, v, imp})
}

// appendAll appends one declaration per longhand, all with the value v.
func appendAll(dst []Declaration, longs []string, v string, imp bool) []Declaration {
	for _, l := range longs {
		dst = append(dst, Declaration{l, v, imp})
	}
	return dst
}

// appendLongs appends one declaration per longhand with the matching value.
func appendLongs(dst []Declaration, longs, vals []string, imp bool) []Declaration {
	for i, l := range longs {
		dst = append(dst, Declaration{l, vals[i], imp})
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

// expandBox expands the four-sided margin, padding, border-width,
// border-style, border-color and border-radius from their values f.
func expandBox(dst []Declaration, longs, f []string, imp bool) []Declaration {
	q, ok := boxValues(f)
	if !ok {
		return dst
	}
	return appendLongs(dst, longs, q[:], imp)
}

// expandBorder expands border and border-top, -right, -bottom and -left.
func expandBorder(dst []Declaration, longs []string, v string, imp bool) []Declaration {
	w, s, c, ok := borderParts(v)
	if !ok {
		return dst
	}
	for _, l := range longs {
		switch {
		case strings.HasSuffix(l, "-width"):
			dst = append(dst, Declaration{l, w, imp})
		case strings.HasSuffix(l, "-style"):
			dst = append(dst, Declaration{l, s, imp})
		default:
			dst = append(dst, Declaration{l, c, imp})
		}
	}
	return dst
}

// expandCorner handles the longhand border-*-radius properties.
func expandCorner(dst []Declaration, name, v string, imp bool) []Declaration {
	// Keep the horizontal radius only.
	if f := fields(v); len(f) > 0 {
		dst = append(dst, Declaration{name, f[0], imp})
	}
	return dst
}

// expandParts expands the font, background and list-style shorthands.
func expandParts(dst []Declaration, name string, longs []string, v string, imp bool) []Declaration {
	switch name {
	case propFont:
		if f, ok := fontParts(v); ok {
			dst = appendLongs(dst, longs, f[:], imp)
		}
	case propBackground:
		if f, ok := backgroundParts(v); ok {
			dst = appendLongs(dst, longs, f[:], imp)
		}
	default: // list-style
		if f, ok := listStyleParts(v); ok {
			dst = appendLongs(dst, longs, f[:], imp)
		}
	}
	return dst
}

// expandSimple expands text-decoration (whose only longhand is
// text-decoration-line), text-decoration-line, overflow (overflow-x and
// overflow-y, from one or two values) and outline, which is not rendered
// and so dropped.
func expandSimple(dst []Declaration, name string, longs []string, v string, imp bool) []Declaration {
	switch name {
	case propTextDecoration:
		return append(dst, Declaration{longs[0], decorationLine(v), imp})
	case propTextDecorationLine:
		if isWide(v) {
			return append(dst, Declaration{name, v, imp})
		}
		return append(dst, Declaration{name, decorationLine(v), imp})
	case propOverflow:
		switch f := fields(v); len(f) {
		case 1:
			dst = append(dst, Declaration{longs[0], f[0], imp}, Declaration{longs[1], f[0], imp})
		case 2:
			dst = append(dst, Declaration{longs[0], f[0], imp}, Declaration{longs[1], f[1], imp})
		}
	}
	return dst
}

// breakValue maps a break-before, break-after or break-inside value to
// the page-break-* value it stands for.
func breakValue(name, v string) string {
	if name == propBreakInside {
		if v == kwAvoid || v == "avoid-page" {
			return kwAvoid
		}
		return kwAuto
	}
	switch v {
	case "page", "always", kwLeft, kwRight, "recto", "verso":
		return "always"
	case kwAvoid, "avoid-page":
		return kwAvoid
	}
	return kwAuto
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
	return t == "thin" || t == "medium" || t == "thick" || isLength(t)
}

func borderParts(v string) (w, s, c string, ok bool) {
	w, s, c = "medium", kwNone, "currentcolor"
	var hw, hs, hc bool
	f := fields(v)
	if len(f) == 0 || len(f) > 3 {
		return "", "", "", false
	}
	for _, t := range f {
		switch {
		case borderStyles[t]:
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

// Kinds of the words that may precede the size in the font shorthand.
const (
	fontWordOther = iota
	fontWordIgnored
	fontWordStyle
	fontWordVariant
	fontWordWeight
)

// fontWordKind classifies a word of the font shorthand before the size;
// fontWordOther covers numeric weights, which depend on their position.
func fontWordKind(f string) int {
	switch {
	case f == kwNormal, fontStretch[f], strings.HasSuffix(f, "deg"):
		return fontWordIgnored
	case f == "italic" || f == "oblique":
		return fontWordStyle
	case f == "small-caps":
		return fontWordVariant
	case f == "bold" || f == "bolder" || f == "lighter":
		return fontWordWeight
	}
	return fontWordOther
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
	if !fontSizes[size] && !isLength(size) {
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
	return f == kwNone || strings.HasPrefix(f, "url(") || strings.Contains(f, "gradient(") ||
		strings.HasPrefix(f, "image-set(") || strings.HasPrefix(f, "image(")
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

// What addToken found: a token it stored in the layer (or ignored), a
// position or a repeat keyword.
const (
	bgStored = iota
	bgPosition
	bgRepeat
)

// addToken assigns the background token t[i] to the layer, or reports
// that it is a position or repeat keyword for the caller to collect. It
// returns the index of the last token used and false if the token makes
// the layer invalid.
func (l *bgLayer) addToken(t []string, i int) (kind, last int, ok bool) {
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
	case bgRepeats[f]:
		return bgRepeat, i, true
	case bgIgnored[f]:
		return bgStored, i, true
	case bgPositions[f] || isLength(f):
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
	// pos and rep stay local slices so the compiler can grow them on the
	// stack.
	var pos, rep []string
	for i := 0; i < len(t); i++ {
		var kind int
		if kind, i, ok = l.addToken(t, i); !ok {
			return l, false
		}
		switch kind {
		case bgPosition:
			pos = append(pos, t[i])
		case bgRepeat:
			rep = append(rep, t[i])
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
	return strings.HasPrefix(t, "url(") || strings.Contains(t, "gradient(")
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
