package css

// IsCustomProp reports whether name is a custom property name (--*).
func IsCustomProp(name string) bool { return len(name) > 2 && name[0] == '-' && name[1] == '-' }
