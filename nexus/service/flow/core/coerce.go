package flow

import (
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"strconv"
	"strings"

	"flame/nexus/shared/flowvars"
)

// IsKnownVarType reports whether a declaration type is one the engine understands. The list lives in shared/flowvars so the
// save-time checker refuses the same set; a type that slipped through says nothing about the value, so Coerce passes it on.
func IsKnownVarType(varType string) bool {
	return flowvars.IsKnownVarType(varType)
}

// Coerce converts value to the type its destination declared and reports a value the declaration cannot hold.
//
// This is the write half of the type contract: a declaration is the authority for what a variable stores, so "7" written
// into a number becomes the number 7 instead of a string that only looks like one, and "abc" written into a number is an
// error the caller turns into a `var` failure (catchable through on_error.codes) rather than a value that breaks a
// downstream comparison three nodes later. The read half stays lenient on purpose - GetVariable converts nothing.
//
// nil is always an error: every declared variable starts at its zero value (ZeroValue), so a nil write means the producer
// handed over "nothing" for a typed slot, and silently turning that into 0 / "" would hide it.
func Coerce(value interface{}, varType string) (interface{}, error) {
	if !IsKnownVarType(varType) {
		return value, nil
	}
	if value == nil {
		return nil, fmt.Errorf("cannot store nil in a %s variable: a declared variable has a zero value, so nil is never the intended state", varType)
	}
	switch varType {
	case "string":
		return coerceString(value)
	case "number":
		return coerceNumber(value)
	case "boolean":
		return coerceBoolean(value)
	case "object":
		return coerceObject(value)
	default:
		return coerceArray(value, varType)
	}
}

// coerceString accepts the lossless directions (number / boolean to their text form) and refuses structures: turning a map
// into a JSON string would change the shape of the data behind the author's back.
func coerceString(value interface{}) (interface{}, error) {
	switch v := value.(type) {
	case string:
		return v, nil
	case json.Number:
		return string(v), nil
	case bool:
		return strconv.FormatBool(v), nil
	case float32:
		return strconv.FormatFloat(float64(v), 'g', -1, 32), nil
	case float64:
		return formatFloat(v), nil
	case int:
		return strconv.FormatInt(int64(v), 10), nil
	case int8:
		return strconv.FormatInt(int64(v), 10), nil
	case int16:
		return strconv.FormatInt(int64(v), 10), nil
	case int32:
		return strconv.FormatInt(int64(v), 10), nil
	case int64:
		return strconv.FormatInt(v, 10), nil
	case uint:
		return strconv.FormatUint(uint64(v), 10), nil
	case uint8:
		return strconv.FormatUint(uint64(v), 10), nil
	case uint16:
		return strconv.FormatUint(uint64(v), 10), nil
	case uint32:
		return strconv.FormatUint(uint64(v), 10), nil
	case uint64:
		return strconv.FormatUint(v, 10), nil
	}
	return nil, fmt.Errorf("cannot store %s in a string variable", describeValue(value))
}

// coerceNumber keeps json.Number as the canonical form: it survives a round trip through the run record without turning 7
// into 7.0 or dropping the tail of a long integer.
func coerceNumber(value interface{}) (interface{}, error) {
	switch v := value.(type) {
	case json.Number:
		if !validJSONNumber(string(v)) {
			return nil, fmt.Errorf("cannot store %q in a number variable: it is not a number", string(v))
		}
		return v, nil
	case float32:
		f := float64(v)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return nil, fmt.Errorf("cannot store %v in a number variable", f)
		}
		return json.Number(strconv.FormatFloat(f, 'g', -1, 32)), nil
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return nil, fmt.Errorf("cannot store %v in a number variable", v)
		}
		return json.Number(formatFloat(v)), nil
	case int:
		return json.Number(strconv.FormatInt(int64(v), 10)), nil
	case int8:
		return json.Number(strconv.FormatInt(int64(v), 10)), nil
	case int16:
		return json.Number(strconv.FormatInt(int64(v), 10)), nil
	case int32:
		return json.Number(strconv.FormatInt(int64(v), 10)), nil
	case int64:
		return json.Number(strconv.FormatInt(v, 10)), nil
	case uint:
		return json.Number(strconv.FormatUint(uint64(v), 10)), nil
	case uint8:
		return json.Number(strconv.FormatUint(uint64(v), 10)), nil
	case uint16:
		return json.Number(strconv.FormatUint(uint64(v), 10)), nil
	case uint32:
		return json.Number(strconv.FormatUint(uint64(v), 10)), nil
	case uint64:
		return json.Number(strconv.FormatUint(v, 10)), nil
	case string:
		text := strings.TrimSpace(v)
		if text == "" || !validJSONNumber(text) {
			return nil, fmt.Errorf("cannot store text %q in a number variable: it is not a number", v)
		}
		return json.Number(text), nil
	}
	return nil, fmt.Errorf("cannot store %s in a number variable", describeValue(value))
}

// coerceBoolean takes the spellings a template produces and refuses numbers / structures: in Lua 1 is not true, so
// "a number means true" would be a different language rule in the runtime than in the scripts it runs.
func coerceBoolean(value interface{}) (interface{}, error) {
	switch v := value.(type) {
	case bool:
		return v, nil
	case string:
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "true", "1":
			return true, nil
		case "false", "0", "":
			return false, nil
		}
		return nil, fmt.Errorf("cannot store text %q in a boolean variable: use true / false / 1 / 0", v)
	}
	return nil, fmt.Errorf("cannot store %s in a boolean variable", describeValue(value))
}

func coerceObject(value interface{}) (interface{}, error) {
	if obj, ok := value.(map[string]interface{}); ok {
		return obj, nil
	}
	return nil, fmt.Errorf("cannot store %s in an object variable: a JSON string is not parsed into one", describeValue(value))
}

// coerceArray checks the container and each element. The original slice is returned untouched when every element already
// matches: rebuilding it would change []string into []any and put every template function that type-asserts at risk.
func coerceArray(value interface{}, varType string) (interface{}, error) {
	rv := reflect.ValueOf(value)
	if rv.Kind() != reflect.Slice && rv.Kind() != reflect.Array {
		return nil, fmt.Errorf("cannot store %s in an %s variable", describeValue(value), varType)
	}
	elemType := arrayElementType(varType)
	if elemType == "" {
		if rv.IsNil() {
			return []interface{}{}, nil
		}
		return value, nil
	}
	length := rv.Len()
	items := make([]interface{}, 0, length)
	changed := false
	for i := 0; i < length; i++ {
		item := rv.Index(i).Interface()
		converted, err := Coerce(item, elemType)
		if err != nil {
			return nil, fmt.Errorf("element %d: %v", i, err)
		}
		if reflect.TypeOf(converted) != reflect.TypeOf(item) {
			changed = true
		}
		items = append(items, converted)
	}
	if !changed {
		return value, nil
	}
	return items, nil
}

// arrayElementType reads the element type out of "array[number]" ("" for a bare "array").
func arrayElementType(varType string) string {
	open := strings.IndexByte(varType, '[')
	if open < 0 || !strings.HasSuffix(varType, "]") {
		return ""
	}
	return varType[open+1 : len(varType)-1]
}

// describeValue words a rejected value the way the locale bundle and the run log talk about variables, not in Go types.
func describeValue(value interface{}) string {
	switch v := value.(type) {
	case nil:
		return "nil"
	case string:
		return fmt.Sprintf("text %q", v)
	case bool:
		return fmt.Sprintf("boolean %t", v)
	case json.Number:
		return fmt.Sprintf("number %s", string(v))
	case float32, float64, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return fmt.Sprintf("number %v", v)
	}
	rv := reflect.ValueOf(value)
	switch rv.Kind() {
	case reflect.Map:
		return "an object"
	case reflect.Slice, reflect.Array:
		return fmt.Sprintf("an array of %d", rv.Len())
	}
	return fmt.Sprintf("a value of type %T", value)
}

// validJSONNumber reports whether text is a JSON number literal, which is what json.Number ultimately has to serialize as.
func validJSONNumber(text string) bool {
	var num json.Number
	return json.Unmarshal([]byte(text), &num) == nil
}

// formatFloat writes a float the way a variable declares it: an integral value loses its ".0", everything else keeps the
// shortest form that round-trips.
func formatFloat(f float64) string {
	return strconv.FormatFloat(f, 'g', -1, 64)
}
