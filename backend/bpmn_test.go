package main

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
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

// readEditorBPMN returns testdata/<name>, a process as the editor saves it: bpmn-moddle's toXML (format: true)
// with assets/runner-moddle.json, the call behind the editor's saveXML.
func readEditorBPMN(t testing.TB, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// T-M6: the contract between the editor's moddle (runner-moddle.json) and parseBPMN. Each file has the runner
// attributes and runner:io of several element types, process settings and a comment (text annotation and
// association, which carry no behaviour); one starts by webhook, the other by timer.
func TestEditorSavedBPMN(t *testing.T) {
	g, err := parseBPMN(readEditorBPMN(t, "editor-webhook.bpmn"))
	if err != nil {
		t.Fatal(err)
	}
	wantSettings := map[string]string{"logLevel": "debug", "webhookEnabled": "true", "webhookSecret": "gh-hook"}
	if !reflect.DeepEqual(g.Settings, wantSettings) || g.Start != "StartEvent_1" || g.Timer != nil {
		t.Errorf("webhook process: settings %v, start %q, timer %v", g.Settings, g.Start, g.Timer)
	}
	compareNodes(t, "webhook", g, map[string]*Node{
		"StartEvent_1": {ID: "StartEvent_1", Name: "Order in", Type: "webhook_start", Attrs: map[string]string{},
			Out: []string{"Gateway_1"}, Outputs: []ioOut{{"body", "raw"}, {"json:order.id", "orderId"},
				{"header:X-Request-Id", "requestId"}, {"query:mode", "mode"}}},
		// The branches in evaluation order: by runner:order, the default last.
		"Gateway_1": {ID: "Gateway_1", Name: "Which way", Type: "switch", Attrs: map[string]string{"kind": "switch"},
			Out: []string{"Activity_script", "Activity_http", "Activity_set"}, Branches: []Branch{
				{ID: "Flow_4", Name: "count", Target: "Activity_script", Cond: "${mode} == count", Order: 1},
				{ID: "Flow_2", Name: "fast", Target: "Activity_http", Cond: "${mode} == fast", Order: 2},
				{ID: "Flow_3", Name: "otherwise", Target: "Activity_set", Default: true}}},
		"Activity_http": {ID: "Activity_http", Name: "Notify", Type: "http_request", Attrs: map[string]string{"kind": "http",
			"timeoutSec": "30", "authSecret": "api-token", "authHeader": "Authorization", "authPrefix": "Bearer "},
			Out: []string{"Event_end"}, Inputs: []ioIn{{"url", "text", "https://api.example.com/orders/${orderId}"},
				{"method", "text", "POST"}, {"body", "data", "raw"}}, Outputs: []ioOut{{"status", "httpStatus"}, {"json:ok", "ok"}}},
		"Activity_script": {ID: "Activity_script", Name: "Count", Type: "run_bash_ps", Attrs: map[string]string{"shell": "bash",
			"timeoutSec": "60"}, Out: []string{"Event_end"}, Inputs: []ioIn{{"script", "text", "echo done=1"}, {"ORDER", "data", "orderId"}},
			Outputs: []ioOut{{"kv:done", "done"}, {"exitCode", "exit"}}},
		"Activity_set": {ID: "Activity_set", Name: "Remember", Type: "set_data", Attrs: map[string]string{"kind": "set"},
			Out: []string{"Event_end"}, Inputs: []ioIn{{"note", "text", "slow ${orderId}"}, {"seen", "calc", "${seen} + 1"}}},
		"Event_end": {ID: "Event_end", Name: "Done", Type: "stop", Attrs: map[string]string{}},
	})

	g, err = parseBPMN(readEditorBPMN(t, "editor-timer.bpmn"))
	if err != nil {
		t.Fatal(err)
	}
	wantSettings = map[string]string{"timerEnabled": "true", "aiProvider": "claude", "aiSecret": "claude-key",
		"smtpHost": "mail.example.com", "smtpPort": "587"}
	if !reflect.DeepEqual(g.Settings, wantSettings) || g.Start != "StartEvent_1" || g.Timer == nil {
		t.Errorf("timer process: settings %v, start %q, timer %v", g.Settings, g.Start, g.Timer)
	}
	// */10 * * * *: the next firing after 10:03 is 10:10.
	if next := g.Timer.next(time.Date(2026, 1, 2, 10, 3, 0, 0, time.UTC)); !next.Equal(time.Date(2026, 1, 2, 10, 10, 0, 0, time.UTC)) {
		t.Errorf("next firing = %v", next)
	}
	compareNodes(t, "timer", g, map[string]*Node{
		"StartEvent_1": {ID: "StartEvent_1", Name: "Every 10 minutes", Type: "start", Attrs: map[string]string{},
			Out: []string{"Activity_call"}},
		"Activity_call": {ID: "Activity_call", Name: "Fetch", Type: "call_process", Attrs: map[string]string{"process": "fetch-orders"},
			Out: []string{"Gateway_if"}, Inputs: []ioIn{{"since", "data", "lastRun"}}, Outputs: []ioOut{{"count", "count"}}},
		// &#62; is >; Out[0] is the true target, though the flow to the else element comes first.
		"Gateway_if": {ID: "Gateway_if", Name: "Many?", Type: "if", Attrs: map[string]string{"kind": "if"},
			Out: []string{"Activity_ai", "Gateway_else"}, Inputs: []ioIn{{"condition", "text", "${count} > 3"}}},
		"Gateway_else": {ID: "Gateway_else", Type: "else", Attrs: map[string]string{"kind": "else"}, Out: []string{"Activity_transform"}},
		"Activity_ai": {ID: "Activity_ai", Name: "Summarize", Type: "ai_prompt", Attrs: map[string]string{"kind": "ai", "timeoutSec": "120"},
			Out: []string{"Activity_mail"}, Inputs: []ioIn{{"system", "text", "Be brief."}, {"prompt", "text", "Summarize ${count} orders"}},
			Outputs: []ioOut{{"reply", "summary"}, {"kv:*", "*"}}},
		"Activity_mail": {ID: "Activity_mail", Name: "Mail", Type: "send_mail", Attrs: map[string]string{}, Out: []string{"Event_end"},
			Inputs:  []ioIn{{"to", "text", "ops@example.com"}, {"subject", "text", "Orders"}, {"body", "data", "summary"}},
			Outputs: []ioOut{{"status", "mailStatus"}}},
		"Activity_transform": {ID: "Activity_transform", Name: "Upper", Type: "transform", Attrs: map[string]string{"kind": "transform",
			"op": "upper"}, Out: []string{"Event_end"}, Inputs: []ioIn{{"value", "data", "count"}}, Outputs: []ioOut{{"result", "loud"}}},
		"Event_end": {ID: "Event_end", Type: "stop", Attrs: map[string]string{}},
	})
}

func compareNodes(t *testing.T, what string, g *Graph, want map[string]*Node) {
	t.Helper()
	if len(g.Nodes) != len(want) {
		t.Errorf("%s: %d nodes, want %d", what, len(g.Nodes), len(want))
	}
	for id, w := range want {
		if got := g.Nodes[id]; !reflect.DeepEqual(got, w) {
			t.Errorf("%s: node %s =\n%+v\nwant\n%+v", what, id, got, w)
		}
	}
}
