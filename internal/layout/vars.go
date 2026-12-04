package layout

import (
	"maps"
	"slices"
	"strings"

	"github.com/PaddleHQ/go-html2pdf/internal/css"
)

// varEnv is the set of custom properties in scope for an element, with
// var() references in their values already substituted. Environments are
// immutable and interned per layout (see (*ctx).customEnv), so elements with
// equal custom properties share one *varEnv and the style cache can key on
// its identity. A nil *varEnv is the empty environment.
type varEnv struct {
	m map[string]string
}

func (e *varEnv) lookup(name string) (string, bool) {
	if e == nil {
		return "", false
	}
	v, ok := e.m[name]
	return v, ok
}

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
	m := make(map[string]string, len(decl.Decls))
	if parent != nil {
		maps.Copy(m, parent.m)
	}
	r := &varResolver{decl: decl.Decls, parent: parent, m: m, state: map[string]uint8{}, inCycle: map[string]bool{}}
	for k := range decl.Decls {
		if css.IsCustomProp(k) {
			r.resolve(k)
		}
	}
	return c.internEnv(m)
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
	m       map[string]string // the environment being built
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
		v, ok := r.m[name]
		return v, ok
	}
	r.state[name] = varActive
	r.stack = append(r.stack, name)
	v, ok := r.substitute(name, raw)
	r.stack = r.stack[:len(r.stack)-1]
	r.state[name] = varDone
	if ok && !r.inCycle[name] {
		r.m[name] = v
	} else {
		delete(r.m, name)
	}
	return r.m[name], ok && !r.inCycle[name]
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

// internEnv returns the interned environment holding m.
func (c *ctx) internEnv(m map[string]string) *varEnv {
	if len(m) == 0 {
		return nil
	}
	names := make([]string, 0, len(m))
	for k := range m {
		names = append(names, k)
	}
	slices.Sort(names)
	var b strings.Builder
	for _, k := range names {
		b.WriteString(k)
		b.WriteByte(0)
		b.WriteString(m[k])
		b.WriteByte(0)
	}
	key := b.String()
	if e, ok := c.envs[key]; ok {
		return e
	}
	e := &varEnv{m: m}
	if c.envs == nil {
		c.envs = map[string]*varEnv{}
	}
	if len(c.envs) < maxEnvs {
		c.envs[key] = e
	}
	return e
}
