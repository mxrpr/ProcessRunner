package main

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// doc wraps process children in BPMN definitions. The runner namespace uses prefix "r"
// on purpose: attributes must match on the namespace URI, not on the prefix.
func doc(body ...string) string {
	return `<?xml version="1.0" encoding="UTF-8"?>
<bpmn:definitions xmlns:bpmn="http://www.omg.org/spec/BPMN/20100524/MODEL" xmlns:r="http://bpmn-runner/schema/1.0" id="d">
<bpmn:process id="p">` + strings.Join(body, "\n") + `</bpmn:process></bpmn:definitions>`
}

func flow(from, to string) string {
	return fmt.Sprintf(`<bpmn:sequenceFlow id="f_%s_%s" sourceRef="%s" targetRef="%s"/>`, from, to, from, to)
}

const (
	start = `<bpmn:startEvent id="start"/>`
	stop  = `<bpmn:endEvent id="stop"/>`
)

func TestParseBPMNValid(t *testing.T) {
	g, err := parseBPMN(doc(start,
		`<bpmn:exclusiveGateway id="if1" r:kind="if" r:condition="${x} > 3"/>`,
		`<bpmn:exclusiveGateway id="else1" r:kind="else"/>`,
		`<bpmn:sendTask id="mail" r:to="a@b.c"/>`,
		stop,
		flow("start", "if1"), flow("if1", "else1"), flow("if1", "mail"), // else flow first: parse must reorder
		flow("mail", "stop"), flow("else1", "stop")))
	if err != nil {
		t.Fatal(err)
	}
	if n := g.Nodes["if1"]; n.Type != "if" || n.Out[0] != "mail" || n.Out[1] != "else1" || n.Attrs["condition"] != "${x} > 3" {
		t.Errorf("if1 = %+v", n)
	}
	if g.Start != "start" || g.HasScript() {
		t.Errorf("start=%q hasScript=%v", g.Start, g.HasScript())
	}
}

func TestParseBPMNErrors(t *testing.T) {
	cases := map[string]struct{ xml, want string }{
		"missing start": {doc(stop), "no start event"},
		"two starts":    {doc(start, `<bpmn:startEvent id="s2"/>`, stop, flow("start", "stop"), flow("s2", "stop")), "more than one start"},
		"no stop":       {doc(start, `<bpmn:sendTask id="m"/>`, flow("start", "m"), flow("m", "m")), "no end event"},
		"if without else flow": {doc(start,
			`<bpmn:exclusiveGateway id="if1" r:kind="if" r:condition="1 == 1"/>`, `<bpmn:sendTask id="m"/>`, stop,
			flow("start", "if1"), flow("if1", "m"), flow("if1", "stop"), flow("m", "stop")), "else element"},
		"if with one flow": {doc(start, `<bpmn:exclusiveGateway id="if1" r:kind="if" r:condition="1 == 1"/>`, stop,
			flow("start", "if1"), flow("if1", "stop")), "exactly 2 outgoing"},
		"bad condition": {doc(start, `<bpmn:exclusiveGateway id="if1" r:kind="if" r:condition="x"/>`, stop,
			flow("start", "if1"), flow("if1", "stop")), "condition"},
		"gateway without kind": {doc(start, `<bpmn:exclusiveGateway id="g"/>`, stop, flow("start", "g"), flow("g", "stop")), "runner:kind"},
		"unreachable":          {doc(start, stop, `<bpmn:endEvent id="stop2"/>`, flow("start", "stop")), "cannot be reached"},
		"unsupported element":  {doc(start, `<bpmn:task id="t"/>`, stop, flow("start", "t"), flow("t", "stop")), "not supported"},
		"dangling flow":        {doc(start, stop, flow("start", "nope")), "must connect"},
		"bad shell": {doc(start, `<bpmn:scriptTask id="s" r:shell="sh" r:script="echo"/>`, stop,
			flow("start", "s"), flow("s", "stop")), "shell"},
		"bad timeout": {doc(start, `<bpmn:scriptTask id="s" r:script="echo" r:timeoutSec="0"/>`, stop,
			flow("start", "s"), flow("s", "stop")), "timeoutSec"},
		"bad outputVar": {doc(start, `<bpmn:scriptTask id="s" r:script="echo" r:outputVar="a b"/>`, stop,
			flow("start", "s"), flow("s", "stop")), "outputVar"},
		"call without process": {doc(start, `<bpmn:callActivity id="c"/>`, stop,
			flow("start", "c"), flow("c", "stop")), "process must be a process id"},
		"call with bad process id": {doc(start, `<bpmn:callActivity id="c" r:process="../users"/>`, stop,
			flow("start", "c"), flow("c", "stop")), "process must be a process id"},
		"call with two flows": {doc(start, `<bpmn:callActivity id="c" r:process="b"/>`, stop, `<bpmn:endEvent id="stop2"/>`,
			flow("start", "c"), flow("c", "stop"), flow("c", "stop2")), "exactly 1 outgoing"},
		"call inputs bad item": {doc(start, `<bpmn:callActivity id="c" r:process="b" r:inputs="a=b=c"/>`, stop,
			flow("start", "c"), flow("c", "stop")), `inputs: item "a=b=c" must be key=key or key`},
		"call inputs empty item": {doc(start, `<bpmn:callActivity id="c" r:process="b" r:inputs="a,,b"/>`, stop,
			flow("start", "c"), flow("c", "stop")), `inputs: item "" must be`},
		"call outputs bad key": {doc(start, `<bpmn:callActivity id="c" r:process="b" r:outputs="x=a b"/>`, stop,
			flow("start", "c"), flow("c", "stop")), `outputs: item "x=a b" must be`},
		"call outputs twice": {doc(start, `<bpmn:callActivity id="c" r:process="b" r:outputs="x=a, x"/>`, stop,
			flow("start", "c"), flow("c", "stop")), "outputs: x is set twice"},
		"not xml":       {"<nope", "invalid XML"},
		"wrong root ns": {`<definitions xmlns="urn:x"><process/></definitions>`, "root element"},
	}
	for name, c := range cases {
		_, err := parseBPMN(c.xml)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want it to contain %q", name, err, c.want)
		}
	}
}

func TestParseBPMNIgnoresForeignNamespace(t *testing.T) {
	// runner:kind in another namespace must not count.
	x := strings.Replace(doc(start, `<bpmn:exclusiveGateway id="g" o:kind="if" o:condition="1 == 1"/>`, stop,
		flow("start", "g"), flow("g", "stop")), `id="d"`, `id="d" xmlns:o="urn:other"`, 1)
	if _, err := parseBPMN(x); err == nil || !strings.Contains(err.Error(), "runner:kind") {
		t.Errorf("err = %v", err)
	}
}

func TestParseBPMNIgnoresComments(t *testing.T) {
	// A comment (text annotation) is not a node, connected or not.
	g, err := parseBPMN(doc(start, stop, flow("start", "stop"),
		`<bpmn:textAnnotation id="c1"><bpmn:text>loose note</bpmn:text></bpmn:textAnnotation>`,
		`<bpmn:textAnnotation id="c2"><bpmn:text>on start</bpmn:text></bpmn:textAnnotation>`,
		`<bpmn:association id="a" sourceRef="start" targetRef="c2"/>`))
	if err != nil {
		t.Fatal(err)
	}
	if len(g.Nodes) != 2 {
		t.Errorf("nodes = %v", g.Nodes)
	}
}

func TestParseMapping(t *testing.T) {
	got, err := parseMapping(" a , b=c,d.e=f-g ")
	want := [][2]string{{"a", "a"}, {"b", "c"}, {"d.e", "f-g"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, %v; want %v", got, err, want)
	}
	if got, err := parseMapping("  "); err != nil || len(got) != 0 {
		t.Errorf("blank: got %v, %v", got, err)
	}
	for _, bad := range []string{"a,", "=a", "a=", "a=b,a=c"} {
		if _, err := parseMapping(bad); err == nil {
			t.Errorf("%q: no error", bad)
		}
	}
}
