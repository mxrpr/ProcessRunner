package main

import (
	"strings"
	"testing"
)

func TestCalc(t *testing.T) {
	vars := map[string]string{"price": "19.99", "qty": " 3 ", "neg": "-2", "word": "abc", "zero": "0", "inf": "Inf"}
	for expr, want := range map[string]string{
		"1 + 2 * 3":               "7",
		"(1 + 2) * 3":             "9",
		"10 - 4 - 3":              "3", // left to right
		"100 / 10 / 5":            "2",
		"7 % 4 * 2":               "6",
		"2 * -3":                  "-6",
		"-(2 + 3)":                "-5",
		"--4":                     "4",
		"- ${neg}":                "2",
		"${price} * ${qty}":       "59.97",
		"0.1 + 0.2":               "0.3",
		"1 / 3":                   "0.3333333333",
		"2 / 3":                   "0.6666666667",
		"10 / 4":                  "2.5",
		"-0 * 5":                  "0",
		"1000000 * 1000000":       "1000000000000",
		"5.5 % 2":                 "1.5",
		".5 + 1":                  "1.5",
		"\t( ( 1 ) )":             "1",
		"${price} * ${qty} * .27": "16.1919",
	} {
		got, err := calc(expr, vars)
		if err != nil || got != want {
			t.Errorf("calc(%q) = %q, %v; want %s", expr, got, err, want)
		}
	}
	for expr, want := range map[string]string{
		"1 / 0":          "division by zero",
		"1 % ${zero}":    "division by zero",
		"${word} + 1":    `${word} is not a number: "abc"`,
		"${inf} + 1":     "${inf} is not a number",
		"${missing} + 1": "unknown variable ${missing}",
		"1 +":            "a number is missing at the end",
		"":               "a number is missing at the end",
		"(1 + 2":         "missing )",
		"1 2":            `unexpected '2' at position 3`,
		"1.2.3":          `invalid number "1.2.3"`,
		"2 ^ 3":          `unexpected '^'`,
		"abc":            `unexpected 'a'`,
		"${price":        "expected ${key}",
		"$x":             "expected ${key}",
		"1e308 * 10":     "unexpected 'e'",
		strings.Repeat("(", 200) + "1" + strings.Repeat(")", 200): "nested too deeply",
		strings.Repeat("-", 200) + "1":                            "nested too deeply",
	} {
		_, err := calc(expr, vars)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("calc(%q) error = %v, want %q", expr, err, want)
		}
	}
	if _, err := calc("${big} * ${big}", map[string]string{"big": "1e300"}); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Errorf("overflow error = %v", err)
	}
}

func TestSetData(t *testing.T) {
	setTask := func(io ...string) string { return oneStep(withIO("serviceTask", "t", `r:kind="set"`, io...)) }
	s := newStore(t, map[string]string{"name": "Ann", "price": "old"})
	run, data := mustRun(t, s, setTask(in("price", "text", "19.99"), in("qty", "text", "3"),
		in("total", "calc", "${price} * ${qty}"), in("who", "data", "name"),
		in("summary", "text", "${who}: ${total}")))
	want := map[string]string{"name": "Ann", "price": "19.99", "qty": "3", "total": "59.97", "who": "Ann", "summary": "Ann: 59.97"}
	if run.Status != "ok" || !mapsEqual(data, want) {
		t.Errorf("data = %v run=%s", data, runJSON(t, run))
	}
	if run.Steps[1].Outputs["total"] != "59.97" {
		t.Errorf("step outputs = %v", run.Steps[1].Outputs)
	}

	// A failing row writes nothing, also not the rows before it.
	s = newStore(t, map[string]string{"x": "abc"})
	run, data = mustRun(t, s, setTask(in("a", "text", "1"), in("b", "calc", "${x} * 2")))
	if run.Status != "failed" || !strings.Contains(run.Error, "b: ${x} is not a number") || data["a"] != "" {
		t.Errorf("data = %v run=%s", data, runJSON(t, run))
	}

	for io, want := range map[string]string{
		in("a", "calc", "1 +"):    "input a: calc \"1 +\"",
		in("a", "script", "x"):    "source must be data, text or calc",
		in("a b", "text", "x"):    "input name \"a b\" must be",
		out("a", "a"):             `has no output "a"`,
		in("a", "calc", "${b}/2"): "",
	} {
		_, err := parseBPMN(setTask(io))
		if (want == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), want)) {
			t.Errorf("%s: err = %v, want %q", io, err, want)
		}
	}
	// calc is set_data's own source.
	if _, err := parseBPMN(oneStep(withIO("serviceTask", "t", `r:kind="transform" r:op="trim"`, in("value", "calc", "1")))); err == nil ||
		!strings.Contains(err.Error(), "source must be data or text") {
		t.Errorf("calc on transform: err = %v", err)
	}
}
