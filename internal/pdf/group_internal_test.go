package pdf

import (
	"bytes"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMatrixInvert(t *testing.T) {
	m := matrix{2, 1, -1, 3, 5, -7}
	inv, ok := m.invert()
	require.True(t, ok, "invertible")
	x, y := inv.apply(m.apply(4, 9))
	assert.InDelta(t, 4, x, 1e-9, "x round trip")
	assert.InDelta(t, 9, y, 1e-9, "y round trip")
	_, ok = matrix{1, 2, 2, 4, 0, 0}.invert()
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
