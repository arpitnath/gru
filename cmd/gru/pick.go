package main

import (
	"fmt"
	"slices"
	"strings"

	"github.com/arpitnath/gru/internal/model"
)

// pick walks a path like items[0].id through decoded JSON.
func pick(v any, path string) (any, error) {
	for _, seg := range strings.FieldsFunc(path, func(r rune) bool { return r == '.' || r == '[' || r == ']' }) {
		switch x := v.(type) {
		case map[string]any:
			n, ok := x[seg]
			if !ok {
				keys := make([]string, 0, len(x))
				for k := range x {
					keys = append(keys, k)
				}
				slices.Sort(keys)
				return nil, model.Problemf(model.NotFound, "no key %q", seg).WithFix("Keys here: %s", strings.Join(keys, ", "))
			}
			v = n
		case []any:
			var i int
			if _, err := fmt.Sscanf(seg, "%d", &i); err != nil || i < 0 || i >= len(x) {
				return nil, model.Problemf(model.NotFound, "index %q is outside this array of %d", seg, len(x))
			}
			v = x[i]
		default:
			return nil, model.Problemf(model.NotFound, "cannot go into %q: the value there is not an object or array", seg)
		}
	}
	return v, nil
}
