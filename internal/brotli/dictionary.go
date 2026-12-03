package brotli

import (
	"bytes"
	"compress/flate"
	_ "embed"
	"errors"
	"hash/crc32"
	"io"
	"sync"
)

// The static dictionary of RFC 7932 Appendix A (122,784 bytes, CRC-32
// 0x5136cb04), stored deflate-compressed.
//
// The bytes are those of the reference implementation's
// c/common/dictionary.bin (github.com/google/brotli, Copyright 2009, 2010,
// 2013-2016 by the Brotli Authors, MIT license), extracted from its
// libbrotlicommon 1.2.1 library and checked against the length and CRC-32
// given in the RFC; they are checked again when first used. The transform
// table below and the context lookup tables in brotli.go were checked
// against the same library.
//
//go:embed dictionary.bin.flate
var dictionaryFlate []byte

const (
	dictionarySize  = 122784
	dictionaryCRC32 = 0x5136cb04
)

// errCorruptDictionary reports an embedded dictionary that fails its length or
// checksum test.
var errCorruptDictionary = errors.New("brotli: corrupt embedded dictionary")

var (
	dictOnce    sync.Once
	dictData    []byte
	errDictLoad error
)

// dictionary returns the static dictionary, decompressing it on first use.
func dictionary() ([]byte, error) {
	dictOnce.Do(func() {
		b, err := io.ReadAll(io.LimitReader(flate.NewReader(bytes.NewReader(dictionaryFlate)), dictionarySize+1))
		switch {
		case err != nil:
			errDictLoad = err
		case len(b) != dictionarySize || crc32.ChecksumIEEE(b) != dictionaryCRC32:
			errDictLoad = errCorruptDictionary
		default:
			dictData = b
		}
	})
	return dictData, errDictLoad
}

// Number of words of each length (log2), RFC 7932 section 8.
var dictSizeBits = [25]uint{0, 0, 0, 0, 10, 10, 11, 11, 10, 10, 10, 10, 10, 9, 9, 8, 7, 7, 8, 7, 7, 6, 6, 5, 5}

// Offset of the first word of each length.
var dictOffset = func() (o [25]int) {
	for n := 4; n < 24; n++ {
		o[n+1] = o[n] + n<<dictSizeBits[n]
	}
	return o
}()

// Transform types (RFC 7932 section 8 and Appendix B).
const (
	tIdentity       = 0
	tOmitLast1      = 1 // .. tOmitLast9 = 9
	tUppercaseFirst = 10
	tUppercaseAll   = 11
	tOmitFirst1     = 12 // .. tOmitFirst9 = 20
)

// wordThe is the most common prefix and suffix of the transforms.
const wordThe = " the "

// The 121 word transforms of RFC 7932 Appendix B: prefix, type, suffix.
// Extracted from the reference implementation's tables and checked against
// the RFC.
var transforms = [121]struct {
	prefix string
	typ    int
	suffix string
}{
	{"", 0, ""},
	{"", 0, " "},
	{" ", 0, " "},
	{"", 12, ""},
	{"", 10, " "},
	{"", 0, wordThe},
	{" ", 0, ""},
	{"s ", 0, " "},
	{"", 0, " of "},
	{"", 10, ""},
	{"", 0, " and "},
	{"", 13, ""},
	{"", 1, ""},
	{", ", 0, " "},
	{"", 0, ", "},
	{" ", 10, " "},
	{"", 0, " in "},
	{"", 0, " to "},
	{"e ", 0, " "},
	{"", 0, "\""},
	{"", 0, "."},
	{"", 0, "\">"},
	{"", 0, "\n"},
	{"", 3, ""},
	{"", 0, "]"},
	{"", 0, " for "},
	{"", 14, ""},
	{"", 2, ""},
	{"", 0, " a "},
	{"", 0, " that "},
	{" ", 10, ""},
	{"", 0, ". "},
	{".", 0, ""},
	{" ", 0, ", "},
	{"", 15, ""},
	{"", 0, " with "},
	{"", 0, "'"},
	{"", 0, " from "},
	{"", 0, " by "},
	{"", 16, ""},
	{"", 17, ""},
	{wordThe, 0, ""},
	{"", 4, ""},
	{"", 0, ". The "},
	{"", 11, ""},
	{"", 0, " on "},
	{"", 0, " as "},
	{"", 0, " is "},
	{"", 7, ""},
	{"", 1, "ing "},
	{"", 0, "\n\t"},
	{"", 0, ":"},
	{" ", 0, ". "},
	{"", 0, "ed "},
	{"", 20, ""},
	{"", 18, ""},
	{"", 6, ""},
	{"", 0, "("},
	{"", 10, ", "},
	{"", 8, ""},
	{"", 0, " at "},
	{"", 0, "ly "},
	{wordThe, 0, " of "},
	{"", 5, ""},
	{"", 9, ""},
	{" ", 10, ", "},
	{"", 10, "\""},
	{".", 0, "("},
	{"", 11, " "},
	{"", 10, "\">"},
	{"", 0, "=\""},
	{" ", 0, "."},
	{".com/", 0, ""},
	{wordThe, 0, " of the "},
	{"", 10, "'"},
	{"", 0, ". This "},
	{"", 0, ","},
	{".", 0, " "},
	{"", 10, "("},
	{"", 10, "."},
	{"", 0, " not "},
	{" ", 0, "=\""},
	{"", 0, "er "},
	{" ", 11, " "},
	{"", 0, "al "},
	{" ", 11, ""},
	{"", 0, "='"},
	{"", 11, "\""},
	{"", 10, ". "},
	{" ", 0, "("},
	{"", 0, "ful "},
	{" ", 10, ". "},
	{"", 0, "ive "},
	{"", 0, "less "},
	{"", 11, "'"},
	{"", 0, "est "},
	{" ", 10, "."},
	{"", 11, "\">"},
	{" ", 0, "='"},
	{"", 10, ","},
	{"", 0, "ize "},
	{"", 11, "."},
	{" ", 0, ""},
	{" ", 0, ","},
	{"", 10, "=\""},
	{"", 11, "=\""},
	{"", 0, "ous "},
	{"", 11, ", "},
	{"", 10, "='"},
	{" ", 10, ","},
	{" ", 11, "=\""},
	{" ", 11, ", "},
	{"", 11, ","},
	{"", 11, "("},
	{"", 11, ". "},
	{" ", 11, "."},
	{"", 11, "='"},
	{" ", 11, ". "},
	{" ", 10, "=\""},
	{" ", 11, "='"},
	{" ", 10, "='"},
}

// appendTransformed appends dictionary word w transformed by transform id.
func appendTransformed(dst, w []byte, id int) []byte {
	t := &transforms[id]
	dst = append(dst, t.prefix...)
	switch {
	case t.typ >= tOmitLast1 && t.typ <= tOmitLast1+8:
		n := t.typ - tOmitLast1 + 1
		w = w[:max(len(w)-n, 0)]
	case t.typ >= tOmitFirst1 && t.typ <= tOmitFirst1+8:
		n := t.typ - tOmitFirst1 + 1
		w = w[min(n, len(w)):]
	}
	start := len(dst)
	dst = append(dst, w...)
	word := dst[start:]
	switch t.typ {
	case tUppercaseFirst:
		if len(word) > 0 {
			ferment(word, 0)
		}
	case tUppercaseAll:
		for i := 0; i < len(word); {
			i += ferment(word, i)
		}
	}
	return append(dst, t.suffix...)
}

// ferment upper-cases the (UTF-8) character at word[pos] the way RFC 7932
// section 8 specifies and returns the number of bytes it spans.
func ferment(word []byte, pos int) int {
	c := word[pos]
	if c < 192 {
		if c >= 'a' && c <= 'z' {
			word[pos] ^= 32
		}
		return 1
	}
	if c < 224 {
		if pos+1 < len(word) {
			word[pos+1] ^= 32
		}
		return 2
	}
	if pos+2 < len(word) {
		word[pos+2] ^= 5
	}
	return 3
}
