package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// shape is the outline of a JSON body: keys, array lengths and top-level values.
func shape(body []byte) (string, bool) {
	d := json.NewDecoder(bytes.NewReader(body))
	d.UseNumber()
	s, err := shapeOf(d, false, false)
	return s, err == nil
}

// outline is a shape with no text from the body in it: keys, numbers, and the length of each string.
func outline(body []byte) (string, bool) {
	d := json.NewDecoder(bytes.NewReader(body))
	d.UseNumber()
	s, err := shapeOf(d, false, true)
	return s, err == nil
}

var plainKey = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,40}$`)

// bounded is a key as it may be shown. The server writes keys too, so one that is long or reads like a
// sentence is shown only by its length.
func bounded(key string) string {
	if plainKey.MatchString(key) {
		return key
	}
	return fmt.Sprintf("key(%d)", len(key))
}

func shapeOf(d *json.Decoder, inArray, noText bool) (string, error) {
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
				sub, err := shapeOf(d, inArray, noText)
				if err != nil {
					return "", err
				}
				key := bounded(fmt.Sprint(k))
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
			sub, err := shapeOf(d, true, noText)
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
		if noText {
			return fmt.Sprintf("str(%d)", len(v)), nil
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
