package main

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

// sw is a switch gateway with id sw and default flow def ("" for none).
func sw(def string) string {
	return fmt.Sprintf(`<bpmn:exclusiveGateway id="sw" r:kind="switch" default="%s"/>`, def)
}

// branch is flow id from the switch to to, with condition and order attributes when set.
func branch(id, to, cond, order string) string {
	attrs := ""
	if cond != "" {
		attrs += fmt.Sprintf(` r:condition="%s"`, cond)
	}
	if order != "" {
		attrs += fmt.Sprintf(` r:order="%s"`, order)
	}
	return fmt.Sprintf(`<bpmn:sequenceFlow id="%s" name="n-%s" sourceRef="sw" targetRef="%s"%s/>`, id, id, to, attrs)
}

// setHit is a set_data step that writes hit=<id>.
func setHit(id string) string {
	return withIO("serviceTask", id, `r:kind="set"`, in("hit", "text", id))
}

// switchDoc is start -> sw -> a | b | c (each setting hit) -> stop, with the given branches.
func switchDoc(def string, branches ...string) string {
	body := []string{start, sw(def), setHit("a"), setHit("b"), setHit("c"), stop, flow("start", "sw"),
		flow("a", "stop"), flow("b", "stop"), flow("c", "stop")}
	return doc(append(body, branches...)...)
}

func TestSwitchRun(t *testing.T) {
	// Document order a, b, c; order puts b (1) before a (2); c is the default.
	xml := switchDoc("fc", branch("fa", "a", "${n} &gt; 1", "2"), branch("fb", "b", "${n} &gt; 5", "1"), branch("fc", "c", "", ""))
	for n, want := range map[string]string{"9": "b", "3": "a", "0": "c"} {
		run, data := mustRun(t, newStore(t, map[string]string{"n": n}), xml)
		if run.Status != "ok" || data["hit"] != want {
			t.Errorf("n=%s: status=%s error=%s hit=%q, want %s", n, run.Status, run.Error, data["hit"], want)
		}
	}
	// n=3: fb is evaluated first (false), then fa (true); evaluation stops there.
	run, _ := mustRun(t, newStore(t, map[string]string{"n": "3"}), xml)
	st := run.Steps[1]
	if st.Type != "switch" ||
		!reflect.DeepEqual(st.Inputs, map[string]string{"condition:fb": "${n} > 5", "condition:fa": "${n} > 1"}) ||
		!reflect.DeepEqual(st.Outputs, map[string]string{"result:fb": "false", "result:fa": "true", "taken": "fa", "takenName": "n-fa"}) {
		t.Errorf("switch step = %+v", st)
	}
	// The default is taken after every condition was false.
	run, _ = mustRun(t, newStore(t, map[string]string{"n": "0"}), xml)
	if got := run.Steps[1].Outputs; got["taken"] != "fc" || got["result:fa"] != "false" || got["result:fb"] != "false" {
		t.Errorf("default: outputs = %v", got)
	}
}

func TestSwitchOrderTiesKeepDocumentOrder(t *testing.T) {
	// Both true: equal order (unset is 0, like "0") keeps document order, so the first flow wins.
	for name, c := range map[string]struct{ xml, want string }{
		"a first": {switchDoc("fc", branch("fa", "a", "1 == 1", ""), branch("fb", "b", "1 == 1", "0"), branch("fc", "c", "", "")), "a"},
		"b first": {switchDoc("fc", branch("fb", "b", "1 == 1", ""), branch("fa", "a", "1 == 1", "0"), branch("fc", "c", "", "")), "b"},
		"order":   {switchDoc("fc", branch("fa", "a", "1 == 1", "5"), branch("fb", "b", "1 == 1", "-1"), branch("fc", "c", "", "")), "b"},
	} {
		run, data := mustRun(t, newStore(t, nil), c.xml)
		if run.Status != "ok" || data["hit"] != c.want {
			t.Errorf("%s: status=%s error=%s hit=%q, want %s", name, run.Status, run.Error, data["hit"], c.want)
		}
	}
}

func TestSwitchUnknownVariableFails(t *testing.T) {
	run, _ := mustRun(t, newStore(t, nil), switchDoc("fc", branch("fa", "a", "${nope} == 1", ""),
		branch("fb", "b", "1 == 1", ""), branch("fc", "c", "", "")))
	if run.Status != "failed" || !strings.Contains(run.Error, "flow n-fa: unknown variable ${nope}") {
		t.Errorf("run = %+v", run)
	}
}

func TestSwitchSaveErrors(t *testing.T) {
	two := func(def, condA, condC string) string {
		return switchDoc(def, branch("fa", "a", condA, ""), branch("fb", "b", "3 == 3", ""), branch("fc", "c", condC, ""))
	}
	for name, c := range map[string]struct{ xml, want string }{
		"one flow": {doc(start, sw("fa"), setHit("a"), stop, flow("start", "sw"), branch("fa", "a", "", ""), flow("a", "stop")),
			"at least 2 outgoing flows, has 1"},
		"no default":           {two("", "1 == 1", "2 == 2"), "exactly one outgoing flow must be the default"},
		"default not outgoing": {two("f_start_sw", "1 == 1", "2 == 2"), "exactly one outgoing flow must be the default"},
		"missing condition":    {two("fc", "", ""), "flow n-fa needs a condition"},
		"default has condition": {two("fc", "1 == 1", "2 == 2"),
			"the default flow n-fc must not have a condition"},
		"bad condition": {two("fc", "nonsense", ""), "flow n-fa: condition \"nonsense\""},
		"bad order": {switchDoc("fc", branch("fa", "a", "1 == 1", "x"), branch("fb", "b", "1 == 1", ""), branch("fc", "c", "", "")),
			"order of flow fa must be a whole number"},
	} {
		if _, err := parseBPMN(c.xml); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want %q", name, err, c.want)
		}
	}
	if _, err := parseBPMN(two("fc", "1 == 1", "")); err != nil {
		t.Errorf("valid switch: %v", err)
	}
}
