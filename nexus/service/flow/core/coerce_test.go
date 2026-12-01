package flow

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// The conversion matrix, cell by cell: the lossless directions are converted, everything a declaration cannot hold is an
// error (never a silent empty value).
func TestCoerceFollowsDeclaration(t *testing.T) {
	cases := []struct {
		name    string
		varType string
		value   interface{}
		want    interface{}
		wantErr string
	}{
		{"text stays text", "string", "plain", "plain", ""},
		{"number becomes text", "string", 7.0, "7", ""},
		{"json number becomes text", "string", json.Number("12.5"), "12.5", ""},
		{"boolean becomes text", "string", true, "true", ""},
		{"object is not a string", "string", map[string]interface{}{"a": 1}, nil, "string variable"},

		{"numeric text becomes a number", "number", "7", json.Number("7"), ""},
		{"decimal text keeps its form", "number", "0.1", json.Number("0.1"), ""},
		{"float becomes a number", "number", 7.0, json.Number("7"), ""},
		{"integer becomes a number", "number", int64(9), json.Number("9"), ""},
		{"bad text is refused", "number", "abc", nil, "number variable"},
		{"empty text is refused", "number", "  ", nil, "number variable"},
		{"boolean is not a number", "number", true, nil, "number variable"},
		{"nil is refused", "number", nil, nil, "nil"},

		{"true text becomes true", "boolean", "TRUE", true, ""},
		{"1 becomes true", "boolean", "1", true, ""},
		{"0 becomes false", "boolean", "0", false, ""},
		{"empty text becomes false", "boolean", "", false, ""},
		{"maybe is refused", "boolean", "maybe", nil, "boolean variable"},
		{"a number is not a boolean", "boolean", 1.0, nil, "boolean variable"},

		{"object passes through", "object", map[string]interface{}{"a": 1.0}, map[string]interface{}{"a": 1.0}, ""},
		{"json text is not parsed into an object", "object", `{"a":1}`, nil, "object variable"},

		{"array elements are converted", "array[number]", []interface{}{1.0, "2"}, []interface{}{json.Number("1"), json.Number("2")}, ""},
		{"matching array is left alone", "array[string]", []string{"a"}, []string{"a"}, ""},
		{"array element is refused", "array[number]", []interface{}{"x"}, nil, "element 0"},
		{"array holding nil is refused", "array[string]", []interface{}{nil}, nil, "nil"},
		{"a scalar is not an array", "array[string]", "a", nil, "array[string] variable"},

		{"unknown type says nothing", "text", 5, 5, ""},
	}

	for _, tc := range cases {
		got, err := Coerce(tc.value, tc.varType)
		if tc.wantErr != "" {
			if err == nil {
				t.Errorf("%s: Coerce(%#v, %q) = %#v, want an error", tc.name, tc.value, tc.varType, got)
				continue
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("%s: err = %q, want it to mention %q", tc.name, err, tc.wantErr)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: Coerce(%#v, %q) = %v", tc.name, tc.value, tc.varType, err)
			continue
		}
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: Coerce(%#v, %q) = %#v, want %#v", tc.name, tc.value, tc.varType, got, tc.want)
		}
	}
}

// A declared variable starts out with a value of its type, including the type nobody declared correctly: the declaration
// defect is flowcheck's business (decl_type), and a seeded "" is still better than a nil downstream templates would meet.
func TestZeroValueCoversEveryDeclaration(t *testing.T) {
	cases := map[string]interface{}{
		"string":         "",
		"number":         json.Number("0"),
		"boolean":        false,
		"object":         map[string]interface{}{},
		"array":          []interface{}{},
		"array[number]":  []interface{}{},
		"array[boolean]": []bool{},
		"array[string]":  []string{},
		"array[object]":  []map[string]interface{}{},
		"":               "",
		"text":           "",
	}
	for varType, want := range cases {
		if got := ZeroValue(varType); !reflect.DeepEqual(got, want) {
			t.Errorf("ZeroValue(%q) = %#v, want %#v", varType, got, want)
		}
	}
}

// Writing an output is held to its declaration, while a sub-path write is left alone: the element's type is declared
// nowhere, and refusing it would reject the documented way to fill an object.
func TestSetOutputVarHoldsTheDeclaration(t *testing.T) {
	nr := &NodeResult{}
	nr.InitOutputVars(map[string]interface{}{
		"sum": map[string]interface{}{"type": "number"},
		"box": map[string]interface{}{"type": "object"},
	})

	if err := nr.SetOutputVar("sum", nil); err == nil {
		t.Error("nil into a number output must be refused")
	}
	if err := nr.SetOutputVar("sum", "abc"); err == nil {
		t.Error("text into a number output must be refused")
	}
	if err := nr.SetOutputVar("sum", "7"); err != nil {
		t.Fatalf("SetOutputVar = %v", err)
	}
	if got, ok := nr.OutputVars["sum"].(json.Number); !ok || string(got) != "7" {
		t.Errorf("sum = %#v, want json.Number 7", nr.OutputVars["sum"])
	}
	if err := nr.SetOutputVar("box.k", 1); err != nil {
		t.Fatalf("a sub-path write must not be refused: %v", err)
	}
}

// The flow variable write is held to the flow_vars declaration, which is the authority a targets row cannot override.
func TestSetFlowVarHoldsTheDeclaration(t *testing.T) {
	defs := map[string]interface{}{
		"counter": map[string]interface{}{"type": "number"},
	}
	ctx := &ExecContext{
		Flow:        &Flow{DefFlowVars: defs},
		RunFlowVars: InitFlowVars(defs),
	}
	if err := ctx.SetFlowVar("counter", "7"); err != nil {
		t.Fatalf("SetFlowVar = %v", err)
	}
	if got, ok := ctx.RunFlowVars["counter"].(json.Number); !ok || string(got) != "7" {
		t.Errorf("counter = %#v, want json.Number 7", ctx.RunFlowVars["counter"])
	}
	if err := ctx.SetFlowVar("counter", "abc"); err == nil {
		t.Error("text into a number flow variable must be refused")
	} else if !strings.Contains(err.Error(), "flow variable") {
		t.Errorf("err = %q, want it to name the flow variable", err)
	}
	if err := ctx.SetFlowVar("missing", "1"); err == nil {
		t.Error("writing an undeclared flow variable must be refused")
	}
}
