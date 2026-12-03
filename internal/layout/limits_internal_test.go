package layout

import (
	"errors"
	"strings"
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/css"
	"github.com/PaddleHQ/go-html2pdf/internal/dom"
	"github.com/PaddleHQ/go-html2pdf/internal/font"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Config.Check stops a layout and its error is reported.
func TestCheckStopsLayout(t *testing.T) {
	doc := dom.Parse(strings.Repeat("<p>x</p>", 10000))
	cas := css.NewCascade()
	cas.Add(css.DefaultUA(), css.OriginUA)
	stop := errors.New("stop")
	calls := 0
	res := Layout(doc, Config{Width: 600, Fonts: font.NewEmptyCollection(), Cascade: cas, Check: func(boxes int) error {
		calls++
		if boxes > 1000 {
			return stop
		}
		return nil
	}})
	require.ErrorIs(t, res.Err, stop)
	assert.LessOrEqual(t, calls, 20, "layout went on after Check failed")
}
