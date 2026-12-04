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
