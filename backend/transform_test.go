package main

import (
	"strings"
	"testing"
)

func TestTransformOps(t *testing.T) {
	line := "  ID: 4711 | Name: Älice | alice@example.com  "
	payload := `{"user":{"roles":["admin","dev"],"age":42,"ok":true,"none":null,"tags":{"a":"<b>"}}}`
	for _, c := range []struct {
		op, arg, arg2, value, want string
	}{
		{"json", "user.roles.1", "", payload, "dev"},
		{"json", "user.roles", "", payload, `["admin","dev"]`},
		{"json", "user.tags", "", payload, `{"a":"<b>"}`},
		{"json", "user.age", "", payload, "42"},
		{"json", "user.ok", "", payload, "true"},
		{"json", "user.none", "", payload, "null"},
		{"regex", `ID: (\d+)`, "", line, "4711"},
		{"regex", `[a-z]+@[a-z.]+`, "", line, "alice@example.com"},
		{"split", "|", "1", line, " Name: Älice "},
		{"split", "|", "0", "abc", "abc"},
		{"replace", "Name: ", "", " Name: Älice ", " Älice "},
		{"replace", "a", "b", "aXa", "bXb"},
		{"upper", "", "", "Älice", "ÄLICE"},
		{"lower", "", "", "ÄLICE", "älice"},
		{"trim", "", "", " \t x y \n", "x y"},
		{"length", "", "", line, "46"},
		{"length", "", "", "", "0"},
	} {
		a := map[string]string{"op": c.op, "arg": c.arg, "arg2": c.arg2}
		if err := checkTransform(a); err != nil {
			t.Errorf("%v: check: %v", c, err)
		}
		if got, err := transform(a, c.value); err != nil || got != c.want {
			t.Errorf("%s %q %q on %q = %q, %v; want %q", c.op, c.arg, c.arg2, c.value, got, err, c.want)
		}
	}
	for _, c := range []struct {
		op, arg, arg2, value, want string
	}{
		{"json", "user.x", "", payload, `no key "x"`},
		{"json", "user.roles.2", "", payload, `index "2" is out of range (2 items)`},
		{"json", "user.roles.a", "", payload, `index "a" is out of range`},
		{"json", "user.age.x", "", payload, "is not inside an object or array"},
		{"json", "a", "", "not json", "value is not JSON"},
		{"json", "a", "", `{"a":1} {"b":2}`, "text after the JSON value"},
		{"regex", `x(\d)`, "", "abc", "does not match"},
		{"split", ",", "2", "a,b", "split index 2 is out of range: the value has 2 parts"},
	} {
		_, err := transform(map[string]string{"op": c.op, "arg": c.arg, "arg2": c.arg2}, c.value)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s %q on %q: err = %v, want %q", c.op, c.arg, c.value, err, c.want)
		}
	}
}

func TestTransformChecks(t *testing.T) {
	for attrs, want := range map[string]string{
		`r:op="trim"`:                        "",
		``:                                   `op must be one of json, regex, split, replace, upper, lower, trim, length, not ""`,
		`r:op="reverse"`:                     "op must be one of",
		`r:op="regex"`:                       "op regex needs arg",
		`r:op="regex" r:arg="a(b"`:           "arg is not a valid pattern",
		`r:op="split" r:arg=","`:             `arg2 (the split index) must be a whole number from 0, not ""`,
		`r:op="split" r:arg="," r:arg2="x"`:  "arg2 (the split index) must be",
		`r:op="split" r:arg="," r:arg2="-1"`: "arg2 (the split index) must be",
		`r:op="split" r:arg="," r:arg2="3"`:  "",
		`r:op="replace" r:arg="a"`:           "",
		`r:op="json"`:                        "op json needs arg",
	} {
		_, err := parseBPMN(oneStep(withIO("serviceTask", "t", `r:kind="transform" `+attrs, in("value", "data", "v"))))
		if (want == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), want)) {
			t.Errorf("%s: err = %v, want %q", attrs, err, want)
		}
	}
	if _, err := parseBPMN(oneStep(withIO("serviceTask", "t", `r:kind="transform" r:op="trim"`))); err == nil ||
		!strings.Contains(err.Error(), "input value is not set") {
		t.Errorf("no value: err = %v", err)
	}
}

func TestTransformStep(t *testing.T) {
	s := newStore(t, map[string]string{"line": " a,b "})
	run, data := mustRun(t, s, oneStep(withIO("serviceTask", "t", `r:kind="transform" r:op="split" r:arg="," r:arg2="1"`,
		in("value", "data", "line"), out("result", "second"))))
	if run.Status != "ok" || data["second"] != "b " {
		t.Errorf("data=%v run=%s", data, runJSON(t, run))
	}
	run, _ = mustRun(t, s, oneStep(withIO("serviceTask", "t", `r:kind="transform" r:op="regex" r:arg="z"`,
		in("value", "data", "line"), out("result", "x"))))
	if run.Status != "failed" || !strings.Contains(run.Error, "does not match") {
		t.Errorf("run = %s", runJSON(t, run))
	}
}
