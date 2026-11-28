package main

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// newStore returns a store with process p1 (a placeholder until mustRun sets its XML) holding data.
func newStore(t *testing.T, data map[string]string) *Store {
	t.Helper()
	s, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO processes(id, name, xml, saved_by) VALUES('p1', 'p1', '', '')`); err != nil {
		t.Fatal(err)
	}
	if err := s.ReplaceData("p1", data); err != nil {
		t.Fatal(err)
	}
	allowLocal(t, s)
	return s
}

// allowLocal puts 127.0.0.1, where the fake servers of the tests listen, on the outbound allow-list of s.
func allowLocal(t *testing.T, s *Store) {
	t.Helper()
	if _, err := s.db.Exec(`INSERT INTO settings(key, value) VALUES('outboundAllow', '127.0.0.1')`); err != nil {
		t.Fatal(err)
	}
}

// allAdmins is the adminAt of a run in which every process was saved by an admin.
func allAdmins(user, at string) bool { return true }

func script(id, body, extra string) string {
	return fmt.Sprintf(`<bpmn:scriptTask id="%s" r:script="%s" %s/>`, id, body, extra)
}

func mustRun(t *testing.T, s *Store, xml string) (*Run, map[string]string) {
	t.Helper()
	g, err := parseBPMN(xml)
	if err != nil {
		t.Fatal(err)
	}
	p := Process{ID: "p1", Name: "p1", XML: xml}
	if _, err := s.UpdateProcess(p, ""); err != nil {
		t.Fatal(err)
	}
	run := execute(context.Background(), s, g, p, "tester", true, allAdmins)
	data, err := s.LoadData("p1")
	if err != nil {
		t.Fatal(err)
	}
	return run, data
}

func stepTypes(r *Run) string {
	var ids []string
	for _, s := range r.Steps {
		ids = append(ids, s.NodeID)
	}
	return strings.Join(ids, ",")
}

func TestEngineBashIfBashStop(t *testing.T) {
	s := newStore(t, map[string]string{"danger": "$(echo pwned)", "keep": "k"})
	run, data := mustRun(t, s, doc(start,
		script("b1", "echo count=5; echo note=hi", ""),
		`<bpmn:exclusiveGateway id="if1" r:kind="if" r:condition="${count} &gt; 3"/>`,
		`<bpmn:exclusiveGateway id="else1" r:kind="else"/>`,
		// Data reaches the script only as env vars: the value must come back literally, not executed.
		script("b2", `printf %s &quot;$RUNNER_DANGER/$RUNNER_COUNT&quot;`, `r:outputVar="out"`),
		stop,
		flow("start", "b1"), flow("b1", "if1"), flow("if1", "b2"), flow("if1", "else1"),
		flow("else1", "stop"), flow("b2", "stop")))
	if run.Status != "ok" || run.Error != "" {
		t.Fatalf("run = %+v", run)
	}
	if got := stepTypes(run); got != "start,b1,if1,b2,stop" {
		t.Errorf("steps = %s", got)
	}
	want := map[string]string{"danger": "$(echo pwned)", "keep": "k", "count": "5", "note": "hi",
		"out": "$(echo pwned)/5", "out_exit": "0"}
	if !reflect.DeepEqual(data, want) {
		t.Errorf("data = %v, want %v", data, want)
	}
	if got := run.Steps[2].Outputs["result"]; got != "true" {
		t.Errorf("if result = %q", got)
	}
}

func TestEngineElseIfChain(t *testing.T) {
	xml := doc(start,
		`<bpmn:exclusiveGateway id="if1" r:kind="if" r:condition="${n} == 1"/>`,
		`<bpmn:exclusiveGateway id="elif" r:kind="else" r:condition="${n} == 2"/>`,
		`<bpmn:exclusiveGateway id="else1" r:kind="else"/>`,
		script("one", "echo branch=one", ""), script("two", "echo branch=two", ""), script("other", "echo branch=other", ""),
		stop,
		flow("start", "if1"), flow("if1", "one"), flow("if1", "elif"),
		flow("elif", "two"), flow("elif", "else1"), flow("else1", "other"),
		flow("one", "stop"), flow("two", "stop"), flow("other", "stop"))
	for n, want := range map[string]string{"1": "one", "2": "two", "3": "other"} {
		run, data := mustRun(t, newStore(t, map[string]string{"n": n}), xml)
		if run.Status != "ok" || data["branch"] != want {
			t.Errorf("n=%s: status=%s error=%s branch=%q, want %q", n, run.Status, run.Error, data["branch"], want)
		}
	}
}

func TestEngineExitCodeIsData(t *testing.T) {
	run, data := mustRun(t, newStore(t, nil), doc(start, script("b", "echo partial; exit 3", `r:outputVar="r"`), stop,
		flow("start", "b"), flow("b", "stop")))
	if run.Status != "ok" || data["r"] != "partial" || data["r_exit"] != "3" {
		t.Errorf("status=%s data=%v", run.Status, data)
	}
}

func TestEngineTimeout(t *testing.T) {
	t0 := time.Now()
	// The background sleep holds stdout open; only killing the whole process group ends it.
	run, data := mustRun(t, newStore(t, nil), doc(start,
		script("b", "echo x=1; sleep 30 &amp; sleep 30", `r:timeoutSec="1"`), `<bpmn:sendTask id="after"/>`, stop,
		flow("start", "b"), flow("b", "after"), flow("after", "stop")))
	if run.Status != "failed" || !strings.Contains(run.Error, "timed out after 1s") {
		t.Errorf("run = %+v", run)
	}
	if got := stepTypes(run); got != "start,b" {
		t.Errorf("steps = %s; the run must stop at the failing step", got)
	}
	if _, ok := data["x"]; ok {
		t.Errorf("a timed-out script must not write data: %v", data)
	}
	if d := time.Since(t0); d > 5*time.Second {
		t.Errorf("took %v", d)
	}
}

func TestEngineOutputCap(t *testing.T) {
	_, data := mustRun(t, newStore(t, nil), doc(start,
		script("b", "head -c 100000 /dev/zero | tr '\\0' a", `r:outputVar="out"`), stop,
		flow("start", "b"), flow("b", "stop")))
	if len(data["out"]) != 65536 {
		t.Errorf("len(out) = %d, want 65536", len(data["out"]))
	}
}

func TestEngineStepCap(t *testing.T) {
	// if1 is never true; else1 leads back to if1: an endless loop.
	run, _ := mustRun(t, newStore(t, nil), doc(start,
		`<bpmn:exclusiveGateway id="if1" r:kind="if" r:condition="1 == 2"/>`,
		`<bpmn:exclusiveGateway id="else1" r:kind="else"/>`, stop,
		flow("start", "if1"), flow("if1", "stop"), flow("if1", "else1"), flow("else1", "if1")))
	if run.Status != "failed" || len(run.Steps) != 1000 || !strings.Contains(run.Error, "1000 steps") {
		t.Errorf("status=%s steps=%d error=%s", run.Status, len(run.Steps), run.Error)
	}
}

func TestEngineMailErrorFailsRun(t *testing.T) {
	run, data := mustRun(t, newStore(t, nil), doc(start, `<bpmn:sendTask id="m" r:to="a@b.c" r:subject="hi ${who}"/>`,
		script("b", "echo ran=1", ""), stop, flow("start", "m"), flow("m", "b"), flow("b", "stop")))
	if run.Status != "failed" || !strings.Contains(run.Error, "unknown variable ${who}") || data["ran"] != "" {
		t.Errorf("run = %+v data=%v", run, data)
	}
}

func TestSendMailRejectsHeaderInjection(t *testing.T) {
	c := smtpConfig{host: "127.0.0.1", port: "25", from: "me@x.y"}
	if err := sendMail(context.Background(), c, "a@b.c", "hi\r\nBcc: evil@x.y", "body"); err == nil || !strings.Contains(err.Error(), "single line") {
		t.Errorf("err = %v", err)
	}
	if err := sendMail(context.Background(), c, "not an address", "hi", "body"); err == nil || !strings.Contains(err.Error(), "recipient") {
		t.Errorf("err = %v", err)
	}
}

func TestParseKV(t *testing.T) {
	got := parseKV("a=1\nb.c=x=y\r\nbad key=1\n=x\nnoeq\nc=\n")
	want := map[string]string{"a": "1", "b.c": "x=y", "c": ""}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestEnvName(t *testing.T) {
	if got := envName("my-key.x1"); got != "RUNNER_MY_KEY_X1" {
		t.Errorf("got %s", got)
	}
}

func TestMergeDataConcurrent(t *testing.T) {
	s := newStore(t, map[string]string{"base": "0"})
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := s.MergeData("p1", map[string]string{fmt.Sprint("k", i): "v"}); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	data, _ := s.LoadData("p1")
	if len(data) != 21 {
		t.Errorf("lost writes: %d keys, want 21", len(data))
	}
}

func callTask(id, process string) string {
	return fmt.Sprintf(`<bpmn:callActivity id="%s" r:process="%s"/>`, id, process)
}

func callMap(id, process, inputs, outputs string) string {
	return fmt.Sprintf(`<bpmn:callActivity id="%s" r:process="%s" r:inputs="%s" r:outputs="%s"/>`, id, process, inputs, outputs)
}

func saveProcess(t *testing.T, s *Store, xml string) string {
	t.Helper()
	p, err := s.CreateProcess("p", xml, "tester")
	if err != nil {
		t.Fatal(err)
	}
	return p.ID
}

func TestEngineCallChain(t *testing.T) {
	s := newStore(t, map[string]string{"own": "a-value"})
	c := saveProcess(t, s, doc(start, stop, flow("start", "stop")))
	b := saveProcess(t, s, doc(start, script("b1", "echo out=$RUNNER_IN-$RUNNER_OWN-$RUNNER_MINE", ""), callTask("c2", c), stop,
		flow("start", "b1"), flow("b1", "c2"), flow("c2", "stop")))
	if err := s.ReplaceData(b, map[string]string{"own": "b-value", "in": "old"}); err != nil {
		t.Fatal(err)
	}
	run, data := mustRun(t, s, doc(start, script("a1", "echo in=1", ""),
		callMap("c1", b, "in, mine=own", "back=out, mine"),
		script("a2", "echo got=$RUNNER_BACK", ""), stop,
		flow("start", "a1"), flow("a1", "c1"), flow("c1", "a2"), flow("a2", "stop")))
	if run.Status != "ok" {
		t.Fatalf("run = %+v", run)
	}
	if got := stepTypes(run); got != "start,a1,c1,c1/start,c1/b1,c1/c2,c1/c2/start,c1/c2/stop,c1/stop,a2,stop" {
		t.Errorf("steps = %s", got)
	}
	// The callee read its own "own", not the caller's; only the mapped keys crossed over.
	want := map[string]string{"own": "a-value", "in": "1", "back": "1-b-value-a-value", "mine": "a-value", "got": "1-b-value-a-value"}
	if !reflect.DeepEqual(data, want) {
		t.Errorf("caller data = %v, want %v", data, want)
	}
	bData, _ := s.LoadData(b)
	wantB := map[string]string{"own": "b-value", "in": "1", "mine": "a-value", "out": "1-b-value-a-value"}
	if !reflect.DeepEqual(bData, wantB) {
		t.Errorf("callee data = %v, want %v", bData, wantB)
	}
	st := run.Steps[2]
	if st.Type != "call_process" || !reflect.DeepEqual(st.Inputs, map[string]string{"in": "1", "mine": "a-value"}) ||
		!reflect.DeepEqual(st.Outputs, map[string]string{"back": "1-b-value-a-value", "mine": "a-value"}) {
		t.Errorf("call step = %+v", st)
	}
}

func TestEngineCallMappingMissingKey(t *testing.T) {
	s := newStore(t, map[string]string{"a": "1"})
	b := saveProcess(t, s, doc(start, script("b1", "echo out=x", ""), stop, flow("start", "b1"), flow("b1", "stop")))
	for name, c := range map[string]struct{ inputs, outputs, want, steps string }{
		"input":  {"a, x=nope", "", "input x: the calling process has no data value nope", "start,c1"},
		"output": {"", "back=out, y=nope", "output y: the called process has no data value nope", "start,c1,c1/start,c1/b1,c1/stop"},
	} {
		run, data := mustRun(t, s, doc(start, callMap("c1", b, c.inputs, c.outputs), stop, flow("start", "c1"), flow("c1", "stop")))
		if run.Status != "failed" || !strings.Contains(run.Error, `call_process "c1": `+c.want) || run.Steps[1].Error == "" {
			t.Errorf("%s: run = %+v", name, run)
		}
		if got := stepTypes(run); got != c.steps {
			t.Errorf("%s: steps = %s, want %s", name, got, c.steps)
		}
		// Nothing is copied when one key is missing.
		if !reflect.DeepEqual(data, map[string]string{"a": "1"}) {
			t.Errorf("%s: caller data = %v", name, data)
		}
	}
	if bData, _ := s.LoadData(b); bData["a"] != "" {
		t.Errorf("callee data = %v, the failed input mapping must not copy a", bData)
	}
}

func TestEngineCallFailures(t *testing.T) {
	s := newStore(t, nil)
	bad := saveProcess(t, s, doc(start, `<bpmn:sendTask id="m" r:to="a@b.c" r:subject="${who}"/>`, stop,
		flow("start", "m"), flow("m", "stop")))
	for target, want := range map[string]string{
		bad:    `call_process "c1": send_mail "m": subject: unknown variable ${who}`,
		"nope": `call_process "c1": process nope does not exist`,
	} {
		run, data := mustRun(t, s, doc(start, callTask("c1", target), script("after", "echo ran=1", ""), stop,
			flow("start", "c1"), flow("c1", "after"), flow("after", "stop")))
		if run.Status != "failed" || !strings.Contains(run.Error, want) || data["ran"] != "" {
			t.Errorf("%s: run = %+v data=%v", target, run, data)
		}
		if run.Steps[1].NodeID != "c1" || run.Steps[1].Error == "" {
			t.Errorf("%s: call step = %+v, want its error logged", target, run.Steps[1])
		}
	}
}

func TestEngineCallDepthCap(t *testing.T) {
	s := newStore(t, nil)
	id := saveProcess(t, s, doc(start, stop, flow("start", "stop")))
	if _, err := s.UpdateProcess(Process{ID: id, Name: "self", XML: doc(start, callTask("c", id), stop,
		flow("start", "c"), flow("c", "stop"))}, ""); err != nil {
		t.Fatal(err)
	}
	p, _ := s.GetProcess(id)
	run, _ := mustRun(t, s, p.XML)
	// Levels 0..10 run start and call (22 steps); the call on level 10 would be the 11th nesting.
	if run.Status != "failed" || !strings.Contains(run.Error, "nested deeper than 10") || len(run.Steps) != 22 {
		t.Errorf("status=%s steps=%d error=%s", run.Status, len(run.Steps), run.Error)
	}
	if got := run.Steps[21].NodeID; got != strings.Repeat("c/", 10)+"c" {
		t.Errorf("last step = %s", got)
	}
}

func TestEngineStepCapCountsNestedSteps(t *testing.T) {
	s := newStore(t, nil)
	loop := saveProcess(t, s, doc(start,
		`<bpmn:exclusiveGateway id="if1" r:kind="if" r:condition="1 == 2"/>`,
		`<bpmn:exclusiveGateway id="else1" r:kind="else"/>`, stop,
		flow("start", "if1"), flow("if1", "stop"), flow("if1", "else1"), flow("else1", "if1")))
	run, _ := mustRun(t, s, doc(start, callTask("c1", loop), stop, flow("start", "c1"), flow("c1", "stop")))
	if run.Status != "failed" || len(run.Steps) != 1000 || !strings.Contains(run.Error, "1000 steps") {
		t.Errorf("status=%s steps=%d error=%s", run.Status, len(run.Steps), run.Error)
	}
	if got := run.Steps[999].NodeID; !strings.HasPrefix(got, "c1/") {
		t.Errorf("last step = %s, want a nested step", got)
	}
}

func TestEngineRefusesCalledScriptWithoutAdmin(t *testing.T) {
	s := newStore(t, nil)
	b := saveProcess(t, s, doc(start, script("b1", "echo x=1", ""), stop, flow("start", "b1"), flow("b1", "stop")))
	g, err := parseBPMN(doc(start, callTask("c1", b), stop, flow("start", "c1"), flow("c1", "stop")))
	if err != nil {
		t.Fatal(err)
	}
	run := execute(context.Background(), s, g, Process{ID: "p1"}, "ed", false, allAdmins)
	data, _ := s.LoadData(b)
	if run.Status != "failed" || !strings.Contains(run.Error, "only admins") || data["x"] != "" {
		t.Errorf("run = %+v data=%v", run, data)
	}
}
