package font

import (
	"bytes"
	"compress/zlib"
	"errors"
	"fmt"
	"io"
	"os"
)

// WOFF 1.0 (https://www.w3.org/TR/WOFF/) and WOFF2
// (https://www.w3.org/TR/WOFF2/) fonts are decoded to an in-memory sfnt
// that the TrueType parser reads like any other font file.

// maxDecodedFont bounds the size of a decoded WOFF or WOFF2 font, guarding
// against decompression bombs. Real fonts, even large CJK ones, are well
// below it.
const maxDecodedFont = 128 << 20

var (
	errWOFF  = errors.New("font: malformed WOFF file")
	errWOFF2 = errors.New("font: malformed WOFF2 file")
	errLarge = errors.New("font: decoded WOFF/WOFF2 font too large")
)

// isWOFF reports whether the data starts with a WOFF or WOFF2 signature.
func isWOFF(magic []byte) bool {
	return len(magic) >= 4 && (string(magic[:4]) == "wOFF" || string(magic[:4]) == "wOF2")
}

// unwrapFont returns the sfnt data of a WOFF or WOFF2 font, or data itself
// if it is not one.
func unwrapFont(data []byte) ([]byte, error) {
	return unwrapFontLimit(data, maxDecodedFont)
}

func unwrapFontLimit(data []byte, limit int) ([]byte, error) {
	if len(data) < 4 {
		return data, nil
	}
	switch string(data[:4]) {
	case "wOFF":
		return decodeWOFF(data, limit)
	case "wOF2":
		return decodeWOFF2(data, limit)
	}
	return data, nil
}

// scanOpenFile describes every usable face in a font file, decoding it
// first if it is a WOFF or WOFF2 file.
func scanOpenFile(file sizedFile) ([]*Face, error) {
	data, err := readWOFFFile(file.file)
	if err != nil {
		return nil, err
	}
	if data == nil {
		return scanReader(file)
	}
	faces, err := scanReader(bytes.NewReader(data))
	for _, f := range faces {
		f.src.data = data // decoded once; the file is not read again
	}
	return faces, err
}

// readWOFFFile returns the decoded sfnt of a WOFF or WOFF2 file, or nil if
// the file is not one.
func readWOFFFile(f *os.File) ([]byte, error) {
	// A file too short or unreadable for the signature is not a WOFF file;
	// the sfnt parser reports what is wrong with it. (ReadAt fails exactly
	// when it reads fewer bytes than asked for.)
	var magic [4]byte
	if n, _ := f.ReadAt(magic[:], 0); n < len(magic) || !isWOFF(magic[:]) {
		return nil, nil
	}
	// A WOFF file is never larger than the font it decodes to (give or
	// take metadata), so the decoded size limit bounds the read too.
	data, err := io.ReadAll(io.LimitReader(io.NewSectionReader(f, 0, maxDecodedFont+1), maxDecodedFont+1))
	if err != nil {
		return nil, err //nolint:wrapcheck // the *fs.PathError names the operation and file; callers add the "font:" context
	}
	if len(data) > maxDecodedFont {
		return nil, errLarge
	}
	return unwrapFont(data)
}

// decodeWOFF decodes a WOFF 1.0 font.
func decodeWOFF(data []byte, limit int) ([]byte, error) {
	flavor, n, err := readWOFFHeader(data)
	if err != nil {
		return nil, err
	}
	tables := make([]sfntTable, 0, n)
	seen := map[string]bool{}
	total := 12 + 16*n
	for i := range n {
		e := data[woffHeaderSize+woffEntrySize*i:]
		tag := string(e[:4])
		off, compLen, origLen := int64(u32(e, 4)), int64(u32(e, 8)), int64(u32(e, 12))
		if seen[tag] || off+compLen > int64(len(data)) || compLen > origLen {
			return nil, errWOFF
		}
		seen[tag] = true
		if total += int((origLen + 3) &^ 3); total > limit {
			return nil, errLarge
		}
		raw, err := woffTableData(tag, data[off:off+compLen], origLen)
		if err != nil {
			return nil, err
		}
		tables = append(tables, sfntTable{tag, raw})
	}
	return assembleSFNT(flavor, tables), nil
}

// Sizes of the WOFF header and of a table directory entry.
const woffHeaderSize, woffEntrySize = 44, 20

// readWOFFHeader checks the WOFF header and returns the sfnt flavor and the
// number of tables, whose directory entries are known to be in data.
func readWOFFHeader(data []byte) (flavor uint32, n int, err error) {
	if len(data) < woffHeaderSize {
		return 0, 0, errWOFF
	}
	flavor = u32(data, 4)
	if flavor == 0x74746366 { // 'ttcf'
		return 0, 0, fmt.Errorf("%w: font collections are not supported", errWOFF)
	}
	n = int(u16(data, 12))
	if n == 0 || woffHeaderSize+woffEntrySize*n > len(data) {
		return 0, 0, errWOFF
	}
	if int(u32(data, 8)) != len(data) || u16(data, 14) != 0 {
		return 0, 0, errWOFF // length field and reserved field
	}
	return flavor, n, nil
}

// woffTableData returns the data of a table stored as raw, decompressing it
// if it is shorter than its original length origLen (which bounds the
// decompressed size).
func woffTableData(tag string, raw []byte, origLen int64) ([]byte, error) {
	if int64(len(raw)) >= origLen {
		return raw, nil
	}
	zr, err := zlib.NewReader(bytes.NewReader(raw))
	if err != nil {
		return nil, fmt.Errorf("%w: table %q: %w", errWOFF, tag, err)
	}
	out, err := io.ReadAll(io.LimitReader(zr, origLen+1))
	if err != nil {
		return nil, fmt.Errorf("%w: table %q: %w", errWOFF, tag, err)
	}
	if int64(len(out)) != origLen {
		return nil, fmt.Errorf("%w: table %q does not decompress to its declared length", errWOFF, tag)
	}
	return out, nil
}
