package layout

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
