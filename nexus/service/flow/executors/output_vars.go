package executors

// ensureFixedOutputs adds the fixed output variables to the outputs declaration, returning a new map
// (the caller's data is not modified).
//
// An executor must declare a fixed variable before writing it: SetOutputVar fails outright on an
// undeclared variable, while the frontend config may lag behind the backend (an old node without the
// newly added fixed variable, or one response mode that does not generate a given variable). Relying on
// the config being right would make the executor either fail to write or fail the node outright, so
// everything is topped up here - and the type is corrected rather than merely kept: a declaration saved
// by an older panel can be wrong, and a wrong type is one the author writes expressions against.
func ensureFixedOutputs(outputs map[string]interface{}, fixed map[string]string) map[string]interface{} {
	merged := make(map[string]interface{}, len(outputs)+len(fixed))
	for k, v := range outputs {
		merged[k] = v
	}
	for name, typ := range fixed {
		existing, ok := merged[name].(map[string]interface{})
		if !ok {
			merged[name] = map[string]interface{}{"type": typ}
			continue
		}
		if declared, _ := existing["type"].(string); declared == typ {
			continue
		}
		// The executor owns a fixed variable's type: an older node can carry a wrong one (sse_events was declared
		// array[string] although the executor has always written objects), and the type the panel shows is the type the
		// author writes expressions against. Every other field belongs to the node, so it is kept.
		corrected := make(map[string]interface{}, len(existing))
		for k, v := range existing {
			corrected[k] = v
		}
		corrected["type"] = typ
		merged[name] = corrected
	}
	return merged
}
