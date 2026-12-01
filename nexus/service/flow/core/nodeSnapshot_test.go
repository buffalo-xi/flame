package flow

import (
	"encoding/json"
	"strings"
	"testing"
)

// A field too large for the cap even after every top-level key was dropped used to become {}, which reads as "the step
// produced nothing". It degrades to the same {_truncated, _bytes, keys} summary read_flow_run uses, so the field stays
// self-describing at every size.
func TestMarshalAndTruncateSummarisesInsteadOfEmptying(t *testing.T) {
	big := strings.Repeat("x", 100*1024)
	got, truncated, size := MarshalAndTruncate(map[string]any{"big": big}, MaxVarJSONBytes)
	if !truncated {
		t.Fatal("truncated = false, want true")
	}
	if size <= MaxVarJSONBytes {
		t.Fatalf("originalSize = %d, want the full size, above the cap", size)
	}
	var summary map[string]any
	if err := json.Unmarshal(got, &summary); err != nil {
		t.Fatalf("the degraded value is not valid JSON: %v (%s)", err, got)
	}
	if summary["_truncated"] != true {
		t.Errorf("summary = %s, want _truncated: true", got)
	}
	if _, ok := summary["_bytes"]; !ok {
		t.Errorf("summary = %s, want the original size under _bytes", got)
	}
	keys, _ := summary["keys"].([]any)
	if len(keys) != 1 || keys[0] != "big" {
		t.Errorf("summary keys = %v, want the top-level name", summary["keys"])
	}
	if len(got) > MaxVarJSONBytes {
		t.Errorf("the summary itself is over the cap: %d bytes", len(got))
	}
}

// Below the cap nothing changes: the summary is a last resort, not the default shape.
func TestMarshalAndTruncateKeepsSmallFields(t *testing.T) {
	got, truncated, size := MarshalAndTruncate(map[string]any{"a": 1, "b": "two"}, MaxVarJSONBytes)
	if truncated {
		t.Error("truncated = true, want false")
	}
	if string(got) != `{"a":1,"b":"two"}` || size != len(got) {
		t.Errorf("got %s (size %d), want the untouched document", got, size)
	}
}
