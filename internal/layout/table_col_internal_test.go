package layout

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestColWidths checks that <col> and <colgroup> size the columns of cells
// without a width of their own, as QtWebKit's AutoTableLayout does.
func TestColWidths(t *testing.T) {
	t.Parallel()
	const (
		row  = `<tr><td>A<td>B<td>C</table>`
		wide = `<table width="600">`
	)
	tests := []struct {
		name, table string
		b, c        float64 // x of the second and third column
	}{
		{"percent style", wide + `<colgroup><col style="width:70%"><col style="width:10%"><col style="width:20%"></colgroup>` + row, 420, 480},
		{"percent attr", wide + `<col width="70%"><col width="10%"><col width="20%">` + row, 420, 480},
		{"px", `<table><col width="200"><col width="50"><col width="100">` + row, 200, 250},
		{"span", wide + `<col span="2" width="60"><col>` + row, 60, 120},
		{"group width", wide + `<colgroup width="60"><col><col width="90"></colgroup>` + row, 60, 150},
		{"group span", wide + `<colgroup span="2" width="60"></colgroup><colgroup></colgroup>` + row, 60, 120},
		{"class", `<style>.w{width:300px}</style>` + wide + `<col class="w"><col width="100"><col>` + row, 300, 400},
		{"custom property", `<table width="600" style="--w:300px"><col style="width:var(--w)"><col width="100"><col>` + row, 300, 400},
		{"css table", `<style>table{display:inline-table}</style>` + wide + `<col width="60"><col width="60"><col>` + row, 60, 120},
		{"wider cell wins", wide + `<col width="60"><col width="60"><col><tr><td width="200">A<td>B<td>C</table>`, 200, 260},
		{"wider col wins", wide + `<col width="200"><col width="60"><col><tr><td width="60">A<td>B<td>C</table>`, 200, 260},
		{"border box", `<style>td{padding:0 10px!important}</style>` + wide + `<col width="60"><col width="60"><col>` + row, 70, 130},
		{
			"collapsed borders", `<style>table{border-collapse:collapse}td{border:2px solid}</style><table><col width="60"><col width="80"><col width="60">` + row,
			62, 142,
		},
		{"long text wraps", `<table><col width="60"><col width="60"><col width="60"><tr><td>a a a a a a a a a a a a a a a a a a<td>B<td>C</table>`, 60, 120},
		{"colspan", `<table><col width="60"><col width="90"><col width="60"><tr><td colspan="2">a a a a a a a a a a a a a a a a a a a a a<td>x` + row, 60, 150},
		{"more cols than columns", `<table><col width="60"><col width="90"><col span="1000" width="60">` + row, 60, 150},
		{"hidden col", wide + `<col style="display:none" width="300"><col width="60"><col width="70"><col>` + row, 60, 130},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			r := run(t, reset+`<style>table{border-spacing:0}td{padding:0}</style>`+tt.table, 800, 0)
			assert.InDelta(t, tt.b, find(t, r, "B").X, 0.5, "second column")
			assert.InDelta(t, tt.c, find(t, r, "C").X, 0.5, "third column")
		})
	}
}

// TestColWidthsAuto checks that columns whose <col> gives no usable width
// are sized by their content, as without it.
func TestColWidthsAuto(t *testing.T) {
	t.Parallel()
	const row = `<tr><td>A<td>wider text<td>C</table>`
	want := find(t, run(t, reset+`<table>`+row, 800, 0), "C").X
	for _, cols := range []string{
		`<col><col span="2">`, `<colgroup></colgroup>`, `<col width="0"><col style="width:0%">`, `<col width="1*"><col width="3*">`,
		`<col style="width:calc(10% + 40px)">`, `<colgroup style="display:none"><col width="300"></colgroup>`,
	} {
		assert.InDelta(t, want, find(t, run(t, reset+`<table>`+cols+row, 800, 0), "C").X, 0.01, "%s", cols)
	}
}
