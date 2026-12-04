// Package svg parses SVG documents and draws them as vector graphics onto
// PDF pages.
package svg

import (
	"bytes"

	"github.com/PaddleHQ/go-html2pdf/internal/ascii"
)

// IsSVG reports whether data looks like an SVG document: optional byte
// order mark, white space, XML declaration, comments and DOCTYPE, followed
// by an <svg> start tag.
func IsSVG(data []byte) bool {
	data = bytes.TrimPrefix(data, []byte("\xEF\xBB\xBF"))
	for {
		data = bytes.TrimLeft(data, " \t\r\n\f")
		rest, skipped, ok := skipProlog(data)
		if !ok {
			return false
		}
		if !skipped {
			return hasSVGTag(data)
		}
		data = rest
	}
}

// skipProlog skips an XML declaration or processing instruction, a comment
// or a DOCTYPE at the start of data. skipped is false when data starts with
// none of them; ok is false when one is not terminated.
func skipProlog(data []byte) (rest []byte, skipped, ok bool) {
	switch {
	case bytes.HasPrefix(data, []byte("<?")):
		return skipPast(data, "?>")
	case bytes.HasPrefix(data, []byte("<!--")):
		return skipPast(data, "-->")
	case len(data) >= 9 && bytes.EqualFold(data[:9], []byte("<!doctype")):
		return skipDoctype(data)
	}
	return data, false, true
}

// skipPast returns what follows the first occurrence of end in data.
func skipPast(data []byte, end string) (rest []byte, skipped, ok bool) {
	i := bytes.Index(data, []byte(end))
	if i < 0 {
		return nil, true, false
	}
	return data[i+len(end):], true, true
}

// skipDoctype skips a DOCTYPE, including an internal subset.
func skipDoctype(data []byte) (rest []byte, skipped, ok bool) {
	end := bytes.IndexByte(data, '>')
	if end < 0 {
		return nil, true, false
	}
	if open := bytes.IndexByte(data[:end], '['); open >= 0 {
		if end = subsetEnd(data, open); end < 0 {
			return nil, true, false
		}
	}
	return data[end+1:], true, true
}

// subsetEnd returns the index of the > that closes a DOCTYPE whose internal
// subset opens at data[open]: the first ] followed by optional white space
// and >, or -1.
func subsetEnd(data []byte, open int) int {
	for i := open; ; {
		j := bytes.IndexByte(data[i:], ']')
		if j < 0 {
			return -1
		}
		i += j + 1
		k := i
		for k < len(data) && ascii.IsSpace(data[k]) {
			k++
		}
		if k < len(data) && data[k] == '>' {
			return k
		}
	}
}

// hasSVGTag reports whether data starts with an <svg> or <svg:svg> start
// tag.
func hasSVGTag(data []byte) bool {
	for _, tag := range []string{"<svg:svg", "<svg"} {
		if len(data) > len(tag) && bytes.EqualFold(data[:len(tag)], []byte(tag)) {
			c := data[len(tag)]
			return ascii.IsSpace(c) || c == '>' || c == '/'
		}
	}
	return false
}
