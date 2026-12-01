package repository

import (
	"encoding/json"
	"strings"
	"testing"
)

// decodeEnvVarsDoc parses a patched env_vars document for assertions.
func decodeEnvVarsDoc(t *testing.T, raw []byte) map[string]map[string]any {
	t.Helper()
	var doc map[string]map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("patched env_vars = %s: %v", raw, err)
	}
	return doc
}

// A name the patch does not mention keeps its stored entry byte for byte: the caller never saw the value, so re-deriving
// the entry would wipe it. The ciphertext must survive untouched as well (SealEnvVars is idempotent, but only if the value
// is never decoded).
func TestPatchEnvVarsKeepsUntouchedEntries(t *testing.T) {
	old := []byte(`{"API_TOKEN":{"type":"secret","value":"enc:v1:abc","description":"ci token"},"REGION":{"type":"string","value":"eu"}}`)
	out, err := patchEnvVars(old, []byte(`{"REGION":{"type":"string","value":"us"}}`), nil)
	if err != nil {
		t.Fatalf("patchEnvVars = %v", err)
	}
	doc := decodeEnvVarsDoc(t, out)
	if doc["API_TOKEN"]["value"] != "enc:v1:abc" || doc["API_TOKEN"]["description"] != "ci token" {
		t.Errorf("API_TOKEN = %#v, want the stored entry kept", doc["API_TOKEN"])
	}
	if doc["REGION"]["value"] != "us" {
		t.Errorf("REGION = %#v, want the new value", doc["REGION"])
	}
}

// A set entry without a value keeps the stored value, for every type: "change the description" must not clear a string
// variable the agent cannot read back.
func TestPatchEnvVarsMissingValueKeepsStoredValue(t *testing.T) {
	old := []byte(`{"DB_HOST":{"type":"string","value":"db.internal","description":"old"}}`)
	out, err := patchEnvVars(old, []byte(`{"DB_HOST":{"description":"new"}}`), nil)
	if err != nil {
		t.Fatalf("patchEnvVars = %v", err)
	}
	doc := decodeEnvVarsDoc(t, out)
	if doc["DB_HOST"]["value"] != "db.internal" {
		t.Errorf("DB_HOST = %#v, want the stored value kept", doc["DB_HOST"])
	}
	if doc["DB_HOST"]["description"] != "new" {
		t.Errorf("DB_HOST = %#v, want the new description", doc["DB_HOST"])
	}
	if doc["DB_HOST"]["type"] != "string" {
		t.Errorf("DB_HOST = %#v, want the old type kept when the patch omits it", doc["DB_HOST"])
	}
}

// An empty secret means "unchanged" (the console rule - the plaintext is never echoed back), while an empty non-secret
// clears the value, because there the caller did see it.
func TestPatchEnvVarsEmptyValueByType(t *testing.T) {
	old := []byte(`{"API_TOKEN":{"type":"secret","value":"enc:v1:abc"},"REGION":{"type":"string","value":"eu"}}`)
	out, err := patchEnvVars(old, []byte(`{"API_TOKEN":{"type":"secret","value":""},"REGION":{"type":"string","value":""}}`), nil)
	if err != nil {
		t.Fatalf("patchEnvVars = %v", err)
	}
	doc := decodeEnvVarsDoc(t, out)
	if doc["API_TOKEN"]["value"] != "enc:v1:abc" {
		t.Errorf("API_TOKEN = %#v, want the stored secret kept", doc["API_TOKEN"])
	}
	if doc["REGION"]["value"] != "" {
		t.Errorf("REGION = %#v, want the value cleared", doc["REGION"])
	}
}

// Changing the type drops the stored value unless the patch supplies one: a sealed secret carried into a string entry would
// be read as ciphertext text by the run.
func TestPatchEnvVarsTypeChangeDropsValue(t *testing.T) {
	old := []byte(`{"API_TOKEN":{"type":"secret","value":"enc:v1:abc"}}`)
	out, err := patchEnvVars(old, []byte(`{"API_TOKEN":{"type":"string","description":"now plain"}}`), nil)
	if err != nil {
		t.Fatalf("patchEnvVars = %v", err)
	}
	doc := decodeEnvVarsDoc(t, out)
	if _, has := doc["API_TOKEN"]["value"]; has {
		t.Errorf("API_TOKEN = %#v, want the old value dropped on a type change", doc["API_TOKEN"])
	}
	if doc["API_TOKEN"]["description"] != "now plain" {
		t.Errorf("API_TOKEN = %#v, want the new declaration", doc["API_TOKEN"])
	}
	// Promoting a plain value to secret with an explicit value keeps that value (it is then sealed by the caller).
	out, err = patchEnvVars([]byte(`{"K":{"type":"string","value":"plain"}}`), []byte(`{"K":{"type":"secret","value":"plain"}}`), nil)
	if err != nil {
		t.Fatalf("patchEnvVars = %v", err)
	}
	if got := decodeEnvVarsDoc(t, out)["K"]["value"]; got != "plain" {
		t.Errorf("K = %#v, want the supplied value", got)
	}
}

// remove deletes by name and leaves the rest alone; a name that was never there is not an error.
func TestPatchEnvVarsRemove(t *testing.T) {
	old := []byte(`{"A":{"type":"string","value":"1"},"B":{"type":"string","value":"2"}}`)
	out, err := patchEnvVars(old, nil, []string{"A", "MISSING"})
	if err != nil {
		t.Fatalf("patchEnvVars = %v", err)
	}
	doc := decodeEnvVarsDoc(t, out)
	if _, still := doc["A"]; still {
		t.Errorf("A is still there: %s", out)
	}
	if doc["B"]["value"] != "2" {
		t.Errorf("B = %#v, want it kept", doc["B"])
	}
}

// has_value is an outbound field; a caller echoing read_flow must not be able to store it.
func TestPatchEnvVarsDropsHasValue(t *testing.T) {
	out, err := patchEnvVars(nil, []byte(`{"API_TOKEN":{"type":"secret","value":"x","has_value":true}}`), nil)
	if err != nil {
		t.Fatalf("patchEnvVars = %v", err)
	}
	if _, has := decodeEnvVarsDoc(t, out)["API_TOKEN"]["has_value"]; has {
		t.Errorf("has_value was stored: %s", out)
	}
}

// A set entry that is not an object is refused instead of being written as a legacy flat value.
func TestPatchEnvVarsRejectsNonObjectEntry(t *testing.T) {
	if _, err := patchEnvVars(nil, []byte(`{"API_TOKEN":"plain"}`), nil); err == nil || !strings.Contains(err.Error(), "must be an object") {
		t.Fatalf("err = %v, want a non-object refusal", err)
	}
	if _, err := patchEnvVars([]byte(`{"A":{"type":"string"}}`), []byte(`[1]`), nil); err == nil {
		t.Fatalf("a non-object set must error")
	}
}
