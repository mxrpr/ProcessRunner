package main

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// shortcut: no and/or or brackets; switch to expr-lang/expr if users need compound conditions.

var varRe = regexp.MustCompile(`\$\{([^}]*)\}`)

// keyRe is the format of a data key, also used when parsing key=value lines from scripts.
var keyRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)

var condOps = []string{"==", "!=", "<=", ">=", "<", ">", "contains"}

type cond struct{ left, op, right string }

// parseCond splits "<operand> <op> <operand>"; the operator must have a space on both sides,
// so operands may themselves contain spaces or operator characters.
func parseCond(s string) (cond, error) {
	s = strings.TrimSpace(s)
	best := -1
	var c cond
	for _, op := range condOps {
		i := strings.Index(s, " "+op+" ")
		if i >= 0 && (best < 0 || i < best) {
			best = i
			c = cond{left: s[:i], op: op, right: s[i+len(op)+2:]}
		}
	}
	if best < 0 {
		return c, fmt.Errorf("condition %q: want <operand> <op> <operand> with op one of %s", s, strings.Join(condOps, " "))
	}
	c.left, c.right = unquote(strings.TrimSpace(c.left)), unquote(strings.TrimSpace(c.right))
	return c, nil
}

// unquote lets a literal be written as "..." (needed for an empty string or surrounding spaces).
func unquote(s string) string {
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		return s[1 : len(s)-1]
	}
	return s
}

// expand replaces ${key} with its data value; an unknown key is an error so typos do not pass silently.
func expand(s string, vars map[string]string) (string, error) {
	var missing string
	out := varRe.ReplaceAllStringFunc(s, func(m string) string {
		k := m[2 : len(m)-1]
		v, ok := vars[k]
		if !ok && missing == "" {
			missing = k
		}
		return v
	})
	if missing != "" {
		return "", fmt.Errorf("unknown variable ${%s}", missing)
	}
	return out, nil
}

// evalCond compares as numbers when both sides parse as numbers, else as strings.
func evalCond(s string, vars map[string]string) (bool, error) {
	c, err := parseCond(s)
	if err != nil {
		return false, err
	}
	l, err := expand(c.left, vars)
	if err != nil {
		return false, err
	}
	r, err := expand(c.right, vars)
	if err != nil {
		return false, err
	}
	if c.op == "contains" {
		return strings.Contains(l, r), nil
	}
	cmp := strings.Compare(l, r)
	ln, lerr := strconv.ParseFloat(strings.TrimSpace(l), 64)
	rn, rerr := strconv.ParseFloat(strings.TrimSpace(r), 64)
	if lerr == nil && rerr == nil {
		cmp = 0
		if ln < rn {
			cmp = -1
		} else if ln > rn {
			cmp = 1
		}
	}
	switch c.op {
	case "==":
		return cmp == 0, nil
	case "!=":
		return cmp != 0, nil
	case "<":
		return cmp < 0, nil
	case ">":
		return cmp > 0, nil
	case "<=":
		return cmp <= 0, nil
	default: // ">="
		return cmp >= 0, nil
	}
}
