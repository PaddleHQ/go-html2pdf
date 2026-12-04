package css

// FontSizeKeyword returns the size in px of an absolute-size font-size
// keyword, xx-small to xxx-large in lower case, with medium at 16px (CSS
// Fonts 4 §2.5); ok is false for any other value.
func FontSizeKeyword(kw string) (px float64, ok bool) {
	switch kw {
	case "xx-small":
		return 9, true
	case "x-small":
		return 10, true
	case "small":
		return 13, true
	case kwMedium:
		return 16, true
	case "large":
		return 18, true
	case "x-large":
		return 24, true
	case "xx-large":
		return 32, true
	case "xxx-large":
		return 48, true
	}
	return 0, false
}

// FontWeight resolves a font-weight value, in lower case, to a weight from
// 1 to 1000: normal is 400, bold 700, and bolder and lighter step from the
// parent weight as CSS Fonts 4 §2.2 tabulates; ok is false for any other
// value.
func FontWeight(v string, parent int) (weight int, ok bool) {
	switch v {
	case kwNormal:
		return 400, true
	case kwBold:
		return 700, true
	case kwBolder:
		return bolder(parent), true
	case kwLighter:
		return lighter(parent), true
	}
	if t, whole := firstToken(v); whole && t.kind == tkNumber && t.num >= 1 && t.num <= 1000 {
		return int(t.num + 0.5), true
	}
	return 0, false
}

func bolder(w int) int {
	switch {
	case w < 350:
		return 400
	case w < 550:
		return 700
	case w < 900:
		return 900
	}
	return w
}

func lighter(w int) int {
	switch {
	case w < 100:
		return w
	case w < 550:
		return 100
	case w < 750:
		return 400
	}
	return 700
}

// SplitFamilies splits a font-family list into its names, unquoted and
// with their case kept, dropping empty entries.
func SplitFamilies(v string) []string {
	var out []string
	// A quoted name may hold commas and escapes.
	for _, f := range splitTop(v, ',') {
		if t, whole := firstToken(f); whole && (t.kind == tkString || t.kind == tkBadString) {
			f = t.value
		}
		if f != "" {
			out = append(out, f)
		}
	}
	return out
}
