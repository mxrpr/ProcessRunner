package main

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func forEachTask(id, process, attrs string, io ...string) string {
	return withIO("serviceTask", id, fmt.Sprintf(`r:kind="foreach" r:process="%s" %s`, process, attrs), io...)
}

// doubler is a callee that sets y = 2 * x and echo = k.
func doubler(t *testing.T, s *Store) string {
	return saveProcess(t, s, doc(start, withIO("serviceTask", "d", `r:kind="set"`,
		in("y", "calc", "${x} * 2"), in("echo", "text", "${k}")), stop, flow("start", "d"), flow("d", "stop")))
}

func TestSplitItems(t *testing.T) {
	for name, c := range map[string]struct {
		s, sep string
		want   []string
	}{
		"json":            {` [1, "a b", {"k": 1}, null, 2.50] `, "", []string{"1", "a b", `{"k":1}`, "null", "2.50"}},
		"json auto":       {`["x"]`, "auto", []string{"x"}},
		"comma":           {" 1, 2 ,,3 ", "", []string{"1", "2", "3"}},
		"newline":         {"a,b\r\n c \n\n", "", []string{"a,b", "c"}},
		"not json":        {"[1, 2", "", []string{"[1", "2"}},
		"json object":     {`{"a": 1}`, "", []string{`{"a": 1}`}},
		"empty":           {"  ", "", nil},
		"empty json":      {"[]", "", nil},
		"custom":          {"a; b;c,d", ";", []string{"a", "b", "c,d"}},
		"custom not json": {`["a";"b"]`, ";", []string{`["a"`, `"b"]`}},
	} {
		got, err := splitItems(c.s, c.sep, 10)
		if err != nil || !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: splitItems(%q, %q) = %q, %v; want %q", name, c.s, c.sep, got, err, c.want)
		}
	}
	if _, err := splitItems("1,2,3", "", 3); err != nil {
		t.Errorf("3 of max 3: %v", err)
	}
	for _, s := range []string{"1,2,3,4", "[1,2,3,4]"} {
		if _, err := splitItems(s, "", 3); err == nil || !strings.Contains(err.Error(), "4 items, more than maxItems 3") {
			t.Errorf("%s: err = %v", s, err)
		}
	}
}

func TestForEachRun(t *testing.T) {
	s := newStore(t, map[string]string{"list": "1,2,3"})
	d := doubler(t, s)
	run, data := mustRun(t, s, doc(start,
		forEachTask("fe", d, `r:itemKey="x"`, in("items", "data", "list"), in("k", "text", "K"),
			out("collect:y", "ys"), out("collect:nope", "ns"), out("count", "n"), out("y", "last")),
		stop, flow("start", "fe"), flow("fe", "stop")))
	if run.Status != "ok" {
		t.Fatalf("run = %+v", run)
	}
	want := map[string]string{"list": "1,2,3", "ys": `["2","4","6"]`, "ns": "[null,null,null]", "n": "3", "last": "6"}
	if !reflect.DeepEqual(data, want) {
		t.Errorf("caller data = %v, want %v", data, want)
	}
	if got := stepTypes(run); got != "start,fe,fe/0/start,fe/0/d,fe/0/stop,fe/1/start,fe/1/d,fe/1/stop,fe/2/start,fe/2/d,fe/2/stop,stop" {
		t.Errorf("steps = %s", got)
	}
	// The extra input and the item reached every iteration; index is the default index key.
	dData, _ := s.LoadData(d)
	if !reflect.DeepEqual(dData, map[string]string{"k": "K", "x": "3", "index": "2", "y": "6", "echo": "K"}) {
		t.Errorf("callee data = %v", dData)
	}
	st := run.Steps[1]
	if st.Type != "for_each" || !reflect.DeepEqual(st.Inputs, map[string]string{"items": "1,2,3", "k": "K"}) ||
		!reflect.DeepEqual(st.Outputs, map[string]string{"ys": `["2","4","6"]`, "ns": "[null,null,null]", "n": "3", "last": "6"}) {
		t.Errorf("for_each step = %+v", st)
	}
}

func TestForEachEmptyList(t *testing.T) {
	s := newStore(t, map[string]string{"list": " "})
	d := doubler(t, s)
	run, data := mustRun(t, s, doc(start,
		forEachTask("fe", d, "", in("items", "data", "list"), out("collect:y", "ys"), out("count", "n"), out("y", "last")),
		stop, flow("start", "fe"), flow("fe", "stop")))
	// Nothing ran, so y (which the callee does not have) is not copied and does not fail the step.
	if run.Status != "ok" || !reflect.DeepEqual(data, map[string]string{"list": " ", "ys": "[]", "n": "0"}) {
		t.Errorf("status=%s error=%s data=%v", run.Status, run.Error, data)
	}
	if got := stepTypes(run); got != "start,fe,stop" {
		t.Errorf("steps = %s", got)
	}
}

func TestForEachFailingIteration(t *testing.T) {
	s := newStore(t, nil)
	div := saveProcess(t, s, doc(start, withIO("serviceTask", "d", `r:kind="set"`, in("y", "calc", "6 / (${item} - 2)")),
		stop, flow("start", "d"), flow("d", "stop")))
	run, data := mustRun(t, s, doc(start,
		forEachTask("fe", div, "", in("items", "text", "[1,2,3]"), out("collect:y", "ys"), out("count", "n")),
		stop, flow("start", "fe"), flow("fe", "stop")))
	if run.Status != "failed" || !strings.Contains(run.Error, `for_each "fe": item 1: set_data "d": y: division by zero`) {
		t.Errorf("run = %+v", run)
	}
	if got := stepTypes(run); got != "start,fe,fe/0/start,fe/0/d,fe/0/stop,fe/1/start,fe/1/d" {
		t.Errorf("steps = %s", got)
	}
	if len(data) != 0 {
		t.Errorf("caller data = %v, want nothing written", data)
	}
}

func TestForEachLimits(t *testing.T) {
	s := newStore(t, nil)
	// A for_each calling itself with one item nests until the depth cap.
	self := saveProcess(t, s, doc(start, stop, flow("start", "stop")))
	if _, err := s.UpdateProcess(Process{ID: self, Name: "self", XML: doc(start,
		forEachTask("fe", self, "", in("items", "text", "a")), stop, flow("start", "fe"), flow("fe", "stop"))}, ""); err != nil {
		t.Fatal(err)
	}
	p, _ := s.GetProcess(self)
	run, _ := mustRun(t, s, p.XML)
	if run.Status != "failed" || !strings.Contains(run.Error, "nested deeper than 10") || len(run.Steps) != 22 {
		t.Errorf("depth: status=%s steps=%d error=%s", run.Status, len(run.Steps), run.Error)
	}
	if got := run.Steps[21].NodeID; got != strings.Repeat("fe/0/", 10)+"fe" {
		t.Errorf("depth: last step = %s", got)
	}
	// 600 iterations of a 2-step callee pass the shared step budget.
	empty := saveProcess(t, s, doc(start, stop, flow("start", "stop")))
	run, _ = mustRun(t, s, doc(start, forEachTask("fe", empty, `r:maxItems="1000"`,
		in("items", "text", strings.Repeat("x,", 600))), stop, flow("start", "fe"), flow("fe", "stop")))
	if run.Status != "failed" || len(run.Steps) != 1000 || !strings.Contains(run.Error, "1000 steps") {
		t.Errorf("steps: status=%s steps=%d error=%s", run.Status, len(run.Steps), run.Error)
	}
	if got := run.Steps[999].NodeID; got != "fe/498/stop" {
		t.Errorf("steps: last step = %s", got)
	}
}

func TestForEachSaveErrors(t *testing.T) {
	task := func(attrs string, io ...string) string {
		return doc(start, withIO("serviceTask", "t", `r:kind="foreach" `+attrs, io...), stop, flow("start", "t"), flow("t", "stop"))
	}
	items := in("items", "text", "a")
	for name, c := range map[string]struct{ xml, want string }{
		"no process":    {task("", items), "process must be a process id"},
		"no items":      {task(`r:process="p"`), "input items is not set"},
		"bad item key":  {task(`r:process="p" r:itemKey="a b"`, items), `itemKey "a b" must be`},
		"same keys":     {task(`r:process="p" r:indexKey="item"`, items), "itemKey and indexKey must differ"},
		"max items 0":   {task(`r:process="p" r:maxItems="0"`, items), "maxItems must be a whole number from 1 to 1000"},
		"max items big": {task(`r:process="p" r:maxItems="1001"`, items), "maxItems must be a whole number from 1 to 1000"},
		"bad output":    {task(`r:process="p"`, items, out("collect:a b", "x")), `has no output "collect:a b"`},
	} {
		if _, err := parseBPMN(c.xml); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want %q", name, err, c.want)
		}
	}
	if _, err := parseBPMN(task(`r:process="p" r:maxItems="1000" r:itemKey="x"`, items, out("collect:y", "ys"), out("y", "y"))); err != nil {
		t.Errorf("valid: %v", err)
	}
}

func TestAPIForEachScriptCallee(t *testing.T) {
	e := newAPI(t)
	root, ed := e.login("root"), e.login("ed")
	feXML := func(target string) string {
		return doc(start, forEachTask("fe", target, "", in("items", "text", "1,2")), stop, flow("start", "fe"), flow("fe", "stop"))
	}
	code, body := e.do(ed, "POST", "/api/processes", processBody(t, "unknown callee", feXML("nope")))
	if code != 400 || !strings.Contains(body, "called process nope does not exist") {
		t.Errorf("unknown callee: %d %s", code, body)
	}
	ids := map[string]string{}
	for name, c := range map[string]struct{ who, xml string }{"bash": {root, bashXML}, "plain": {ed, plainXML}} {
		code, body := e.do(c.who, "POST", "/api/processes", processBody(t, name, c.xml))
		expect(t, "create "+name, code, 201, body)
		ids[name] = strings.Split(strings.Split(body, `"id":"`)[1], `"`)[0]
	}
	for name, callee := range ids {
		code, body := e.do(ed, "POST", "/api/processes", processBody(t, "fe "+name, feXML(callee)))
		expect(t, "editor saves for_each to "+name, code, 201, body)
		ids["fe "+name] = strings.Split(strings.Split(body, `"id":"`)[1], `"`)[0]
	}
	code, body = e.do(ed, "POST", "/api/processes/"+ids["fe bash"]+"/run", "")
	expect(t, "editor runs for_each to bash", code, 403, body)
	code, body = e.do(ed, "POST", "/api/processes/"+ids["fe plain"]+"/run", "")
	if code != 200 || !strings.Contains(body, `"status":"ok"`) {
		t.Errorf("editor runs for_each to plain: %d %s", code, body)
	}
	code, body = e.do(root, "POST", "/api/processes/"+ids["fe bash"]+"/run", "")
	if code != 200 || !strings.Contains(body, `"status":"ok"`) || !strings.Contains(body, `"nodeId":"fe/1/b"`) {
		t.Errorf("admin runs for_each to bash: %d %s", code, body)
	}
}
