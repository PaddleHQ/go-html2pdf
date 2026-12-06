package svg

import (
	"strings"

	"github.com/PaddleHQ/go-html2pdf/internal/ascii"
)

const (
	// maxEntities bounds the entity declarations honored in a DOCTYPE.
	maxEntities = 64
	// maxEntityValue bounds the length of an entity value.
	maxEntityValue = 1024
	// maxEntityName bounds the length of an entity name.
	maxEntityName = 64
	// maxEntityGrowth bounds how many bytes entity expansion may add in all
	// the documents of one parse: many references to a long value are a
	// bomb too, and nested SVG images would multiply it.
	maxEntityGrowth = 1 << 20
)

// prepare readies the source of an SVG file for the HTML parser. It removes
// a DOCTYPE with an internal subset, which the parser would stumble over,
// expands the general entities the subset declares in text and attribute
// values (some editors use them for namespace URIs and shared values), and
// drops the svg: prefix of tag names, since the parser only applies XML
// rules such as self-closing tags inside an element named svg.
func prepare(src string, sh *shared) string {
	var ents map[string]string
	if d := doctypeSpan(src); d.start >= 0 && d.hasSubset {
		if d.end < 0 {
			return src[:d.start]
		}
		ents = entityMap(d.subset)
		src = src[:d.start] + src[d.end+1:]
	}
	strip := indexFold(src, "<svg:svg") >= 0
	if len(ents) == 0 && !strip {
		return src
	}
	x := entityExpander{ents: ents, sh: sh, strip: strip}
	x.out.Grow(len(src))
	x.run(src)
	return x.out.String()
}

// doctype is the extent of a DOCTYPE in a source: start is the index of its
// "<!" (-1 when there is none) and end the index of its closing ">", or -1
// when it is not terminated. subset is the internal subset between "[" and
// "]", when hasSubset.
type doctype struct {
	start, end int
	subset     string
	hasSubset  bool
}

// doctypeSpan locates the first DOCTYPE of src.
func doctypeSpan(src string) doctype {
	start := indexFold(src, "<!doctype")
	if start < 0 {
		return doctype{start: -1, end: -1}
	}
	rest := src[start:]
	gt := strings.IndexByte(rest, '>')
	if gt < 0 {
		return doctype{start: start, end: -1}
	}
	open := strings.IndexByte(rest[:gt], '[')
	if open < 0 {
		return doctype{start: start, end: start + gt}
	}
	closing, gt := subsetEnd(rest, open)
	if closing < 0 {
		return doctype{start: start, end: -1, hasSubset: true}
	}
	return doctype{start: start, end: start + gt, subset: rest[open+1 : closing], hasSubset: true}
}

// subsetEnd finds the end of a DOCTYPE whose internal subset opens at
// s[open]: the first ] followed by optional white space and >. It returns
// the indexes of that ] and >, or -1 for both.
func subsetEnd(s string, open int) (closing, gt int) {
	for i := open; ; {
		j := strings.IndexByte(s[i:], ']')
		if j < 0 {
			return -1, -1
		}
		closing = i + j
		i = closing + 1
		k := i
		for k < len(s) && ascii.IsSpace(s[k]) {
			k++
		}
		if k < len(s) && s[k] == '>' {
			return closing, k
		}
	}
}

// entityMap returns the internal general entities declared in a DOCTYPE
// internal subset. External entities are left out, as are parameter
// entities and entities whose value holds markup or references: expanding
// those is how entity bombs work.
func entityMap(subset string) map[string]string {
	ents := map[string]string{}
	for range maxEntities {
		i := strings.Index(subset, "<!ENTITY")
		if i < 0 {
			break
		}
		var d entityDecl
		d, subset = readEntity(subset[i+8:])
		if d.stop {
			break
		}
		if _, dup := ents[d.name]; d.ok && !dup && d.safe() {
			ents[d.name] = d.value
		}
	}
	return ents
}

// entityDecl is a general entity read from a DOCTYPE internal subset: ok
// when it is an internal entity with a quoted value, stop when the subset
// cannot be read any further.
type entityDecl struct {
	name, value string
	ok, stop    bool
}

// safe reports whether the entity is small and holds no markup or
// references.
func (d *entityDecl) safe() bool {
	return !strings.ContainsAny(d.value, "&<") && len(d.value) < maxEntityValue && len(d.name) <= maxEntityName
}

// readEntity reads the entity declaration that follows "<!ENTITY" in s and
// returns the rest of s.
func readEntity(s string) (d entityDecl, rest string) {
	name, after := nextWord(s)
	kind, _ := nextWord(after)
	if kind == "" || name == "%" || kind == "SYSTEM" || kind == "PUBLIC" {
		return entityDecl{}, s
	}
	// The value must be quoted within this declaration; a quote after its
	// '>' belongs to the next one.
	head, after, closed := strings.Cut(s, ">")
	q := strings.IndexAny(head, `"'`)
	if q < 0 {
		if !closed {
			return entityDecl{stop: true}, s
		}
		return entityDecl{}, after
	}
	e := strings.IndexByte(s[q+1:], s[q])
	if e < 0 {
		return entityDecl{stop: true}, s
	}
	return entityDecl{name: name, value: s[q+1 : q+1+e], ok: true}, s[q+1+e:]
}

// nextWord returns the first run of non-white-space bytes in s and what
// follows it.
func nextWord(s string) (word, rest string) {
	i := 0
	for i < len(s) && ascii.IsSpace(s[i]) {
		i++
	}
	j := i
	for j < len(s) && !ascii.IsSpace(s[j]) {
		j++
	}
	return s[i:j], s[j:]
}

// entityExpander copies markup, substituting entity references in text and
// attribute values only: comments, CDATA sections and processing
// instructions are literal.
type entityExpander struct {
	ents  map[string]string
	sh    *shared
	strip bool // drop the svg: prefix of tag names
	out   strings.Builder
}

func (x *entityExpander) run(src string) {
	for i := 0; i < len(src); {
		switch {
		case strings.HasPrefix(src[i:], "<!--"):
			i = x.copyThrough(src, i, "-->")
		case strings.HasPrefix(src[i:], "<![CDATA["):
			i = x.copyThrough(src, i, "]]>")
		case strings.HasPrefix(src[i:], "<?"):
			i = x.copyThrough(src, i, "?>")
		case strings.HasPrefix(src[i:], "<!"):
			i = x.copyThrough(src, i, ">")
		case src[i] == '<':
			i = x.tag(src, i)
		default:
			end := len(src)
			if j := strings.IndexByte(src[i:], '<'); j >= 0 {
				end = i + j
			}
			x.expand(src[i:end], 0)
			i = end
		}
	}
}

// copyThrough copies src from i to just after the next end, or to the end of
// src, and returns where it stopped.
func (x *entityExpander) copyThrough(src string, i int, end string) int {
	stop := len(src)
	if j := strings.Index(src[i:], end); j >= 0 {
		stop = i + j + len(end)
	}
	x.out.WriteString(src[i:stop])
	return stop
}

// tag copies the tag starting at src[i], expanding its attribute values, and
// returns where it ended.
func (x *entityExpander) tag(src string, i int) int {
	x.out.WriteByte('<')
	j := i + 1
	if j < len(src) && src[j] == '/' {
		x.out.WriteByte('/')
		j++
	}
	if x.strip && len(src) >= j+len("svg:") && strings.EqualFold(src[j:j+len("svg:")], "svg:") {
		j += len("svg:")
	}
	for j < len(src) {
		c := src[j]
		x.out.WriteByte(c)
		j++
		switch c {
		case '>':
			return j
		case '"', '\'':
			k := strings.IndexByte(src[j:], c)
			if k < 0 {
				x.out.WriteString(src[j:])
				return len(src)
			}
			x.expand(src[j:j+k], c)
			x.out.WriteByte(c)
			j += k + 1
		}
	}
	return j
}

// expand copies s, replacing the references to declared entities within the
// budget. quote is the quote character of the attribute value s is in, or 0
// for text.
func (x *entityExpander) expand(s string, quote byte) {
	for {
		i := strings.IndexByte(s, '&')
		if i < 0 {
			x.out.WriteString(s)
			return
		}
		x.out.WriteString(s[:i])
		s = s[i:]
		if value, n, ok := x.reference(s, quote); ok {
			x.out.WriteString(value)
			s = s[n:]
			continue
		}
		x.out.WriteByte('&')
		s = s[1:]
	}
}

// reference resolves the entity reference at the start of s. It returns the
// replacement, escaped for the quote character of an attribute value, and
// the length of the reference; ok is false when s does not start with a
// reference to a declared entity or the growth budget is spent.
func (x *entityExpander) reference(s string, quote byte) (value string, n int, ok bool) {
	semi := strings.IndexByte(s[:min(len(s), maxEntityName+2)], ';')
	if semi < 0 {
		return "", 0, false
	}
	value, ok = x.ents[s[1:semi]]
	if !ok {
		return "", 0, false
	}
	switch quote {
	case '"':
		value = strings.ReplaceAll(value, `"`, "&quot;")
	case '\'':
		value = strings.ReplaceAll(value, "'", "&#39;")
	}
	growth := len(value) - (semi + 1)
	if growth > 0 {
		if x.sh.entityBytes+growth > maxEntityGrowth {
			return "", 0, false
		}
		x.sh.entityBytes += growth
	}
	return value, semi + 1, true
}

func indexFold(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i] == sub[0] && strings.EqualFold(s[i:i+len(sub)], sub) {
			return i
		}
	}
	return -1
}
