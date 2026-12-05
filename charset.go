package html2pdf

import (
	"bytes"
	"mime"
	"strings"
	"unicode/utf8"

	"github.com/PaddleHQ/go-html2pdf/internal/ascii"

	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/htmlindex"
)

// decodeText converts a fetched document to UTF-8. The charset is taken
// from a BOM, the Content-Type, a <meta> declaration, the --encoding
// default, and finally guessed.
func decodeText(data []byte, contentType, fallback string, sniffMeta bool) string {
	if label, n := bomCharset(data); label != "" {
		return decodeCharset(data[n:], label)
	}
	charset := ""
	if _, params, err := mime.ParseMediaType(contentType); err == nil && knownLabel(params["charset"]) {
		charset = params["charset"]
	}
	if charset == "" && sniffMeta {
		charset = metaCharset(data)
	}
	if charset == "" {
		charset = fallback
	}
	return decodeCharset(data, charset)
}

// bomCharset returns the charset a UTF-8 or UTF-16 byte order mark at the
// start of data names, and the length of the mark.
func bomCharset(data []byte) (label string, n int) {
	switch {
	case bytes.HasPrefix(data, []byte{0xEF, 0xBB, 0xBF}):
		return "utf-8", 3
	case bytes.HasPrefix(data, []byte{0xFF, 0xFE}):
		return "utf-16le", 2
	case bytes.HasPrefix(data, []byte{0xFE, 0xFF}):
		return "utf-16be", 2
	}
	return "", 0
}

// knownLabel reports whether label names an encoding. Labels match in
// ASCII case only, which htmlindex does not check.
func knownLabel(label string) bool {
	for i := range len(label) {
		if label[i] >= utf8.RuneSelf {
			return false
		}
	}
	_, err := htmlindex.Get(label)
	return err == nil
}

// metaCharset returns the encoding label the first <meta> element in data
// that names a known encoding declares, or "". It follows the HTML
// standard's prescan: comments and other markup are skipped whole, so a
// <meta> inside a comment or an attribute value does not count, and names
// are compared in ASCII case only. Unlike the standard, it reads the whole
// document, as QtWebKit honours a <meta> anywhere, even in the body.
func metaCharset(data []byte) string {
	head := data
	for i := 0; i < len(head); {
		label, n := prescan(head[i:])
		if label != "" {
			return label
		}
		if n == 0 {
			return ""
		}
		i += n
	}
	return ""
}

// prescan reads the markup at the start of b and returns the label it
// declares, if it is a <meta> element, and its length: 0 when it does not
// end within b.
func prescan(b []byte) (label string, n int) {
	switch {
	case bytes.HasPrefix(b, []byte("<!--")):
		// the dashes of "<!--" may end the comment too
		if end := bytes.Index(b[2:], []byte("-->")); end >= 0 {
			return "", 2 + end + 3
		}
		return "", 0
	case isMetaStart(b):
		label, n := metaTagCharset(b[5:])
		return label, 5 + n
	case isTagStart(b):
		return "", skipTag(b)
	case len(b) > 1 && b[0] == '<' && strings.IndexByte("!/?", b[1]) >= 0:
		return "", bytes.IndexByte(b, '>') + 1
	}
	return "", 1
}

// isMetaStart reports whether b starts with a <meta> start tag.
func isMetaStart(b []byte) bool {
	return hasPrefixFold(b, "<meta") && len(b) > 5 && (ascii.IsSpace(b[5]) || b[5] == '/')
}

// isTagStart reports whether b starts with a start or end tag.
func isTagStart(b []byte) bool {
	if len(b) < 2 || b[0] != '<' {
		return false
	}
	if b[1] == '/' {
		return len(b) > 2 && ascii.IsLetter(b[2])
	}
	return ascii.IsLetter(b[1])
}

// metaTagCharset reads the attributes of a <meta> element, b starting after
// its name, and returns the known label it declares, through charset or
// through http-equiv="content-type" and content, and the bytes read. Of
// repeated attributes the first counts.
func metaTagCharset(b []byte) (label string, n int) {
	var charset, content string
	contentType := false
	seen := map[string]bool{}
	for {
		name, value, next, ok := nextAttr(b, n)
		n = next
		if !ok {
			break
		}
		if seen[name] {
			continue
		}
		seen[name] = true
		switch name {
		case "charset":
			charset = value
		case "http-equiv":
			contentType = ascii.ToLower(value) == "content-type"
		case "content":
			content = value
		}
	}
	if charset == "" && contentType {
		charset = contentCharset(content)
	}
	charset = strings.TrimSpace(charset)
	if !knownLabel(charset) {
		return "", n
	}
	return prescanLabel(charset), n
}

// prescanLabel applies the HTML prescan's corrections to a label found in a
// <meta>: any UTF-16 label (a document read as ASCII-compatible text cannot
// be UTF-16) becomes utf-8, and x-user-defined becomes windows-1252.
func prescanLabel(label string) string {
	enc, err := htmlindex.Get(label)
	if err != nil {
		return label
	}
	switch name, _ := htmlindex.Name(enc); name {
	case "utf-16be", "utf-16le":
		return "utf-8"
	case "x-user-defined":
		return "windows-1252"
	}
	return label
}

// skipTag returns the length of the tag at the start of b, attributes
// included.
func skipTag(b []byte) int {
	i := 1
	for i < len(b) && !ascii.IsSpace(b[i]) && b[i] != '>' {
		i++
	}
	for {
		_, _, next, ok := nextAttr(b, i)
		i = next
		if !ok {
			return i
		}
	}
}

// nextAttr reads the attribute of a tag that starts at b[i], returning its
// lower-cased name and its value. ok is false at the end of the tag, when
// next is past its '>' or at the end of b.
func nextAttr(b []byte, i int) (name, value string, next int, ok bool) {
	for i < len(b) && (ascii.IsSpace(b[i]) || b[i] == '/') {
		i++
	}
	if i >= len(b) || b[i] == '>' { // the end of the tag
		return "", "", min(i+1, len(b)), false
	}
	start := i
	i++ // a leading '=' belongs to the name
	for i < len(b) && !isNameEnd(b[i]) {
		i++
	}
	name = ascii.ToLower(string(b[start:i]))
	i = skipSpace(b, i)
	if i >= len(b) || b[i] != '=' {
		return name, "", i, true
	}
	value, next = attrValue(b, skipSpace(b, i+1))
	return name, value, next, true
}

// attrValue reads the attribute value at b[i], quoted or not.
func attrValue(b []byte, i int) (value string, next int) {
	if i < len(b) && (b[i] == '"' || b[i] == '\'') {
		q := b[i]
		end := bytes.IndexByte(b[i+1:], q)
		if end < 0 {
			return string(b[i+1:]), len(b)
		}
		return string(b[i+1 : i+1+end]), i + end + 2
	}
	start := i
	for i < len(b) && !ascii.IsSpace(b[i]) && b[i] != '>' {
		i++
	}
	return string(b[start:i]), i
}

// isNameEnd reports whether c ends an attribute name.
func isNameEnd(c byte) bool { return c == '=' || c == '>' || c == '/' || ascii.IsSpace(c) }

func skipSpace(b []byte, i int) int {
	for i < len(b) && ascii.IsSpace(b[i]) {
		i++
	}
	return i
}

// contentCharset extracts the charset of a <meta http-equiv=content-type>
// content value, as the HTML standard's "extracting a character encoding
// from a meta element" does.
func contentCharset(s string) string {
	for {
		i := indexFold(s, "charset")
		if i < 0 {
			return ""
		}
		s = strings.TrimLeft(s[i+len("charset"):], " \t\n\f\r")
		if !strings.HasPrefix(s, "=") {
			continue
		}
		s = strings.TrimLeft(s[1:], " \t\n\f\r")
		if s != "" && (s[0] == '"' || s[0] == '\'') {
			if end := strings.IndexByte(s[1:], s[0]); end >= 0 {
				return s[1 : 1+end]
			}
			return ""
		}
		end := strings.IndexAny(s, " \t\n\f\r;")
		if end < 0 {
			return s
		}
		return s[:end]
	}
}

// hasPrefixFold reports whether b starts with the lower-case ASCII prefix,
// in any ASCII case.
func hasPrefixFold(b []byte, prefix string) bool {
	return len(b) >= len(prefix) && ascii.ToLower(string(b[:len(prefix)])) == prefix
}

// indexFold returns the index of the lower-case ASCII word in s, in any
// ASCII case, or -1.
func indexFold(s, word string) int {
	return strings.Index(ascii.ToLower(s), word)
}

// decodeCharset converts data in the given charset, a WHATWG encoding
// label, to UTF-8. Unknown charsets are guessed: UTF-8 if the data is valid
// UTF-8, else windows-1252.
func decodeCharset(data []byte, charset string) string {
	enc, err := htmlindex.Get(strings.TrimSpace(charset))
	if err != nil {
		if utf8.Valid(data) {
			return string(data)
		}
		enc = charmap.Windows1252
	}
	out, err := enc.NewDecoder().Bytes(data)
	if err != nil {
		return strings.ToValidUTF8(string(data), "�")
	}
	return string(out)
}
