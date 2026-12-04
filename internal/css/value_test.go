package css_test

import (
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/css"

	"github.com/stretchr/testify/assert"
)

func TestResolveURL(t *testing.T) {
	const base = "http://ex.com/css/main.css"
	tests := []struct{ base, ref, want string }{
		{base, "img/a.png", "http://ex.com/css/img/a.png"},
		{base, " ../a.png ", "http://ex.com/a.png"},
		{base, "#frag", "#frag"},
		{base, "", ""},
		{base, "DATA:text/plain,x", "DATA:text/plain,x"},
		{base, "data:,x", "data:,x"},
		{"", "a.png", "a.png"},
		{"http://[::1", "a.png", "a.png"},
		{base, "http://[::1", "http://[::1"},
	}
	for _, tt := range tests {
		assert.Equal(t, tt.want, css.ResolveURL(tt.base, tt.ref), "ResolveURL(%q, %q)", tt.base, tt.ref)
	}
}
