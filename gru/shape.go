package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

// shape prints the outline of a JSON body: keys, array lengths and top-level values.
func shape(body []byte) (string, bool) {
	d := json.NewDecoder(bytes.NewReader(body))
	d.UseNumber()
	s, err := shapeOf(d, false)
	return s, err == nil
}

func shapeOf(d *json.Decoder, inArray bool) (string, error) {
	t, err := d.Token()
	if err != nil {
		return "", err
	}
	switch v := t.(type) {
	case json.Delim:
		if v == '{' {
			var parts []string
			for d.More() {
				k, _ := d.Token()
				sub, err := shapeOf(d, inArray)
				if err != nil {
					return "", err
				}
				key := fmt.Sprint(k)
				switch {
				case !inArray:
					key += ":" + sub
				case strings.HasPrefix(sub, "["):
					key += ":[…]"
				case strings.HasPrefix(sub, "{"):
					key += ":{…}"
				}
				parts = append(parts, key)
			}
			d.Token()
			return "{" + strings.Join(parts, ",") + "}", nil
		}
		n, first := 0, ""
		for d.More() {
			sub, err := shapeOf(d, true)
			if err != nil {
				return "", err
			}
			if n == 0 {
				first = sub
			}
			n++
		}
		d.Token()
		if n == 0 {
			return "[]", nil
		}
		return fmt.Sprintf("[%d×%s]", n, first), nil
	case string:
		if inArray {
			return "str", nil
		}
		if len(v) > 24 {
			v = v[:24] + "…"
		}
		return fmt.Sprintf("%q", v), nil
	case json.Number:
		if inArray {
			return "num", nil
		}
		return v.String(), nil
	default:
		return fmt.Sprint(v), nil
	}
}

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
				return nil, fmt.Errorf("no key %q. Keys here: %s", seg, strings.Join(keys, ", "))
			}
			v = n
		case []any:
			var i int
			if _, err := fmt.Sscanf(seg, "%d", &i); err != nil || i < 0 || i >= len(x) {
				return nil, fmt.Errorf("index %q is outside this array of %d", seg, len(x))
			}
			v = x[i]
		default:
			return nil, fmt.Errorf("cannot go into %q: the value there is not an object or array", seg)
		}
	}
	return v, nil
}
