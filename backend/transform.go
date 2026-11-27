package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"
)

var transformOps = []string{"json", "regex", "split", "replace", "upper", "lower", "trim", "length"}

// checkTransform checks a transform's settings on save: a known op, the args it needs, a valid pattern and
// a whole split index. arg and arg2 are used as written (no ${key}), so they can be checked here.
func checkTransform(a map[string]string) error {
	op := a["op"]
	switch op {
	case "json", "regex", "split", "replace":
		if a["arg"] == "" {
			return fmt.Errorf("op %s needs arg", op)
		}
	case "upper", "lower", "trim", "length":
	default:
		return fmt.Errorf("op must be one of %s, not %q", strings.Join(transformOps, ", "), op)
	}
	if op == "regex" {
		if _, err := regexp.Compile(a["arg"]); err != nil {
			return fmt.Errorf("arg is not a valid pattern: %w", err)
		}
	}
	if op == "split" {
		if i, err := strconv.Atoi(a["arg2"]); err != nil || i < 0 {
			return fmt.Errorf("arg2 (the split index) must be a whole number from 0, not %q", a["arg2"])
		}
	}
	return nil
}

// transform applies the op in a (checked by checkTransform) to v. No match and an index out of range are errors.
func transform(a map[string]string, v string) (string, error) {
	arg, arg2 := a["arg"], a["arg2"]
	switch a["op"] {
	case "json":
		doc, err := decodeJSON([]byte(v))
		if err != nil {
			return "", err
		}
		return jsonPath(doc, arg)
	case "regex":
		re, err := regexp.Compile(arg)
		if err != nil {
			return "", err
		}
		m := re.FindStringSubmatch(v)
		if m == nil {
			return "", fmt.Errorf("pattern %q does not match", arg)
		}
		if len(m) > 1 {
			return m[1], nil
		}
		return m[0], nil
	case "split":
		parts := strings.Split(v, arg)
		i, _ := strconv.Atoi(arg2) // checked on save
		if i >= len(parts) {
			return "", fmt.Errorf("split index %d is out of range: the value has %d parts", i, len(parts))
		}
		return parts[i], nil
	case "replace":
		return strings.ReplaceAll(v, arg, arg2), nil
	case "upper":
		return strings.ToUpper(v), nil
	case "lower":
		return strings.ToLower(v), nil
	case "trim":
		return strings.TrimSpace(v), nil
	default: // length, in characters
		return strconv.Itoa(utf8.RuneCountInString(v)), nil
	}
}

// decodeJSON parses one JSON value, keeping numbers as written.
func decodeJSON(b []byte) (any, error) {
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		return nil, fmt.Errorf("value is not JSON: %w", err)
	}
	if _, err := d.Token(); err != io.EOF {
		return nil, errors.New("value is not JSON: text after the JSON value")
	}
	return v, nil
}

// jsonPath returns the value at path in v: keys and array indexes separated by dots (items.0.id).
// A string comes back as it is, anything else as compact JSON.
func jsonPath(v any, path string) (string, error) {
	for _, seg := range strings.Split(path, ".") {
		switch x := v.(type) {
		case map[string]any:
			var ok bool
			if v, ok = x[seg]; !ok {
				return "", fmt.Errorf("json path %s: no key %q", path, seg)
			}
		case []any:
			i, err := strconv.Atoi(seg)
			if err != nil || i < 0 || i >= len(x) {
				return "", fmt.Errorf("json path %s: index %q is out of range (%d items)", path, seg, len(x))
			}
			v = x[i]
		default:
			return "", fmt.Errorf("json path %s: %q is not inside an object or array", path, seg)
		}
	}
	return jsonString(v)
}

// jsonString returns a decoded JSON value as text: a string as it is, anything else as compact JSON.
func jsonString(v any) (string, error) {
	if s, ok := v.(string); ok {
		return s, nil
	}
	var buf bytes.Buffer
	e := json.NewEncoder(&buf)
	e.SetEscapeHTML(false)
	if err := e.Encode(v); err != nil {
		return "", err
	}
	return strings.TrimSuffix(buf.String(), "\n"), nil
}
