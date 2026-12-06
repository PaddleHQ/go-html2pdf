package html2pdf

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDateTimeOptions(t *testing.T) {
	clock := time.Date(2024, 3, 9, 15, 4, 0, 0, time.UTC)
	tokyo := time.FixedZone("JST", 9*3600)
	cases := []struct {
		name string
		opts []Option
		want map[string]string
	}{
		{
			"defaults",
			[]Option{Now(clock)},
			map[string]string{"date": "3/9/24", "time": "3:04 PM", "isodate": "2024-03-09"},
		},
		{
			"empty layouts keep defaults",
			[]Option{Now(clock), DateFormat(""), TimeFormat("")},
			map[string]string{"date": "3/9/24", "time": "3:04 PM", "isodate": "2024-03-09"},
		},
		{
			"layouts",
			[]Option{Now(clock), DateFormat("02/01/2006"), TimeFormat("15:04")},
			map[string]string{"date": "09/03/2024", "time": "15:04", "isodate": "2024-03-09"},
		},
		{
			"location crosses midnight",
			[]Option{Now(clock), Location(tokyo), DateFormat("2006.01.02"), TimeFormat("15:04 MST")},
			map[string]string{"date": "2024.03.10", "time": "00:04 JST", "isodate": "2024-03-10"},
		},
		{
			"nil location",
			[]Option{Now(clock), Location(nil)},
			map[string]string{"date": "3/9/24"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			// text path
			d := New(c.opts...)
			d.AddHTML("<p>x</p>", HeaderLeft("[date]|[time]|[isodate]"))
			r := render(t, d)
			v := r.vars(r.objs[0], 0)
			for k, w := range c.want {
				assert.Equal(t, w, v[k], "[%s]", k)
			}
			assert.Equal(t, v["date"]+"|"+v["time"]+"|"+v["isodate"], substitute("[date]|[time]|[isodate]", v), "text header")

			// HTML path: elements whose class is a variable name
			hdr := filepath.Join(t.TempDir(), "h.html")
			require.NoError(t, os.WriteFile(hdr, []byte(`<body><span class="date"></span>|<span class="time"></span>|<span class="isodate"></span></body>`), 0o644))
			d = New(c.opts...)
			d.AddHTML("<p>x</p>", HeaderHTML(hdr))
			r = render(t, d)
			res, _ := r.layoutHF(r.objs[0], r.objs[0].header, r.vars(r.objs[0], 0))
			var all strings.Builder
			for _, it := range res.Items {
				all.WriteString(it.Text)
			}
			got := strings.Join(strings.Fields(all.String()), "")
			want := strings.Join(strings.Fields(v["date"]+"|"+v["time"]+"|"+v["isodate"]), "")
			assert.Equal(t, want, got, "HTML header")
		})
	}
}

func TestCreationDateFollowsLocation(t *testing.T) {
	clock := time.Date(2024, 3, 9, 15, 4, 5, 0, time.UTC)
	d := New(Now(clock), Location(time.FixedZone("X", 5*3600+1800)))
	d.AddHTML("<p>x</p>")
	b, err := d.Bytes()
	require.NoError(t, err)
	assert.Contains(t, string(b), "/CreationDate (D:20240309203405+05'30')", "CreationDate not in chosen zone")
}

func TestReproducibleWithNow(t *testing.T) {
	gen := func() []byte {
		d := New(Now(time.Date(2024, 3, 9, 15, 4, 0, 0, time.UTC)))
		d.AddHTML(`<h1>A</h1><p>text <a href="#b">link</a></p><h2 id="b">B</h2><table><tr><td>1<td>2</table>`,
			HeaderLeft("[date] [time]"), FooterRight("[page]/[topage]"))
		b, err := d.Bytes()
		require.NoError(t, err)
		return b
	}
	first := gen()
	for range 3 {
		require.True(t, bytes.Equal(first, gen()), "two conversions with a fixed clock differ")
	}
}
