// Package css implements a CSS parser, selector matching and the cascade
// for a CSS 2.1-era feature set.
package css

// Options controls how a stylesheet is parsed.
type Options struct {
	Media         string  // "screen" or "print"
	ViewportWidth float64 // CSS px, for min-width/max-width media queries
	BaseURL       string  // base for url(...), @import and @font-face src; "" leaves them as-is

	// The rest of the media query environment: CSS px for the viewport
	// height and the device (screen) size, and the device pixel ratio
	// (0 means 1).
	ViewportHeight, DeviceWidth, DeviceHeight float64
	DevicePixelRatio                          float64
}
