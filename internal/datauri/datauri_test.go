package datauri_test

import (
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/datauri"

	"github.com/stretchr/testify/assert"
)

func TestDecode(t *testing.T) {
	t.Parallel()
	tests := []struct {
		in        string
		mediaType string
		want      string
		err       error
	}{
		{"data:text/plain;base64,aGVsbG8=", "text/plain", "hello", nil},
		{"data:;base64,aGVsbG8", "", "hello", nil},
		{" DATA:image/png;BASE64,aGVs\n bG8=", "image/png", "hello", nil},
		{"data:text/plain;base64,aGVsbG8%3D", "text/plain", "hello", nil},
		{"data:;base64,-_8", "", "\xfb\xff", nil},
		{"data:,hello%20world", "", "hello world", nil},
		{"data:image/svg+xml;utf8,<svg/>", "image/svg+xml;utf8", "<svg/>", nil},
		{"data:text/plain;charset=utf-8,100%", "text/plain;charset=utf-8", "100%", nil},
		{"data:image/svg+xml,<svg width='100%'><rect fill='%23f00'/></svg>", "image/svg+xml", "<svg width='100%'><rect fill='#f00'/></svg>", nil},
		{"data:,%zz%2%41%", "", "%zz%2A%", nil},
		{"data:text/plain;base64,@@@", "", "", datauri.ErrInvalidBase64},
		{"data:nocomma", "", "", datauri.ErrNoComma},
		{"http://example.com/a.png", "", "", datauri.ErrNotDataURI},
		{"", "", "", datauri.ErrNotDataURI},
	}
	for _, tt := range tests {
		mt, got, err := datauri.Decode(tt.in)
		assert.ErrorIs(t, err, tt.err, tt.in)
		if tt.err != nil {
			continue
		}
		assert.Equal(t, tt.mediaType, mt, tt.in)
		assert.Equal(t, tt.want, string(got), tt.in)
	}
}

func TestIs(t *testing.T) {
	t.Parallel()
	assert.True(t, datauri.Is(" Data:nocomma"))
	assert.False(t, datauri.Is("http://example.com/data:"))
}
