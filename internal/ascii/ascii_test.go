package ascii_test

import (
	"slices"
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/ascii"

	"github.com/stretchr/testify/assert"
)

func TestClasses(t *testing.T) {
	var space, digit, hex, letter []byte
	for c := range 256 {
		b := byte(c)
		if ascii.IsSpace(b) {
			space = append(space, b)
		}
		if ascii.IsDigit(b) {
			digit = append(digit, b)
		}
		if ascii.IsHex(b) {
			hex = append(hex, b)
		}
		if ascii.IsLetter(b) {
			letter = append(letter, b)
		}
	}
	assert.Equal(t, "\t\n\f\r ", string(space))
	assert.Equal(t, "0123456789", string(digit))
	assert.Equal(t, "0123456789ABCDEFabcdef", string(hex))
	assert.Equal(t, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz", string(letter))
}

func TestIsAllSpace(t *testing.T) {
	assert.True(t, ascii.IsAllSpace(""))
	assert.True(t, ascii.IsAllSpace(" \t\r\n\f"))
	assert.False(t, ascii.IsAllSpace(" x "))
	assert.False(t, ascii.IsAllSpace(" "), "no-break space is not ASCII whitespace")
}

func TestToLower(t *testing.T) {
	for in, want := range map[string]string{
		"":          "",
		"abc":       "abc",
		"DiV":       "div",
		"İMG":       "İmg", // only ASCII letters fold
		"A-Z_09[@]": "a-z_09[@]",
	} {
		assert.Equal(t, want, ascii.ToLower(in), "ToLower(%q)", in)
	}
	assert.Equal(t, byte('q'), ascii.LowerByte('Q'))
	assert.Equal(t, byte('@'), ascii.LowerByte('@'))
}

func TestFields(t *testing.T) {
	assert.Equal(t, []string{"a", "b\u00a0c", "d"}, slices.Collect(ascii.Fields("\ta  b\u00a0c\fd\r\n")))
	assert.Empty(t, slices.Collect(ascii.Fields(" \t ")))
	assert.True(t, ascii.IsSpaceRune('\f'))
	assert.False(t, ascii.IsSpaceRune('\u00a0'))
	assert.False(t, ascii.IsSpaceRune(' '+0x100))
}

func TestWords(t *testing.T) {
	s := ascii.Words(" br  hr\n\timg ")
	assert.Len(t, s, 3)
	assert.True(t, s.Has("hr"))
	assert.False(t, s.Has(""))
	assert.False(t, s.Has("HR"))
}
