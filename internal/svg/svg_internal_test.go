package svg

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestIsSVG(t *testing.T) {
	for in, want := range map[string]bool{
		`<svg xmlns="http://www.w3.org/2000/svg"/>`: true,
		"\xEF\xBB\xBF  \n<svg>":                     true,
		`<?xml version="1.0"?><svg>`:                true,
		"<?xml version='1.0'?>\n<!-- c -->\n<!DOCTYPE svg PUBLIC \"x\" \"y\">\n<svg\n>": true,
		`<!DOCTYPE svg [ <!ENTITY a "b>"> ]><svg/>`:                                     true,
		"<!DOCTYPE svg [ <!ENTITY a \"]\"> ]\n ><svg/>":                                 true,
		`<!-- <html> --><SVG width="1">`:                                                true,
		`<svg:svg xmlns:svg="http://www.w3.org/2000/svg">`:                              true,
		`<svg/>`:                         true,
		`<svg`:                           false,
		`<svgfoo>`:                       false,
		`<html><svg></svg></html>`:       false,
		`<?xml version="1.0"?><root/>`:   false,
		"\x89PNG\r\n\x1a\n":              false,
		`<!-- unterminated <svg>`:        false,
		`<?xml unterminated <svg>`:       false,
		`<!DOCTYPE svg [ unterminated`:   false,
		`<!DOCTYPE svg [ ] x`:            false,
		``:                               false,
		`text <svg>`:                     false,
		`<!DOCTYPE html><html></html>`:   false,
		`<?xml version="1.0"?><!DOCTYPE`: false,
	} {
		assert.Equal(t, want, IsSVG([]byte(in)), "IsSVG(%q)", in)
	}
}
