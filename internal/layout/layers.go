package layout

// addAbs registers an absolutely positioned box with its containing block:
// the nearest positioned ancestor, or the root for position: fixed.
func (c *ctx) addAbs(k *Box, x, y float64) {
	if len(c.abs) == 0 {
		return
	}
	frame := c.abs[len(c.abs)-1]
	if k.St.Fixed {
		frame = c.abs[0]
	}
	*frame = append(*frame, absEntry{k, x, y})
}

// Pager distributes a display list over pages. Each item goes to the pages
// the caller adds it to; the clips enclosing it are opened on those pages
// first, so that every page gets balanced IClipPush/IClipPop pairs around
// its share of a clipped box, however many pages the box spans.
type Pager struct {
	Pages [][]Item
	open  []pagerClip
	depth []int // clips of open opened on each page: always a prefix of open
}

type pagerClip struct {
	push  Item
	pages []int
}

// NewPager returns a Pager for n pages.
func NewPager(n int) *Pager {
	return &Pager{Pages: make([][]Item, n), depth: make([]int, n)}
}

// Clip handles an IClipPush or IClipPop item and reports whether it was one.
func (p *Pager) Clip(it Item) bool {
	switch it.Kind {
	case IClipPush:
		p.open = append(p.open, pagerClip{push: it})
	case IClipPop:
		n := len(p.open) - 1
		if n < 0 {
			return true
		}
		for _, pg := range p.open[n].pages {
			p.Pages[pg] = append(p.Pages[pg], Item{Kind: IClipPop})
			p.depth[pg]--
		}
		p.open = p.open[:n]
	default:
		return false
	}
	return true
}

// Add appends an item to page pg.
func (p *Pager) Add(pg int, it Item) {
	for d := p.depth[pg]; d < len(p.open); d++ {
		p.Pages[pg] = append(p.Pages[pg], p.open[d].push)
		p.open[d].pages = append(p.open[d].pages, pg)
	}
	p.depth[pg] = len(p.open)
	p.Pages[pg] = append(p.Pages[pg], it)
}

// Close ends the clips left open by an unbalanced list.
func (p *Pager) Close() {
	for len(p.open) > 0 {
		p.Clip(Item{Kind: IClipPop})
	}
}
