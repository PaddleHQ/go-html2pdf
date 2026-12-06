package pdf

import "fmt"

// resKind is a category of page resource; each has its own sub-dictionary
// of /Resources.
type resKind uint8

const (
	resFont resKind = iota
	resXObject
	resExtGState
	resPattern
)

// resKinds gives, per kind, the /Resources key and the resource name prefix.
// Kinds are written in this order, so output is deterministic.
var resKinds = [...]struct{ dictKey, prefix string }{
	resFont:      {"Font", "F"},
	resXObject:   {"XObject", "Im"},
	resExtGState: {"ExtGState", "GS"},
	resPattern:   {"Pattern", "P"},
}

// resource is an entry of a page's /Resources, shared by the pages using it.
// Resource types embed it and are registered with Document.register.
type resource struct {
	kind resKind
	name string // Im1, GS1, ...
	id   int    // object number, set when written
}

// registry deduplicates one kind of resource and keeps first-use order.
type registry[K comparable, V any] struct {
	byKey map[K]*V
	list  []*V
}

func (r *registry[K, V]) get(key K) *V { return r.byKey[key] }

func (r *registry[K, V]) add(key K, v *V) {
	if r.byKey == nil {
		r.byKey = map[K]*V{}
	}
	r.byKey[key] = v
	r.list = append(r.list, v)
}

// register names r after its kind and records it for the pages' resource
// dictionaries.
func (d *Document) register(r *resource, kind resKind) {
	r.kind = kind
	d.resCount[kind]++
	r.name = fmt.Sprintf("%s%d", resKinds[kind].prefix, d.resCount[kind])
	d.resources = append(d.resources, r)
}

// use marks r as used by the page, so its resource dictionary lists it.
func (p *Page) use(r *resource) {
	if p.used == nil {
		p.used = map[*resource]bool{}
	}
	p.used[r] = true
	for _, g := range p.groups {
		g.used[r] = true
	}
}
