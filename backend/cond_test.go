package main

import "testing"

func TestEvalCond(t *testing.T) {
	vars := map[string]string{"count": "5", "name": "John Smith", "ten": "10", "empty": ""}
	cases := []struct {
		cond string
		want bool
	}{
		{"${count} == 5", true},
		{"${count} == 5.0", true}, // numeric compare
		{"${count} != 5", false},
		{"${count} != 6", true},
		{"${count} > 3", true},
		{"${count} > 5", false},
		{"${count} >= 5", true},
		{"${count} < 10", true},
		{"${count} < 5", false},
		{"${count} <= 5", true},
		{"${ten} > ${count}", true}, // numbers: "10" < "5" as strings, 10 > 5 as numbers
		{"abc < abd", true},         // strings
		{"${name} == John Smith", true},
		{"${name} contains Smith", true},
		{"${name} contains smith", false},
		{`${empty} == ""`, true},
		{`${name} == ""`, false},
	}
	for _, c := range cases {
		got, err := evalCond(c.cond, vars)
		if err != nil || got != c.want {
			t.Errorf("%q = %v, %v; want %v", c.cond, got, err, c.want)
		}
	}
}

func TestEvalCondErrors(t *testing.T) {
	for _, s := range []string{"${count}", "${count}==5", "", "${nope} == 1"} {
		if _, err := evalCond(s, map[string]string{"count": "5"}); err == nil {
			t.Errorf("%q: want error", s)
		}
	}
}
