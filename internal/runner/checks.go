package runner

import (
	"bytes"
	"encoding/json"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/arpitnath/gru/internal/model"
)

// received is what a plain check can look at.
type received struct {
	status  int
	millis  int64
	headers []model.Header
	body    []byte
}

// undefined is JavaScript's undefined, for a value that is not there.
type undefined struct{}

var (
	// plainLeft is an expression that only reads a value out of the response: no calls, no arithmetic.
	plainLeft   = regexp.MustCompile(`^res\.(status|responseTime|headers(\.[A-Za-z_][\w]*|\[['"][\w-]+['"]\])|body((\.[A-Za-z_][\w]*)|(\[\d+\]))*)$`)
	plainNumber = regexp.MustCompile(`^-?\d+(\.\d+)?$`)
	plainText   = regexp.MustCompile(`^[\w .:@/+,=?&%#!()*;<>|~^-]{0,30}$`)
	bodyStep    = regexp.MustCompile(`\.([A-Za-z_][\w]*)|\[(\d+)\]`)
	headerName  = regexp.MustCompile(`[\w-]+`)
	// inherited are names every JavaScript object answers to without having them as keys.
	inherited = []string{"constructor", "toString", "valueOf", "hasOwnProperty", "isPrototypeOf", "propertyIsEnumerable", "toLocaleString", "__proto__", "__defineGetter__", "__defineSetter__", "__lookupGetter__", "__lookupSetter__"}
	said      = map[string]string{"eq": "to equal", "neq": "to not equal", "gt": "to be above", "gte": "to be at least", "lt": "to be below", "lte": "to be at most"}
)

// looksPlain reports, before anything is sent, whether an assertion is of the kind decided without the
// script engine: a value read from the response, compared with a number, a word or a short text.
func looksPlain(a model.Assertion) bool {
	_, known := said[a.Operator]
	return known && plainLeft.MatchString(strings.TrimSpace(a.Expression)) && !strings.ContainsAny(a.Value, "{`$\\")
}

// expected reads the right-hand side the way Bruno does: true, false, null, undefined, a quoted text, a
// number, or else the text itself. ok is false for forms whose reading in JavaScript is not obvious.
func expected(value string) (v any, ok bool) {
	value = strings.TrimSpace(value)
	switch {
	case value == "true":
		return true, true
	case value == "false":
		return false, true
	case value == "null":
		return nil, true
	case value == "undefined":
		return undefined{}, true
	case len(value) >= 2 && (value[0] == '"' || value[0] == '\'') && value[len(value)-1] == value[0]:
		return value[1 : len(value)-1], true
	case plainNumber.MatchString(value):
		n, err := strconv.ParseFloat(value, 64)
		return n, err == nil && math.Abs(n) <= 1<<53-1
	}
	// Anything else JavaScript would read as a number (1e3, 0x10, Infinity, blank) is left to the engine.
	if _, err := strconv.ParseFloat(value, 64); err == nil || (strings.HasPrefix(value, "0") && len(value) > 1) {
		return nil, false
	}
	return value, true
}

// found reads the left-hand side out of the response. ok is false where JavaScript would do something a
// plain lookup does not: throw, or answer from a prototype.
func found(expression string, res received) (v any, ok bool) {
	expression = strings.TrimSpace(expression)
	switch {
	case expression == "res.status":
		return float64(res.status), true
	case expression == "res.responseTime":
		return float64(res.millis), true
	case strings.HasPrefix(expression, "res.headers"):
		name := headerName.FindString(strings.TrimPrefix(expression, "res.headers"))
		for _, h := range res.headers {
			if h.Name == name {
				return h.Value, true
			}
		}
		return undefined{}, !contains(inherited, name)
	}
	var value any = string(res.body)
	d := json.NewDecoder(bytes.NewReader(res.body))
	d.UseNumber()
	var parsed any
	if d.Decode(&parsed) == nil && !d.More() {
		value = parsed
	}
	for _, step := range bodyStep.FindAllStringSubmatch(strings.TrimPrefix(expression, "res.body"), -1) {
		key, index := step[1], step[2]
		switch at := value.(type) {
		case map[string]any:
			if index != "" {
				key = index
			}
			next, has := at[key]
			if !has {
				if contains(inherited, key) {
					return nil, false
				}
				next = undefined{}
			}
			value = next
		case []any:
			switch {
			case key == "length":
				value = json.Number(strconv.Itoa(len(at)))
			case index == "":
				return nil, false
			default:
				i, _ := strconv.Atoi(index)
				if value = any(undefined{}); i < len(at) {
					value = at[i]
				}
			}
		case string:
			if key != "length" {
				return nil, false
			}
			value = json.Number(strconv.Itoa(len([]rune(at))))
		default:
			return nil, false
		}
	}
	if n, isNumber := value.(json.Number); isNumber {
		f, err := n.Float64()
		return f, err == nil
	}
	return value, true
}

func contains(list []string, s string) bool {
	for _, item := range list {
		if item == s {
			return true
		}
	}
	return false
}

// shown writes a value the way Bruno's failure messages do. ok is false for values whose form there is
// not simple: long or unusual text, numbers written with an exponent, objects and lists.
func shown(v any) (string, bool) {
	switch x := v.(type) {
	case nil:
		return "null", true
	case undefined:
		return "undefined", true
	case bool:
		return strconv.FormatBool(x), true
	case string:
		return "'" + x + "'", plainText.MatchString(x)
	case float64:
		if x == 0 {
			// Bruno's messages write zero with its sign.
			return map[bool]string{false: "+0", true: "-0"}[math.Signbit(x)], true
		}
		size := math.Abs(x)
		whole := x == math.Trunc(x) && size < 1e21
		return strconv.FormatFloat(x, 'f', -1, 64), whole || (size >= 1e-6 && size < 1e21)
	}
	return "", false
}

// plainChecks decides a request's assertions without the script engine. ok is false as soon as one of them
// is not certain to come out as Bruno's own code would decide and word it; then the engine runs them all.
func plainChecks(assertions []model.Assertion, res received) (checks []model.Check, ok bool) {
	for _, a := range assertions {
		if a.Disabled {
			continue
		}
		if !looksPlain(a) {
			return nil, false
		}
		left, readable := found(a.Expression, res)
		right, understood := expected(a.Value)
		leftText, leftShown := shown(left)
		rightText, rightShown := shown(right)
		if !readable || !understood || !leftShown || !rightShown {
			return nil, false
		}
		var holds bool
		switch a.Operator {
		case "eq", "neq":
			holds = (left == right) == (a.Operator == "eq")
		default:
			l, leftIsNumber := left.(float64)
			r, rightIsNumber := right.(float64)
			if !leftIsNumber || !rightIsNumber {
				return nil, false
			}
			holds = map[string]bool{"gt": l > r, "gte": l >= r, "lt": l < r, "lte": l <= r}[a.Operator]
		}
		check := model.Check{Kind: "assert", Name: strings.TrimSpace(a.Expression + " " + strings.TrimSpace(a.Operator+" "+a.Value)), OK: holds}
		if !holds {
			check.Found = "expected " + leftText + " " + said[a.Operator] + " " + rightText
		}
		checks = append(checks, check)
	}
	return checks, true
}
