package layout

import (
	"maps"
	"slices"
	"strings"

	"github.com/PaddleHQ/go-html2pdf/internal/css"
)

// varEnv is the set of custom properties in scope for an element, with
// var() references in their values already substituted: the element's own
// values over its parent's environment. Environments are immutable and
// interned per layout (see (*ctx).customEnv), so elements with equal custom
// properties under the same parent share one *varEnv and the style cache
// can key on its identity. A nil *varEnv is the empty environment.
type varEnv struct {
	parent *varEnv
	own    map[string]varValue
	depth  int // environments above this one
}

// varValue is the computed value of a custom property; ok is false when it
// is invalid at computed-value time, which hides an inherited value.
type varValue struct {
	v  string
	ok bool
}

func (e *varEnv) lookup(name string) (string, bool) {
	for ; e != nil; e = e.parent {
		if v, found := e.own[name]; found {
			return v.v, v.ok
		}
	}
	return "", false
}

// all returns every valid custom property in scope.
func (e *varEnv) all() map[string]string {
	m := map[string]string{}
	var chain []*varEnv
	for ; e != nil; e = e.parent {
		chain = append(chain, e)
	}
	for _, e := range slices.Backward(chain) {
		for k, v := range e.own {
			if v.ok {
				m[k] = v.v
			} else {
				delete(m, k)
			}
		}
	}
	return m
}

// maxEnvDepth bounds the chain a lookup walks; a deeper environment is
// flattened.
const maxEnvDepth = 16

// maxEnvs bounds the number of distinct environments interned per layout.
const maxEnvs = 1 << 12

// hasCustomProps reports whether decl declares any custom property.
func hasCustomProps(decl *css.Computed) bool {
	if decl == nil {
		return false
	}
	for k := range decl.Decls {
		if css.IsCustomProp(k) {
			return true
		}
	}
	return false
}

// customEnv computes the environment of an element that declares custom
// properties in decl and whose parent's environment is parent.
//
// A custom property's computed value is its declared value with var()
// substituted, looking names up first among the element's own declarations
// and then in the parent's environment. Properties that reference
// themselves through a cycle, or reference a missing variable without a
// fallback, are invalid at computed-value time and become unset (they are
// removed, so that var() references to them use their fallback).
func (c *ctx) customEnv(decl *css.Computed, parent *varEnv) *varEnv {
	r := &varResolver{
		decl: decl.Decls, parent: parent, own: map[string]varValue{},
		state: map[string]uint8{}, inCycle: map[string]bool{},
	}
	for k := range decl.Decls {
		if css.IsCustomProp(k) {
			r.resolve(k)
		}
	}
	return c.internEnv(parent, r.own)
}

// The resolution states of a custom property in varResolver.
const (
	varUnvisited = iota
	varActive
	varDone
)

// varResolver computes the custom properties of one element (see
// customEnv) by a depth-first walk over their var() references.
type varResolver struct {
	decl    map[string]string // the element's declarations
	parent  *varEnv
	own     map[string]varValue // the element's computed custom properties
	state   map[string]uint8
	inCycle map[string]bool
	stack   []string // properties being resolved, innermost last
}

// resolve returns the computed value of the custom property name.
func (r *varResolver) resolve(name string) (string, bool) {
	raw, own := r.decl[name]
	if !own {
		return r.parent.lookup(name)
	}
	switch r.state[name] {
	case varActive:
		r.markCycle(name)
		return "", false
	case varDone:
		v := r.own[name]
		return v.v, v.ok
	}
	r.state[name] = varActive
	r.stack = append(r.stack, name)
	v, ok := r.substitute(name, raw)
	r.stack = r.stack[:len(r.stack)-1]
	r.state[name] = varDone
	ok = ok && !r.inCycle[name]
	if !ok {
		v = ""
	}
	r.own[name] = varValue{v, ok}
	return v, ok
}

// markCycle marks every property from name's position on the stack up as
// being in a cycle.
func (r *varResolver) markCycle(name string) {
	for _, s := range slices.Backward(r.stack) {
		r.inCycle[s] = true
		if s == name {
			break
		}
	}
}

// substitute computes the value of the custom property name declared as
// raw.
func (r *varResolver) substitute(name, raw string) (string, bool) {
	switch raw {
	case kwInitial: // invalid: the property becomes unset
		return "", false
	case kwInherit, kwUnset, kwRevert:
		return r.parent.lookup(name)
	default:
		return css.Substitute(raw, r.resolve)
	}
}

// envKey identifies an environment: its parent and its own values.
type envKey struct {
	parent *varEnv
	own    string
}

// internEnv returns the interned environment of own over parent. An element
// that only redeclares what it inherits shares its parent's environment.
func (c *ctx) internEnv(parent *varEnv, own map[string]varValue) *varEnv {
	if redeclares(parent, own) {
		return parent
	}
	if parent != nil && parent.depth+1 >= maxEnvDepth {
		own = flatten(parent, own)
		parent = nil
	}
	key := envKey{parent, ownKey(own)}
	if e, ok := c.envs[key]; ok {
		return e
	}
	e := &varEnv{parent: parent, own: own}
	if parent != nil {
		e.depth = parent.depth + 1
	}
	if c.envs == nil {
		c.envs = map[envKey]*varEnv{}
	}
	if len(c.envs) < maxEnvs {
		c.envs[key] = e
	}
	return e
}

// redeclares reports whether own holds only what parent already has.
func redeclares(parent *varEnv, own map[string]varValue) bool {
	for k, v := range own {
		if pv, ok := parent.lookup(k); ok != v.ok || pv != v.v {
			return false
		}
	}
	return true
}

// ownKey serializes own in name order; an invalid value is marked apart
// from an empty one.
func ownKey(own map[string]varValue) string {
	var b strings.Builder
	for _, k := range slices.Sorted(maps.Keys(own)) {
		v := own[k]
		b.WriteString(k)
		b.WriteByte(0)
		if !v.ok {
			b.WriteByte(1)
		}
		b.WriteString(v.v)
		b.WriteByte(0)
	}
	return b.String()
}

// flatten merges own over every valid value of parent's chain.
func flatten(parent *varEnv, own map[string]varValue) map[string]varValue {
	m := map[string]varValue{}
	for k, v := range parent.all() {
		m[k] = varValue{v, true}
	}
	for k, v := range own {
		if v.ok {
			m[k] = v
		} else {
			delete(m, k)
		}
	}
	return m
}
