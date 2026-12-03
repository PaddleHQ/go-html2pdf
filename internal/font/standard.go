package font

// stdFont holds a standard font's widths and metrics. The line box (ascent,
// descent, line gap) is that of the metric-compatible TrueType font (Arial,
// Times New Roman, Courier New); the other metrics are the AFM values.
type stdFont struct {
	metrics
	name, family string
	bold, italic bool
	widths       *[224]uint16
	stemV        float64
}

var standardFaces = func() map[string]*Face {
	m := make(map[string]*Face, len(stdFonts))
	for _, s := range stdFonts {
		w := 400
		if s.bold {
			w = 700
		}
		m[s.name] = &Face{psName: s.name, family: s.family, bold: s.bold, italic: s.italic, weight: w, width: 5, std: s}
	}
	return m
}()

// Standard returns the PDF standard (base-14) font with the given PostScript
// name, such as "Helvetica-Bold" or "Times-Roman", or nil if unknown. Symbol
// and ZapfDingbats are not provided.
func Standard(name string) *Face { return standardFaces[name] }

// The standard font families.
const (
	stdHelvetica = "Helvetica"
	stdTimes     = "Times"
	stdCourier   = "Courier"
)

// standardFor returns the standard face of a family (stdHelvetica,
// stdTimes or stdCourier) in the given style.
func standardFor(family string, bold, italic bool) *Face {
	suffix := [4]string{"", "-Bold", "-Oblique", "-BoldOblique"}
	if family == stdTimes {
		suffix = [4]string{"-Roman", "-Bold", "-Italic", "-BoldItalic"}
	}
	i := 0
	if bold {
		i |= 1
	}
	if italic {
		i |= 2
	}
	return standardFaces[family+suffix[i]]
}

// cp1252 code points 0x80..0x9F; 0 marks an undefined code.
var cp1252High = [32]rune{
	0x20AC, 0, 0x201A, 0x0192, 0x201E, 0x2026, 0x2020, 0x2021, 0x02C6, 0x2030, 0x0160, 0x2039, 0x0152, 0, 0x017D, 0,
	0, 0x2018, 0x2019, 0x201C, 0x201D, 0x2022, 0x2013, 0x2014, 0x02DC, 0x2122, 0x0161, 0x203A, 0x0153, 0, 0x017E, 0x0178,
}

var cp1252Encode = func() map[rune]byte {
	m := make(map[rune]byte, len(cp1252High))
	for i, r := range cp1252High {
		if r != 0 {
			m[r] = byte(0x80 + i)
		}
	}
	return m
}()

// WinAnsi returns the WinAnsiEncoding (cp1252) code for r, and whether r is
// encodable.
func WinAnsi(r rune) (byte, bool) {
	switch {
	case r >= 0x20 && r <= 0x7E, r >= 0xA0 && r <= 0xFF:
		return byte(r), true
	case r < 0x100:
		return 0, false
	}
	b, ok := cp1252Encode[r]
	return b, ok
}
