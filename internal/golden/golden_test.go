package golden_test

import (
	"math"
	"strings"
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/golden"

	"github.com/stretchr/testify/assert"
)

func TestNum(t *testing.T) {
	for _, tc := range []struct {
		in   float64
		want string
	}{
		{0, "0"},
		{math.Copysign(0, -1), "0"},
		{-0.004, "0"},
		{1, "1"},
		{1.006, "1.01"},
		{12.3456, "12.35"},
		{-2.5, "-2.5"},
		{100, "100"},
		{0.1 + 0.2, "0.3"},
	} {
		assert.Equal(t, tc.want, golden.Num(tc.in), "Num(%v)", tc.in)
	}
}

func TestDiff(t *testing.T) {
	want := strings.Join([]string{"a", "b", "c", "d", "e", "f", "g", "h", "i", "j"}, "\n")
	got := strings.Join([]string{"a", "b", "c", "X", "e", "f", "g", "h", "i", "j"}, "\n")
	d := golden.Diff(want, got)
	for _, s := range []string{"@@ want line 1, got line 1 @@", "-d\n+X\n", " c\n"} {
		assert.Contains(t, d, s, "diff:\n%s", d)
	}
	assert.NotContains(t, d, " j\n", "diff has more than three lines of context:\n%s", d)
	assert.Empty(t, golden.Diff(want, want), "equal texts produce a diff")
}
