package pdf

import (
	"bytes"
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMatrixInvert(t *testing.T) {
	m := Matrix{2, 1, -1, 3, 5, -7}
	inv, ok := m.Invert()
	require.True(t, ok, "invertible")
	x, y := inv.Apply(m.Apply(4, 9))
	assert.InDelta(t, 4, x, 1e-9, "x round trip")
	assert.InDelta(t, 9, y, 1e-9, "y round trip")
	_, ok = Matrix{1, 2, 2, 4, 0, 0}.Invert()
	assert.False(t, ok, "singular")
}

func TestTransparencyGroup(t *testing.T) {
	d := New()
	d.SetCompression(false)
	p := d.AddPage(100, 100)
	p.BeginGroup()
	p.SetFillColor(1, 0, 0)
	p.FillRect(0, 0, 8, 8)
	p.SetFillColor(0, 0, 1)
	p.FillRect(2, 2, 8, 8)
	p.EndGroup(0.5)
	var buf bytes.Buffer
	_, err := d.WriteTo(&buf)
	require.NoError(t, err)
	out := buf.String()

	assert.Contains(t, out, "/Subtype /Form", "form XObject")
	assert.Contains(t, out, "/Group << /Type /Group /S /Transparency", "transparency group")
	assert.Contains(t, out, "/Im1 Do", "the group is painted")
	assert.Contains(t, out, "/ca 0.5", "with the group opacity")
	assert.Equal(t, 1, bytes.Count(buf.Bytes(), []byte("1 0 0 rg")), "children are recorded in the group only")
}

func TestEmptyTransparencyGroup(t *testing.T) {
	d := New()
	d.SetCompression(false)
	p := d.AddPage(100, 100)
	p.BeginGroup()
	p.EndGroup(0.5)
	p.EndGroup(0.5) // unbalanced: ignored
	var buf bytes.Buffer
	_, err := d.WriteTo(&buf)
	require.NoError(t, err)
	assert.NotContains(t, buf.String(), "/Subtype /Form", "nothing recorded, nothing written")
}

// TestShadingInTranslatedGroup checks the pattern matrix of a gradient
// painted inside a group: it maps to the group's form space, which already
// holds the CTM at BeginGroup and the page flip, so neither is applied again.
func TestShadingInTranslatedGroup(t *testing.T) {
	d := New()
	d.SetCompression(false)
	p := d.AddPage(300, 200)
	sh := d.NewAxialShading(0, 0, 100, 0, []GradientStop{{0, 1, 0, 0}, {1, 0, 0, 1}})
	p.Translate(50, 20)
	p.SetFillShading(sh, Matrix{1, 0, 0, 1, 0, 0})
	p.FillRect(0, 0, 100, 50)
	p.BeginGroup()
	p.SetFillShading(sh, Matrix{1, 0, 0, 1, 0, 0})
	p.FillRect(0, 80, 100, 50)
	p.Translate(10, 5)
	p.BeginGroup()
	p.Translate(3, 4)
	p.SetFillShading(sh, Matrix{2, 0, 0, 1, 0, 0})
	p.FillRect(0, 0, 10, 10)
	p.EndGroup(1)
	p.EndGroup(1)
	pp := parsePDF(t, render(t, d))
	patterns := pp.find("/Type /Pattern")
	matrices := make([]string, 0, len(patterns))
	for _, n := range patterns {
		m := regexp.MustCompile(`/Matrix \[([^\]]*)\]`).FindStringSubmatch(pp.objs[n].dict)
		require.NotNil(t, m, "pattern %d has no /Matrix", n)
		matrices = append(matrices, m[1])
	}
	assert.ElementsMatch(t, []string{"1 0 0 -1 50 180", "1 0 0 1 0 0", "2 0 0 1 3 4"}, matrices, "pattern matrices")
}
