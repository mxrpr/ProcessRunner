package main

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// maxCalcDepth bounds the nesting of parentheses and unary minus, so a hostile expression cannot exhaust the stack.
const maxCalcDepth = 100

// calcFn evaluates a parsed expression against the data.
type calcFn func(vars map[string]string) (float64, error)

// calc evaluates a set_data calc input: numbers and ${key} values with + - * / %, parentheses and unary
// minus. The result is formatted by formatNum.
func calc(expr string, vars map[string]string) (string, error) {
	f, err := parseCalc(expr)
	if err != nil {
		return "", err
	}
	v, err := f(vars)
	if err != nil {
		return "", err
	}
	return formatNum(v), nil
}

// formatNum formats v with up to 10 decimal places and no trailing zeros: 60, 59.97.
func formatNum(v float64) string {
	s := strings.TrimRight(strings.TrimRight(strconv.FormatFloat(v, 'f', 10, 64), "0"), ".")
	if s == "-0" {
		return "0"
	}
	return s
}

// parseCalc parses expr (checked on save); ${key} values are looked up when the result is evaluated.
func parseCalc(expr string) (calcFn, error) {
	p := &calcParser{s: expr}
	f, err := p.sum()
	if err == nil && p.peek() != 0 {
		err = fmt.Errorf("unexpected %q at position %d", p.s[p.pos], p.pos+1)
	}
	if err != nil {
		return nil, fmt.Errorf("calc %q: %w", expr, err)
	}
	return f, nil
}

type calcParser struct {
	s          string
	pos, depth int
}

// peek skips spaces and returns the next byte, 0 at the end.
func (p *calcParser) peek() byte {
	for p.pos < len(p.s) && (p.s[p.pos] == ' ' || p.s[p.pos] == '\t') {
		p.pos++
	}
	if p.pos == len(p.s) {
		return 0
	}
	return p.s[p.pos]
}

func (p *calcParser) sum() (calcFn, error) {
	l, err := p.product()
	for err == nil && (p.peek() == '+' || p.peek() == '-') {
		op := p.s[p.pos]
		p.pos++
		var r calcFn
		r, err = p.product()
		l = binary(op, l, r)
	}
	return l, err
}

func (p *calcParser) product() (calcFn, error) {
	l, err := p.unary()
	for err == nil && (p.peek() == '*' || p.peek() == '/' || p.peek() == '%') {
		op := p.s[p.pos]
		p.pos++
		var r calcFn
		r, err = p.unary()
		l = binary(op, l, r)
	}
	return l, err
}

func (p *calcParser) unary() (calcFn, error) {
	p.depth++
	defer func() { p.depth-- }()
	if p.depth > maxCalcDepth {
		return nil, errors.New("nested too deeply")
	}
	switch c := p.peek(); {
	case c == '-':
		p.pos++
		f, err := p.unary()
		return func(vars map[string]string) (float64, error) {
			v, err := f(vars)
			return -v, err
		}, err
	case c == '(':
		p.pos++
		f, err := p.sum()
		if err == nil && p.peek() != ')' {
			err = fmt.Errorf("missing ) at position %d", p.pos+1)
		}
		p.pos++
		return f, err
	case c == '$':
		return p.variable()
	case c >= '0' && c <= '9' || c == '.':
		start := p.pos
		for p.pos < len(p.s) && (p.s[p.pos] >= '0' && p.s[p.pos] <= '9' || p.s[p.pos] == '.') {
			p.pos++
		}
		v, err := strconv.ParseFloat(p.s[start:p.pos], 64)
		if err != nil {
			return nil, fmt.Errorf("invalid number %q", p.s[start:p.pos])
		}
		return func(map[string]string) (float64, error) { return v, nil }, nil
	case c == 0:
		return nil, errors.New("a number is missing at the end")
	default:
		return nil, fmt.Errorf("unexpected %q at position %d", c, p.pos+1)
	}
}

// variable parses ${key}; its data value must be a number.
func (p *calcParser) variable() (calcFn, error) {
	end := strings.IndexByte(p.s[p.pos:], '}')
	if !strings.HasPrefix(p.s[p.pos:], "${") || end < 0 {
		return nil, fmt.Errorf("expected ${key} at position %d", p.pos+1)
	}
	k := p.s[p.pos+2 : p.pos+end]
	p.pos += end + 1
	return func(vars map[string]string) (float64, error) {
		s, ok := vars[k]
		if !ok {
			return 0, fmt.Errorf("unknown variable ${%s}", k)
		}
		v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
		if err != nil || math.IsInf(v, 0) || math.IsNaN(v) {
			return 0, fmt.Errorf("${%s} is not a number: %q", k, s[:min(len(s), 40)])
		}
		return v, nil
	}, nil
}

func binary(op byte, l, r calcFn) calcFn {
	return func(vars map[string]string) (float64, error) {
		a, err := l(vars)
		if err != nil {
			return 0, err
		}
		b, err := r(vars)
		if err != nil {
			return 0, err
		}
		switch op {
		case '+':
			a += b
		case '-':
			a -= b
		case '*':
			a *= b
		default: // '/', '%'
			if b == 0 {
				return 0, errors.New("division by zero")
			}
			if op == '/' {
				a /= b
			} else {
				a = math.Mod(a, b)
			}
		}
		if math.IsInf(a, 0) {
			return 0, errors.New("the result is too large")
		}
		return a, nil
	}
}
