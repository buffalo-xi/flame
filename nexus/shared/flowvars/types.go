// Package flowvars holds the declaration types a workflow variable can carry. It lives in shared/ so the runtime
// (service/flow/core) and the save-time checker (shared/flowcheck) read one list instead of growing a copy each: a type the
// checker accepts and the runtime does not know is a declaration that silently means nothing.
package flowvars

import (
	"encoding/json"
	"strings"
)

// Declared types. `secret` is not among them: it only exists on environment / global variables, and a workflow variable
// holding one is a string.
const (
	TypeString       = "string"
	TypeNumber       = "number"
	TypeBoolean      = "boolean"
	TypeObject       = "object"
	TypeArray        = "array"
	TypeArrayNumber  = "array[number]"
	TypeArrayBoolean = "array[boolean]"
	TypeArrayString  = "array[string]"
	TypeArrayObject  = "array[object]"
)

// IsKnownVarType reports whether a declaration type is one the engine understands.
func IsKnownVarType(varType string) bool {
	switch varType {
	case TypeString, TypeNumber, TypeBoolean, TypeObject,
		TypeArray, TypeArrayNumber, TypeArrayBoolean, TypeArrayString, TypeArrayObject:
		return true
	}
	return false
}

// ZeroValue is the value a declared variable starts with: "" / 0 / false / {} / an empty array. An unknown or missing type
// falls back to "": that is a declaration defect flowcheck reports (decl_type), and seeding "" still beats seeding a nil
// that every downstream template would have to guard against.
func ZeroValue(varType string) interface{} {
	switch varType {
	case TypeNumber:
		return json.Number("0")
	case TypeBoolean:
		return false
	case TypeObject:
		return make(map[string]interface{})
	case TypeArray, TypeArrayNumber:
		return []interface{}{}
	case TypeArrayBoolean:
		return []bool{}
	case TypeArrayString:
		return []string{}
	case TypeArrayObject:
		return []map[string]interface{}{}
	default:
		return ""
	}
}

// LiteralFits reports whether a literal assignment value can be stored as varType, which is the only conversion decision
// that can be made without running anything. A template (anything carrying "{{") is unknowable at save time and is not even
// asked here.
//
// The answers mirror what the runtime does with a rendered string: text becomes a number when it parses, a boolean when it
// is one of the four spellings, and never an object or an array (the runtime refuses to parse JSON text into a structure,
// so a literal object today is a `var` failure, not a silent parse).
func LiteralFits(text string, varType string) bool {
	switch varType {
	case TypeString:
		return true
	case TypeNumber:
		trimmed := strings.TrimSpace(text)
		if trimmed == "" {
			return false
		}
		var num json.Number
		return json.Unmarshal([]byte(trimmed), &num) == nil
	case TypeBoolean:
		switch strings.ToLower(strings.TrimSpace(text)) {
		case "true", "false", "1", "0", "":
			return true
		}
		return false
	case TypeObject, TypeArray, TypeArrayNumber, TypeArrayBoolean, TypeArrayString, TypeArrayObject:
		return false
	}
	return true
}
