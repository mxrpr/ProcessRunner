package main

import (
	"slices"
	"strconv"
	"strings"
	"testing"
)

// T-M1: fuzz tests of the parsers that see untrusted input (process XML from editors, data values from
// webhooks, mail and HTTP replies, script output). `go test` runs only the seeds; run one for longer with
// go test -run '^$' -fuzz '^FuzzParseBPMN$' -fuzztime 10s .

func FuzzParseBPMN(f *testing.F) {
	for _, name := range []string{"editor-webhook.bpmn", "editor-timer.bpmn"} {
		f.Add(readEditorBPMN(f, name))
	}
	f.Add(doc(start, script("b", "echo x=1", ""), stop, flow("start", "b"), flow("b", "stop")))
	f.Add(timerXML("1m", true, beatTask))
	f.Add(timerXML("1/9223372036854775807 * * * *", true, "")) // a step that overflowed and panicked
	f.Add(hookXML(callTask("t", "abc"), []string{out("json:a.b", "x")}, hookOn))
	f.Add(`<bpmn:definitions xmlns:bpmn="` + bpmnNS + `"></bpmn:definitions>`)
	f.Fuzz(func(t *testing.T, src string) {
		g, err := parseBPMN(src)
		if err != nil {
			return
		}
		if g.Nodes[g.Start] == nil {
			t.Fatalf("start %q is not a node", g.Start)
		}
		for _, n := range g.Nodes {
			for _, id := range n.Out {
				if g.Nodes[id] == nil {
					t.Fatalf("node %s leads to %q, which is not a node", n.ID, id)
				}
			}
		}
	})
}

func FuzzEvalCond(f *testing.F) {
	for _, c := range []string{"${count} == 5", "${count} >= 5.0", "${ten} > ${count}", "abc < abd",
		"${name} contains Smith", `${empty} == ""`, "${count}", "${count}==5", "", "${nope} == 1", "${a} != ${"} {
		f.Add(c, "John Smith")
	}
	f.Fuzz(func(t *testing.T, cond, value string) {
		vars := map[string]string{"count": "5", "ten": "10", "empty": "", "name": value}
		c, err := parseCond(cond)
		if err == nil && !slices.Contains(condOps, c.op) {
			t.Fatalf("%q: op %q", cond, c.op)
		}
		if _, evalErr := evalCond(cond, vars); evalErr == nil && err != nil {
			t.Fatalf("%q: evaluated, but does not parse: %v", cond, err)
		}
	})
}

func FuzzParseKV(f *testing.F) {
	for _, s := range []string{"a=1\nb=2\r\n", "no line", "=x\nkey with space=1\nok.key-1=a=b", "x=\ny=", ""} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, out string) {
		for k, v := range parseKV(out) {
			if !keyRe.MatchString(k) || strings.ContainsAny(v, "\n") {
				t.Fatalf("%q: pair %q=%q", out, k, v)
			}
		}
	})
}

func FuzzTransform(f *testing.F) {
	payload := `{"user":{"roles":["admin","dev"],"age":42}}`
	for _, c := range [][4]string{
		{"json", "user.roles.1", "", payload}, {"json", "a", "", "not json"}, {"regex", `ID: (\d+)`, "", "ID: 4711"},
		{"split", "|", "1", "a|b"}, {"replace", "a", "b", "aXa"}, {"upper", "", "", "Älice"}, {"length", "", "", "\xff"},
	} {
		f.Add(uint8(slices.Index(transformOps, c[0])), c[1], c[2], c[3])
	}
	f.Fuzz(func(t *testing.T, op uint8, arg, arg2, value string) {
		a := map[string]string{"op": transformOps[int(op)%len(transformOps)], "arg": arg, "arg2": arg2}
		if checkTransform(a) != nil { // the editor's settings are checked on save
			return
		}
		got, err := transform(a, value)
		if err == nil && a["op"] == "length" {
			if _, err := strconv.Atoi(got); err != nil {
				t.Fatalf("length of %q = %q", value, got)
			}
		}
	})
}

func FuzzParseMapping(f *testing.F) {
	for _, s := range []string{"in, mine=own", "back=out, mine", "", " , ", "a=b=c", "a,a", "x=y,y=x"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, list string) {
		pairs, err := parseMapping(list)
		if err != nil {
			return
		}
		seen := map[string]bool{}
		for _, p := range pairs {
			if !keyRe.MatchString(p[0]) || !keyRe.MatchString(p[1]) || seen[p[0]] {
				t.Fatalf("%q: pair %q", list, p)
			}
			seen[p[0]] = true
		}
	})
}
