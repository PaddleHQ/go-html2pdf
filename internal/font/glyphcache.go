package font

import (
	"sync"
	"sync/atomic"
)

// glyphCache memoises resolved glyph ids (after cmap lookup, the symbol-font
// fallback and the non-breaking substitutions) per rune. The Basic
// Multilingual Plane is covered by lazily allocated pages of atomics so the
// hot path is two atomic loads and no lock; runes beyond it use a sync.Map.
// The zero value is ready to use and safe for concurrent use. Racing writers
// store the same deterministic value, so no further synchronization is needed.
type glyphCache struct {
	pages [256]atomic.Pointer[glyphPage]
	high  sync.Map // rune -> uint16
}

// glyphPage holds 256 entries; 0 means "not computed", otherwise the glyph id
// is stored with glyphKnown set.
type glyphPage [256]atomic.Uint32

const glyphKnown = 1 << 16

func (c *glyphCache) get(r rune) (uint16, bool) {
	if uint32(r) < 0x10000 {
		p := c.pages[r>>8].Load()
		if p == nil {
			return 0, false
		}
		v := p[r&0xFF].Load()
		return uint16(v), v != 0
	}
	if r < 0 {
		return 0, false
	}
	v, ok := c.high.Load(r)
	if !ok {
		return 0, false
	}
	g, ok := v.(uint16) // put stores only uint16 values
	return g, ok
}

func (c *glyphCache) put(r rune, g uint16) {
	if uint32(r) < 0x10000 {
		pp := &c.pages[r>>8]
		p := pp.Load()
		if p == nil {
			np := new(glyphPage)
			if pp.CompareAndSwap(nil, np) {
				p = np
			} else {
				p = pp.Load()
			}
		}
		p[r&0xFF].Store(glyphKnown | uint32(g))
		return
	}
	// Misses beyond the BMP are not stored: the fallback sweep asks every
	// system face for each rare rune, so they would pile up for good.
	if r >= 0 && g != 0 {
		c.high.Store(r, g)
	}
}
