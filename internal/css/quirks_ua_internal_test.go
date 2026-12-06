package css

import (
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/dom"

	"github.com/stretchr/testify/assert"
)

func TestQuirksUARules(t *testing.T) {
	tests := []struct {
		name, html, prop, want string
	}{
		{"table color", `<div style="color:red"><table id=t>`, "color", "-webkit-text"},
		{"table text-align", `<div style="text-align:center"><table id=t>`, "text-align", "start"},
		{"table font size", `<table id=t>`, "font-size", "medium"},
		{"left image", `<img id=t align=LEFT>`, "margin-right", "3px"},
		{"right image", `<img id=t align=right>`, "margin-left", "3px"},
		{"text input", `<input id=t>`, "box-sizing", "border-box"},
		{"image input", `<input id=t type=image>`, "box-sizing", ""},
		{"textarea", `<textarea id=t></textarea>`, "box-sizing", "border-box"},
		{"form", `<form id=t>`, "margin-bottom", "1em"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := NewCascade()
			c.SetQuirks(true)
			c.Add(DefaultUA(), OriginUA)
			c.Add(QuirksUA(), OriginUA)
			assert.Equal(t, tt.want, c.Compute(findID(t, dom.Parse(tt.html), "t")).strs()[tt.prop])
		})
	}
}
