package css

// IsCustomProp reports whether name is a custom property name (--*).
func IsCustomProp(name string) bool { return len(name) > 2 && name[0] == '-' && name[1] == '-' }

func validCustomName(s string) bool {
	for i := 2; i < len(s); i++ {
		if c := s[i]; !isNameChar(c) {
			return false
		}
	}
	return true
}
