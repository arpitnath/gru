package model

import (
	"bytes"
	"encoding/json"
)

// Value turns JSON into the form gru holds a variable in. Text, numbers, booleans and null become
// themselves. An object or a list is kept as its compact JSON, so the order of its keys is not lost.
func Value(raw []byte) (any, bool) {
	raw = bytes.TrimSpace(raw)
	if !json.Valid(raw) {
		return nil, false
	}
	if raw[0] == '{' || raw[0] == '[' {
		var compact bytes.Buffer
		json.Compact(&compact, raw)
		return json.RawMessage(compact.Bytes()), true
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var scalar any
	d.Decode(&scalar)
	return scalar, true
}

// Values does the same for every entry of a JSON object.
func Values(in map[string]json.RawMessage) map[string]any {
	out := make(map[string]any, len(in))
	for name, raw := range in {
		out[name], _ = Value(raw)
	}
	return out
}
