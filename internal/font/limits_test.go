package font_test

import (
	"encoding/binary"
	"runtime"
	"testing"

	"github.com/PaddleHQ/go-html2pdf/internal/font"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A few hundred bytes of font data must not make the parser allocate the
// table sizes its directory claims.
func TestTruncatedTablesDoNotAllocate(t *testing.T) {
	tags := []string{"cmap", "glyf", "head", "hhea", "hmtx", "loca", "maxp", "name", "OS/2", "post"}
	data := make([]byte, 12+16*len(tags), 512)
	binary.BigEndian.PutUint32(data, 0x00010000)
	binary.BigEndian.PutUint16(data[4:], uint16(len(tags)))
	for i, tag := range tags {
		rec := data[12+16*i:]
		copy(rec, tag)
		binary.BigEndian.PutUint32(rec[8:], 64)       // offset
		binary.BigEndian.PutUint32(rec[12:], 400<<20) // length: 400 MB
	}
	data = append(data, make([]byte, 128)...)

	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for range 10 {
		c := font.NewCollection()
		require.Error(t, c.AddData(data, "X", false, false), "malformed font accepted")
	}
	runtime.ReadMemStats(&after)
	mb := (after.TotalAlloc - before.TotalAlloc) >> 20
	assert.LessOrEqual(t, mb, uint64(16), "parsing a %d-byte font 10 times allocated %d MB", len(data), mb)
}
