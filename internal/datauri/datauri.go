// Package datauri decodes data: URIs (RFC 2397), leniently in the ways
// browsers are.
package datauri

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/PaddleHQ/go-html2pdf/internal/ascii"
)

var (
	// ErrNotDataURI is returned for a URI whose scheme is not data:.
	ErrNotDataURI = errors.New("not a data URI")
	// ErrNoComma is returned for a data: URI with no comma before its
	// payload.
	ErrNoComma = errors.New("data URI has no comma")
	// ErrInvalidBase64 is returned for a base64 payload that does not
	// decode.
	ErrInvalidBase64 = errors.New("data URI has an invalid base64 payload")
)

// Is reports whether uri, ignoring surrounding white space, has the data:
// scheme, in any case.
func Is(uri string) bool {
	_, ok := cutPrefixFold(trimSpace(uri), "data:")
	return ok
}

// Decode returns the media type, as written and without ;base64, and the
// payload of a data: URI. A base64 payload may contain ASCII white space and
// percent escapes, may lack padding and may use the URL alphabet. Any other
// payload is percent-decoded; when an escape is malformed it is kept as
// written, as browsers do.
func Decode(uri string) (mediaType string, data []byte, err error) {
	rest, ok := cutPrefixFold(trimSpace(uri), "data:")
	if !ok {
		return "", nil, ErrNotDataURI
	}
	meta, payload, ok := strings.Cut(rest, ",")
	if !ok {
		return "", nil, ErrNoComma
	}
	meta = trimSpace(meta)
	if mt, isB64 := cutSuffixFold(meta, ";base64"); isB64 {
		data, err := decodeBase64(payload)
		return mt, data, err
	}
	if s, err := url.PathUnescape(payload); err == nil {
		payload = s
	}
	return meta, []byte(payload), nil
}

func decodeBase64(payload string) ([]byte, error) {
	payload = strings.Map(func(r rune) rune {
		if ascii.IsSpaceRune(r) {
			return -1
		}
		return r
	}, payload)
	if s, err := url.PathUnescape(payload); err == nil {
		payload = s
	}
	payload = strings.TrimRight(payload, "=")
	data, err := base64.RawStdEncoding.DecodeString(payload)
	if err != nil {
		data, err = base64.RawURLEncoding.DecodeString(payload)
	}
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidBase64, err)
	}
	return data, nil
}

func trimSpace(s string) string { return strings.TrimFunc(s, ascii.IsSpaceRune) }

func cutPrefixFold(s, prefix string) (string, bool) {
	if len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix) {
		return s[len(prefix):], true
	}
	return s, false
}

func cutSuffixFold(s, suffix string) (string, bool) {
	if len(s) >= len(suffix) && strings.EqualFold(s[len(s)-len(suffix):], suffix) {
		return s[:len(s)-len(suffix)], true
	}
	return s, false
}
