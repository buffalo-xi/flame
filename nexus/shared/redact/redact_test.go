package redact

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestKeyMatchesSensitiveNames(t *testing.T) {
	for _, k := range []string{"password", "api_key", "apiKey", "access-token", "client_secret", "Authorization", "private_key", "credential"} {
		if !Key(k) {
			t.Errorf("key %q should be redacted", k)
		}
	}
	for _, k := range []string{"name", "username", "display_name"} {
		if Key(k) {
			t.Errorf("key %q should not be redacted", k)
		}
	}
}

func TestValueMasksNestedSecrets(t *testing.T) {
	in := map[string]any{
		"name":       "alice",
		"password":   "p@ss",
		"api_key":    "sk-123",
		"nested":     map[string]any{"token": "abc", "count": 2},
		"list":       []any{map[string]any{"secret": "x", "ok": true}},
		"raw_secret": json.RawMessage(`{"authorization":"Bearer z"}`),
	}
	out, _ := Value(in).(map[string]any)
	if out["name"] != "alice" {
		t.Fatalf("non-sensitive field changed: %v", out["name"])
	}
	if out["password"] != "***" || out["api_key"] != "***" {
		t.Fatalf("top-level secrets not masked: %v", out)
	}
	nested := out["nested"].(map[string]any)
	if nested["token"] != "***" || nested["count"] != 2 {
		t.Fatalf("nested handling wrong: %v", nested)
	}
	item := out["list"].([]any)[0].(map[string]any)
	if item["secret"] != "***" || item["ok"] != true {
		t.Fatalf("list handling wrong: %v", item)
	}
	if s, ok := out["raw_secret"].(string); ok && strings.Contains(s, "Bearer z") {
		t.Fatalf("raw JSON secret leaked: %v", out["raw_secret"])
	}
}

func TestJSONTruncatesAndRedacts(t *testing.T) {
	big := map[string]any{"text": strings.Repeat("a", 200), "token": "hidden"}
	out, cut := JSON(big, 64)
	if !cut {
		t.Fatalf("expected truncation")
	}
	if len(out) > 64+len("…") {
		t.Fatalf("preview exceeds max: %d", len(out))
	}
	if strings.Contains(out, "hidden") {
		t.Fatalf("secret leaked into preview: %s", out)
	}
}

func TestTruncate(t *testing.T) {
	if s, cut := Truncate("abc", 5); s != "abc" || cut {
		t.Fatalf("short string changed: %q %v", s, cut)
	}
	if s, cut := Truncate("abcdef", 4); !cut || !strings.HasSuffix(s, "…") {
		t.Fatalf("truncation marker missing: %q %v", s, cut)
	}
}
