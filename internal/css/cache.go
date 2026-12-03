package css

import (
	"encoding/binary"
	"sync"
)

// maxCachedResults bounds the number of distinct cascade results a Cascade
// remembers. Typical documents have a few hundred; a document with a unique
// inline style on every element would otherwise grow the cache without
// benefit.
const maxCachedResults = 1 << 13

// Result kinds, so that main and pseudo-element results never share a key.
const (
	kindMain byte = iota
	kindBefore
	kindAfter
)

// resultCache memoises cascade results. The declarations applied to an
// element are fully determined by
//
//   - which index was consulted (element, ::before or ::after),
//   - the ordered list of matching rule entries,
//   - its presentational hints, and
//   - its raw style attribute (parsed against the cascade's fixed base URL),
//
// so elements that agree on all four (the cells of one table column, the
// items of one list) share one result map. Anything that comes to influence
// the cascaded values must be appended to the key by resultKey. Inherited
// custom properties do not: var() is left unsubstituted here (see vars.go)
// and resolved per element by the layout package.
//
// The cached maps are shared between callers and must be treated as
// read-only. It is safe for concurrent use.
type resultCache struct {
	mu sync.Mutex
	m  map[string]map[string]string
}

// resultKey encodes the inputs listed on resultCache into buf.
func resultKey(buf []byte, kind byte, ms []*entry, hints []Declaration, style string) []byte {
	buf = append(buf, kind)
	buf = binary.AppendUvarint(buf, uint64(len(ms)))
	for _, e := range ms {
		buf = binary.AppendUvarint(buf, uint64(e.id))
	}
	buf = binary.AppendUvarint(buf, uint64(len(hints)))
	for _, d := range hints {
		buf = binary.AppendUvarint(buf, uint64(len(d.Name)))
		buf = append(buf, d.Name...)
		buf = binary.AppendUvarint(buf, uint64(len(d.Value)))
		buf = append(buf, d.Value...)
		if d.Important {
			buf = append(buf, 1)
		} else {
			buf = append(buf, 0)
		}
	}
	// The style attribute is last, so it needs no length prefix.
	return append(buf, style...)
}

func (rc *resultCache) get(key []byte) (map[string]string, bool) {
	rc.mu.Lock()
	m, ok := rc.m[string(key)]
	rc.mu.Unlock()
	return m, ok
}

func (rc *resultCache) put(key []byte, m map[string]string) {
	rc.mu.Lock()
	if rc.m == nil {
		rc.m = map[string]map[string]string{}
	}
	if len(rc.m) < maxCachedResults {
		rc.m[string(key)] = m
	}
	rc.mu.Unlock()
}

func (rc *resultCache) reset() {
	rc.mu.Lock()
	rc.m = nil
	rc.mu.Unlock()
}
