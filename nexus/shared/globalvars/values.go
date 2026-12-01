package globalvars

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	globalvarsrepo "flame/nexus/shared/repository/globalvars"
)

// NameRe is the character set for variable names: the same one as entity names (letters, digits and underscores, not
// starting with a digit). The name ends up in a node's source_key and in the ${global_vars.<name>} form used by documents,
// so a dot, a space or a non-ASCII character would break template parsing or document substitution.
//
// Shared by the console handler and update_global_var: two validators would drift, and the tool would then be able to
// create a name the console refuses to edit.
var NameRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,63}$`)

// ValidName reports whether name is a legal global-variable name.
func ValidName(name string) bool {
	return NameRe.MatchString(name)
}

// ValidateValue rejects a type mismatch before it is stored: discovering at run time that a variable declared as number
// holds "abc" costs far more to debug than one error at save time.
func ValidateValue(name, kind, value string) error {
	switch kind {
	case globalvarsrepo.KindNumber:
		if strings.TrimSpace(value) == "" {
			return nil // empty means 0, matching how resolve reads it
		}
		if !IsNumber(strings.TrimSpace(value)) {
			return fmt.Errorf("variable %s is declared as number but %q is not a number", name, value)
		}
	case globalvarsrepo.KindBool:
		switch strings.ToLower(strings.TrimSpace(value)) {
		case "", "true", "false", "0", "1", "yes", "no", "on", "off":
		default:
			return fmt.Errorf("variable %s is declared as bool but %q is not a boolean (true/false/1/0/yes/no/on/off)", name, value)
		}
	}
	return nil
}

// IsNumber reports whether s parses as an integer or a float.
func IsNumber(s string) bool {
	if _, err := strconv.ParseInt(s, 10, 64); err == nil {
		return true
	}
	_, err := strconv.ParseFloat(s, 64)
	return err == nil
}

// ValidKind reports whether kind is one the repository understands.
func ValidKind(kind string) bool {
	switch kind {
	case globalvarsrepo.KindText, globalvarsrepo.KindSecret, globalvarsrepo.KindNumber, globalvarsrepo.KindBool:
		return true
	}
	return false
}
