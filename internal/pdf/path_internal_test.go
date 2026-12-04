package pdf

import (
	"math"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

// pathRecorder writes the segments it receives as PDF path operators.
type pathRecorder struct{ strings.Builder }

func (r *pathRecorder) MoveTo(x, y float64) { r.WriteString(nums(x, y) + " m\n") }
func (r *pathRecorder) LineTo(x, y float64) { r.WriteString(nums(x, y) + " l\n") }
func (r *pathRecorder) CurveTo(x1, y1, x2, y2, x3, y3 float64) {
	r.WriteString(nums(x1, y1, x2, y2, x3, y3) + " c\n")
}
func (r *pathRecorder) ClosePath() { r.WriteString("h\n") }

func TestKappa(t *testing.T) {
	assert.InDelta(t, 4.0/3*(math.Sqrt2-1), Kappa, 1e-15)
}

func TestEllipse(t *testing.T) {
	var r pathRecorder
	Ellipse(&r, 10, 20, 10, 5)
	assert.Equal(t, "20 20 m\n20 22.761 15.523 25 10 25 c\n4.477 25 0 22.761 0 20 c\n"+
		"0 17.239 4.477 15 10 15 c\n15.523 15 20 17.239 20 20 c\nh\n", r.String())

	for _, rad := range [][2]float64{{0, 5}, {5, -1}, {math.NaN(), 5}} {
		var empty pathRecorder
		Ellipse(&empty, 0, 0, rad[0], rad[1])
		assert.Empty(t, empty.String(), "radii %v", rad)
	}
}

func TestRoundedRect(t *testing.T) {
	cases := []struct {
		name       string
		x, y, w, h float64
		r          CornerRadii
		want       string
	}{
		{"square corners", 0, 0, 10, 5, CornerRadii{}, "0 0 m\n10 0 l\n10 5 l\n0 5 l\nh\n"},
		{
			"a zero or negative radius squares the corner", 0, 0, 10, 5,
			CornerRadii{{0, 2}, {2, -1}, {math.NaN(), 2}, {2, 0}},
			"0 0 m\n10 0 l\n10 5 l\n0 5 l\nh\n",
		},
		{
			"one rounded corner", 0, 0, 10, 10,
			CornerRadii{1: {2, 2}},
			"0 0 m\n8 0 l\n9.105 0 10 0.895 10 2 c\n10 10 l\n0 10 l\nh\n",
		},
		// The left side holds 40+40 against 50: every radius scales by 5/8.
		{
			"overlapping radii scale together", 0, 0, 100, 50,
			CornerRadii{{40, 40}, {40, 40}, {40, 40}, {40, 40}},
			"25 0 m\n75 0 l\n88.807 0 100 11.193 100 25 c\n100 25 l\n100 38.807 88.807 50 75 50 c\n25 50 l\n" +
				"11.193 50 0 38.807 0 25 c\n0 25 l\n0 11.193 11.193 0 25 0 c\nh\n",
		},
		{
			"elliptical corners that fit", 1, 2, 20, 10,
			CornerRadii{{4, 2}, {4, 2}, {4, 2}, {4, 2}},
			"5 2 m\n17 2 l\n19.209 2 21 2.895 21 4 c\n21 10 l\n21 11.105 19.209 12 17 12 c\n5 12 l\n" +
				"2.791 12 1 11.105 1 10 c\n1 4 l\n1 2.895 2.791 2 5 2 c\nh\n",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var r pathRecorder
			RoundedRect(&r, c.x, c.y, c.w, c.h, c.r)
			assert.Equal(t, c.want, r.String())
		})
	}
	var empty pathRecorder
	RoundedRect(&empty, 0, 0, 0, 10, CornerRadii{})
	RoundedRect(&empty, 0, 0, 10, math.NaN(), CornerRadii{})
	assert.Empty(t, empty.String(), "degenerate rectangle")
}
