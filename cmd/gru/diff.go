package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
)

func flatten(prefix string, value any, into map[string]string) {
	switch x := value.(type) {
	case map[string]any:
		for k, v := range x {
			key := k
			if prefix != "" {
				key = prefix + "." + k
			}
			flatten(key, v, into)
		}
	case []any:
		into[prefix+".length"] = strconv.Itoa(len(x))
		for i, v := range x {
			flatten(prefix+"["+strconv.Itoa(i)+"]", v, into)
		}
	default:
		b, _ := json.Marshal(x)
		into[prefix] = string(b)
	}
}

func leaves(body []byte) (map[string]string, bool) {
	var value any
	d := json.NewDecoder(bytes.NewReader(body))
	d.UseNumber()
	if d.Decode(&value) != nil {
		return nil, false
	}
	out := map[string]string{}
	flatten("", value, out)
	return out, true
}

// differences lists what changed between two bodies, one line per JSON path, in path order.
func differences(older, newer []byte) []string {
	if bytes.Equal(older, newer) {
		return nil
	}
	a, okA := leaves(older)
	b, okB := leaves(newer)
	if !okA || !okB {
		return []string{fmt.Sprintf("body: differs (%d bytes, then %d bytes); not JSON, so not compared field by field", len(older), len(newer))}
	}
	var lines []string
	for path, was := range a {
		now, still := b[path]
		switch {
		case !still:
			lines = append(lines, fmt.Sprintf("- %s: %s", path, was))
		case now != was:
			lines = append(lines, fmt.Sprintf("~ %s: %s → %s", path, was, now))
		}
	}
	for path, now := range b {
		if _, had := a[path]; !had {
			lines = append(lines, fmt.Sprintf("+ %s: %s", path, now))
		}
	}
	slices.SortFunc(lines, func(x, y string) int { return bytes.Compare([]byte(x[2:]), []byte(y[2:])) })
	return lines
}
