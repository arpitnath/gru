package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
)

// shape is the outline of a JSON body: keys, array lengths and top-level values.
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
