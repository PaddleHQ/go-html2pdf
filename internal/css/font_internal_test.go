package css

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFontSizeKeyword(t *testing.T) {
	for kw, want := range map[string]float64{
		"xx-small": 9, "x-small": 10, "small": 13, "medium": 16, "large": 18, "x-large": 24, "xx-large": 32, "xxx-large": 48,
	} {
		got, ok := FontSizeKeyword(kw)
		assert.True(t, ok, kw)
		assert.InDelta(t, want, got, 0, kw)
	}
	for _, kw := range []string{"", "Medium", "larger", "smaller", "12px"} {
		_, ok := FontSizeKeyword(kw)
		assert.False(t, ok, kw)
	}
}

func TestFontWeight(t *testing.T) {
	t.Parallel()
	tests := []struct {
		v      string
		parent int
		want   int
		ok     bool
	}{
		{"normal", 700, 400, true},
		{"bold", 100, 700, true},
		{"350", 400, 350, true},
		{"1", 400, 1, true},
		{"1000", 400, 1000, true},
		{"bolder", 300, 400, true},
		{"bolder", 400, 700, true},
		{"bolder", 700, 900, true},
		{"bolder", 950, 950, true},
		{"lighter", 50, 50, true},
		{"lighter", 400, 100, true},
		{"lighter", 700, 400, true},
		{"lighter", 900, 700, true},
		{"0", 400, 0, false},
		{"1001", 400, 0, false},
		{"bold 700", 400, 0, false},
		{"heavy", 400, 0, false},
	}
	for _, tt := range tests {
		got, ok := FontWeight(tt.v, tt.parent)
		assert.Equal(t, tt.ok, ok, tt.v)
		assert.Equal(t, tt.want, got, "%s from %d", tt.v, tt.parent)
	}
}

func TestSplitFamilies(t *testing.T) {
	t.Parallel()
	assert.Equal(t, []string{"Open Sans", "Arial", "serif"}, SplitFamilies(` "Open Sans" , 'Arial',,serif `))
	assert.Nil(t, SplitFamilies(" , "))
	assert.Equal(t, []string{"foo sans", "Bar, Baz", "serif"}, SplitFamilies(`foo sans, "Bar, Baz", serif`))
	d := ParseDeclarations(`font-family: "Acme, Inc Sans", 'It\'s', serif`, "")
	require.Len(t, d, 1)
	assert.Equal(t, []string{"Acme, Inc Sans", "It's", "serif"}, SplitFamilies(d[0].Value.s), "commas and escapes in quotes")
}
