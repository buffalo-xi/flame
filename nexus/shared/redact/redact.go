// Package redact masks sensitive values (passwords, API keys, tokens, secrets) before previews or
// audit snapshots are stored, and bounds their size.
package redact

import (
	"encoding/json"
	"regexp"
	"strings"
)

var sensitiveKey = regexp.MustCompile(`(?i)(password|passwd|api[_-]?key|token|secret|credential|authorization|private[_-]?key)`)

// Key reports whether a field name should be masked.
func Key(k string) bool { return sensitiveKey.MatchString(k) }

// Value returns a deep copy of v with sensitive map values replaced by "***". JSON raw values are
// decoded first so nested secrets are reached too.
func Value(v any) any {
	switch x := v.(type) {
	case nil:
		return nil
	case bool, float64, float32, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return x
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			if Key(k) {
				out[k] = "***"
				continue
			}
			out[k] = Value(val)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, val := range x {
			out[i] = Value(val)
		}
		return out
	case json.RawMessage:
		var parsed any
		if err := json.Unmarshal(x, &parsed); err == nil {
			return Value(parsed)
		}
		return redactText(string(x))
	case []byte:
		var parsed any
		if err := json.Unmarshal(x, &parsed); err == nil {
			return Value(parsed)
		}
		return redactText(string(x))
	case string:
		return redactText(x)
	default:
		// Structs / typed maps: round-trip through JSON so nested map values are visited uniformly.
		b, err := json.Marshal(x)
		if err != nil {
			return x
		}
		var parsed any
		if err := json.Unmarshal(b, &parsed); err != nil {
			return x
		}
		return Value(parsed)
	}
}

// redactText masks obvious inline JSON secrets inside a string value, if it parses as JSON.
func redactText(s string) string {
	trimmed := strings.TrimSpace(s)
	if len(trimmed) > 0 && (trimmed[0] == '{' || trimmed[0] == '[') {
		var parsed any
		if err := json.Unmarshal([]byte(trimmed), &parsed); err == nil {
			b, err := json.Marshal(Value(parsed))
			if err == nil {
				return string(b)
			}
		}
	}
	return s
}

// Truncate bounds a string to max bytes (rune-safe enough for previews) and reports whether it was cut.
func Truncate(s string, max int) (string, bool) {
	if max <= 0 || len(s) <= max {
		return s, false
	}
	cut := s[:max]
	// do not split a UTF-8 sequence
	for len(cut) > 0 && (cut[len(cut)-1]&0xC0) == 0x80 {
		cut = cut[:len(cut)-1]
	}
	return cut + "…", true
}

// JSON marshals a redacted value and truncates the resulting text to max bytes.
func JSON(v any, max int) (string, bool) {
	if v == nil {
		return "", false
	}
	b, err := json.Marshal(Value(v))
	if err != nil {
		return "", false
	}
	return Truncate(string(b), max)
}
