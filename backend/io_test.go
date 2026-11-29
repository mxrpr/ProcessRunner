package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"reflect"
	"strings"
	"testing"
)

// withIO is element tag with id, attributes and a runner:io holding the given in/out elements.
func withIO(tag, id, attrs string, io ...string) string {
	return fmt.Sprintf(`<bpmn:%s id="%s" %s><bpmn:extensionElements><r:io>%s</r:io></bpmn:extensionElements></bpmn:%s>`,
		tag, id, attrs, strings.Join(io, ""), tag)
}

func in(name, source, value string) string {
	return fmt.Sprintf(`<r:in name="%s" source="%s" value="%s"/>`, name, source, value)
}

func out(name, key string) string {
	return fmt.Sprintf(`<r:out name="%s" key="%s"/>`, name, key)
}

// oneStep is a process start -> task (id t) -> stop.
func oneStep(task string) string {
	return doc(start, task, stop, flow("start", "t"), flow("t", "stop"))
}

func TestParseIO(t *testing.T) {
	// A foreign extension element is ignored; the new form wins over the old attributes.
	task := strings.Replace(withIO("sendTask", "t", `r:to="old@x.y" r:subject="old"`,
		in("to", "data", "recipient"), in("subject", "text", "Report: ${status}"),
		out("status", "mail_status")), "<r:io>", `<o:other xmlns:o="urn:o"><r:in name="x"/></o:other><r:io>`, 1)
	g, err := parseBPMN(oneStep(task))
	if err != nil {
		t.Fatal(err)
	}
	n := g.Nodes["t"]
	wantIn := []ioIn{{"to", "data", "recipient"}, {"subject", "text", "Report: ${status}"}}
	if !reflect.DeepEqual(n.Inputs, wantIn) || !reflect.DeepEqual(n.Outputs, []ioOut{{"status", "mail_status"}}) {
		t.Errorf("inputs=%v outputs=%v", n.Inputs, n.Outputs)
	}

	// An empty runner:io is the new form with nothing mapped: no old status output.
	g, err = parseBPMN(oneStep(withIO("sendTask", "t", `r:to="a@b.c"`)))
	if err != nil || len(g.Nodes["t"].Inputs) != 0 || len(g.Nodes["t"].Outputs) != 0 {
		t.Errorf("empty io: err=%v node=%+v", err, g.Nodes["t"])
	}

	// io in another namespace is not ours: the old attributes are converted.
	x := strings.Replace(oneStep(`<bpmn:sendTask id="t" r:to="a@b.c"><bpmn:extensionElements><o:io><o:in name="to" source="data" value="k"/></o:io></bpmn:extensionElements></bpmn:sendTask>`),
		`id="d"`, `id="d" xmlns:o="urn:other"`, 1)
	if g, err = parseBPMN(x); err != nil || !reflect.DeepEqual(g.Nodes["t"].Inputs, []ioIn{{"to", "text", "a@b.c"}}) {
		t.Errorf("foreign io: err=%v inputs=%v", err, g.Nodes["t"].Inputs)
	}
}

func TestLegacyIO(t *testing.T) {
	ifXML := func(task string) string { // an if or else-if needs a second flow to an else
		return doc(start, task, `<bpmn:exclusiveGateway id="e2" r:kind="else"/>`, stop,
			flow("start", "t"), flow("t", "stop"), flow("t", "e2"), flow("e2", "stop"))
	}
	cases := map[string]struct {
		xml string
		in  []ioIn
		out []ioOut
	}{
		"if": {ifXML(`<bpmn:exclusiveGateway id="t" r:kind="if" r:condition="${a} == 1"/>`),
			[]ioIn{{"condition", "text", "${a} == 1"}}, nil},
		"else-if": {ifXML(`<bpmn:exclusiveGateway id="t" r:kind="else" r:condition="${a} == 2"/>`),
			[]ioIn{{"condition", "text", "${a} == 2"}}, nil},
		"plain else": {oneStep(`<bpmn:exclusiveGateway id="t" r:kind="else"/>`), nil, nil},
		"send_mail": {oneStep(`<bpmn:sendTask id="t" r:to="a@b.c" r:subject="s ${x}" r:body="b"/>`),
			[]ioIn{{"to", "text", "a@b.c"}, {"subject", "text", "s ${x}"}, {"body", "text", "b"}},
			[]ioOut{{"status", "mail_status"}}},
		"bash with outputVar": {oneStep(script("t", "echo", `r:outputVar="o"`)), []ioIn{{"script", "text", "echo"}},
			[]ioOut{{"stdout", "o"}, {"exitCode", "o_exit"}, {"kv:*", "*"}}},
		"bash without outputVar": {oneStep(script("t", "echo", "")), []ioIn{{"script", "text", "echo"}}, []ioOut{{"kv:*", "*"}}},
		"ai": {oneStep(`<bpmn:serviceTask id="t" r:kind="ai" r:system="s" r:prompt="p" r:outputVar="o"/>`),
			[]ioIn{{"system", "text", "s"}, {"prompt", "text", "p"}}, []ioOut{{"reply", "o"}, {"kv:*", "*"}}},
		"receive_mail": {oneStep(`<bpmn:receiveTask id="t" r:from="bob" r:outputVar="m"/>`), []ioIn{{"from", "text", "bob"}},
			[]ioOut{{"from", "m_from"}, {"subject", "m_subject"}, {"body", "m_body"}, {"date", "m_date"}}},
		"call": {oneStep(callMap("t", "b", "a=b, c", "res=y, z=y")), []ioIn{{"a", "data", "b"}, {"c", "data", "c"}},
			[]ioOut{{"y", "res"}, {"y", "z"}}},
	}
	for name, c := range cases {
		g, err := parseBPMN(c.xml)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if n := g.Nodes["t"]; !reflect.DeepEqual(n.Inputs, c.in) || !reflect.DeepEqual(n.Outputs, c.out) {
			t.Errorf("%s: inputs=%v outputs=%v, want %v %v", name, n.Inputs, n.Outputs, c.in, c.out)
		}
	}
}

func TestCheckIOErrors(t *testing.T) {
	bash := func(io ...string) string {
		return withIO("scriptTask", "t", "", append([]string{in("script", "text", "echo")}, io...)...)
	}
	cases := map[string]struct{ task, want string }{
		"input twice":      {bash(in("a", "text", "1"), in("a", "text", "2")), "input a is set twice"},
		"unknown input":    {withIO("sendTask", "t", "", in("cc", "text", "x")), `has no input "cc"`},
		"bad extra name":   {bash(in("a b", "text", "1")), `input name "a b" must be`},
		"script from data": {withIO("scriptTask", "t", "", in("script", "data", "k")), "input script must be text"},
		"bad data key":     {withIO("sendTask", "t", "", in("to", "data", "a b")), `input to: data key "a b" must be`},
		"empty data key":   {withIO("sendTask", "t", "", in("to", "data", "")), `input to: data key "" must be`},
		"bad source":       {withIO("sendTask", "t", "", in("to", "file", "x")), `source must be data or text, not "file"`},
		"output twice":     {bash(out("stdout", "a"), out("stdout", "b")), "output stdout is set twice"},
		"kv:* to a key":    {bash(out("kv:*", "x")), `output kv:* can only be saved to *, not to "x"`},
		"unknown output":   {bash(out("reply", "x")), `has no output "reply"`},
		"kv on send_mail":  {withIO("sendTask", "t", "", out("kv:a", "a")), `has no output "kv:a"`},
		"bad kv name":      {bash(out("kv:a b", "x")), `has no output "kv:a b"`},
		"bad output key":   {bash(out("stdout", "a b")), `output stdout: data key "a b" must be`},
		"star key":         {bash(out("stdout", "*")), `output stdout: data key "*" must be`},
		"two outputs, key": {bash(out("stdout", "a"), out("kv:x", "a")), "data key a is the target of two outputs"},
		"call kv output":   {withIO("callActivity", "t", `r:process="b"`, out("kv:x", "a")), `has no output "kv:x"`},
		"call bad input":   {withIO("callActivity", "t", `r:process="b"`, in("a=b", "data", "x")), `input name "a=b" must be`},
		"bad return name":  {doc(start, withIO("endEvent", "stop", "", in("a b", "data", "x")), flow("start", "stop")), `input name "a b" must be`},
		"bad param name":   {doc(withIO("startEvent", "start", "", out("a b", "a")), stop, flow("start", "stop")), `has no output "a b"`},
		"empty script":     {withIO("scriptTask", "t", `r:script="old"`, in("script", "text", " ")), "script is empty"},
		"no script":        {withIO("scriptTask", "t", `r:script="old"`), "script is empty"},
		"empty prompt":     {withIO("serviceTask", "t", `r:kind="ai"`, in("prompt", "data", "")), `input prompt: data key "" must be`},
		"no prompt":        {withIO("serviceTask", "t", `r:kind="ai" r:prompt="old"`, in("system", "text", "s")), "prompt is empty"},
	}
	for name, c := range cases {
		x := c.task
		if !strings.HasPrefix(x, "<?xml") {
			x = oneStep(x)
		}
		if _, err := parseBPMN(x); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want %q", name, err, c.want)
		}
	}
	// Allowed: an unsaved output, unsaved kv:*, a call copying one callee key to two caller keys.
	for name, task := range map[string]string{
		"unsaved":  bash(out("stdout", ""), out("stderr", ""), out("kv:*", "")),
		"call dup": withIO("callActivity", "t", `r:process="b"`, out("y", "a"), out("y", "b")),
	} {
		if _, err := parseBPMN(oneStep(task)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestEngineIOInputsAndOutputs(t *testing.T) {
	s := newStore(t, map[string]string{"x": "from-data", "a": "data-a", "other": "o"})
	// a is mapped from data key x and overrides the data value a in the env; b is text with ${}.
	// The script text itself is not expanded: ${HOME} stays bash syntax.
	run, data := mustRun(t, s, oneStep(withIO("scriptTask", "t", "",
		in("script", "text", "echo $RUNNER_A/$RUNNER_B/$RUNNER_OTHER; echo k1=v1; echo k2=v2; echo h=${HOME:+set}"),
		in("a", "data", "x"), in("b", "text", "t-${other}"),
		out("stdout", "res"), out("kv:k1", "renamed"), out("kv:nope", "never"), out("exitCode", ""))))
	if run.Status != "ok" {
		t.Fatalf("run = %s", runJSON(t, run))
	}
	want := map[string]string{"x": "from-data", "a": "data-a", "other": "o",
		"res": "from-data/t-o/o\nk1=v1\nk2=v2\nh=set", "renamed": "v1"}
	if !reflect.DeepEqual(data, want) {
		t.Errorf("data = %v, want %v", data, want)
	}
	st := run.Steps[1]
	if st.Inputs["a"] != "from-data" || st.Inputs["b"] != "t-o" || !reflect.DeepEqual(st.Outputs,
		map[string]string{"res": "from-data/t-o/o\nk1=v1\nk2=v2\nh=set", "renamed": "v1"}) {
		t.Errorf("step = %+v", st)
	}

	// kv:* writes every line under its own name; an explicit output wins over a line with its key.
	_, data = mustRun(t, newStore(t, nil), oneStep(withIO("scriptTask", "t", "",
		in("script", "text", "echo k1=line; echo k2=v2; echo k3=v3"), out("kv:*", "*"), out("kv:k3", "k1"))))
	if want := map[string]string{"k1": "v3", "k2": "v2", "k3": "v3"}; !reflect.DeepEqual(data, want) {
		t.Errorf("kv:* data = %v, want %v", data, want)
	}

	// Nothing mapped: nothing written, not even the key=value lines.
	_, data = mustRun(t, newStore(t, map[string]string{"keep": "1"}), oneStep(withIO("scriptTask", "t", "",
		in("script", "text", "echo k1=v1; echo err 1>&amp;2; exit 4"), out("stdout", ""))))
	if !reflect.DeepEqual(data, map[string]string{"keep": "1"}) {
		t.Errorf("unmapped data = %v", data)
	}
	_, data = mustRun(t, newStore(t, nil), oneStep(withIO("scriptTask", "t", "",
		in("script", "text", "echo err 1>&amp;2; exit 4"), out("stderr", "e"), out("exitCode", "c"))))
	if want := map[string]string{"e": "err\n", "c": "4"}; !reflect.DeepEqual(data, want) {
		t.Errorf("stderr/exitCode data = %v, want %v", data, want)
	}
}

func TestEngineIOMissingDataKey(t *testing.T) {
	run, data := mustRun(t, newStore(t, map[string]string{"a": "1"}), oneStep(withIO("scriptTask", "t", "",
		in("script", "text", "echo ran=1"), in("a", "data", "a"), in("b", "data", "nope"), out("kv:*", "*"))))
	if run.Status != "failed" || !strings.Contains(run.Error, `run_bash_ps "t": input b: the process has no data value nope`) ||
		data["ran"] != "" {
		t.Errorf("run = %s data=%v", runJSON(t, run), data)
	}
}

func TestEngineIOSendMailInputs(t *testing.T) {
	port, got := fakeSMTP(t)
	s := newStore(t, map[string]string{"recipient": "bob@x.y", "status": "ok"})
	settings := []string{`r:smtpHost="127.0.0.1"`, `r:smtpPort="` + port + `"`, `r:smtpTLS="none"`, `r:smtpFrom="me@x.y"`}
	run, data := mustRun(t, s, withSettings(oneStep(withIO("sendTask", "t", "", in("to", "data", "recipient"),
		in("subject", "text", "Report: ${status}"), in("body", "text", "b"), out("status", "sent_as"))), settings...))
	if run.Status != "ok" || data["sent_as"] != "sent" || data["mail_status"] != "" {
		t.Fatalf("run = %s data=%v", runJSON(t, run), data)
	}
	if log := <-got; !strings.Contains(log, "RCPT TO:<bob@x.y>") || !strings.Contains(log, "Subject: Report: ok") {
		t.Errorf("transcript:\n%s", log)
	}
	if in := run.Steps[1].Inputs; in["to"] != "bob@x.y" || in["subject"] != "Report: ok" {
		t.Errorf("inputs = %v", in)
	}
}

func TestEngineIOAIOutputs(t *testing.T) {
	api := newFakeAPI(t, 200, claudeReply)
	s := newStore(t, map[string]string{"q": "Count apples"})
	putSecret(t, s, "claude", "sk-claude-123", api.URL)
	run, data := mustRun(t, s, withSettings(oneStep(withIO("serviceTask", "t", `r:kind="ai"`,
		in("prompt", "data", "q"), out("reply", "r"), out("kv:count", "n"))), `r:aiBaseURL="`+api.URL+`"`, `r:aiSecret="claude"`))
	want := map[string]string{"q": "Count apples", "r": "Hello\ncount=7\nbad key=1\nbye", "n": "7"}
	if run.Status != "ok" || !reflect.DeepEqual(data, want) {
		t.Errorf("run = %s data=%v", runJSON(t, run), data)
	}
	if msgs := fmt.Sprint(api.body["messages"]); !strings.Contains(msgs, "Count apples") {
		t.Errorf("messages = %s", msgs)
	}
}

func TestEngineIOReceiveMail(t *testing.T) {
	port, user, _ := imapServer(t)
	s := newStore(t, map[string]string{"who": "bob"})
	putSecret(t, s, "imap", "imap-pw-789", "127.0.0.1:"+port)
	appendMail(t, user, "alice@x.y", "Invoice 0", "\r\nfrom alice")
	appendMail(t, user, "bob@x.y", "Invoice 1", "\r\nfrom bob")
	run, data := mustRun(t, s, receiveXML(port, withIO("receiveTask", "r", `r:timeoutSec="5"`,
		in("from", "data", "who"), in("subject", "text", "Invoice"), out("subject", "s"), out("body", "b"))))
	want := map[string]string{"who": "bob", "s": "Invoice 1", "b": "from bob"}
	if run.Status != "ok" || !reflect.DeepEqual(data, want) {
		t.Errorf("run = %s data=%v", runJSON(t, run), data)
	}
}

func TestEngineIOCall(t *testing.T) {
	s := newStore(t, map[string]string{"n": "2"})
	b := saveProcess(t, s, oneStep(script("t", "echo y=$((RUNNER_X * 2))-$RUNNER_LABEL", "")))
	run, data := mustRun(t, s, oneStep(withIO("callActivity", "t", `r:process="`+b+`"`,
		in("x", "data", "n"), in("label", "text", "n${n}"), out("y", "res"), out("x", ""), out("nope", ""))))
	if run.Status != "ok" || !reflect.DeepEqual(data, map[string]string{"n": "2", "res": "4-n2"}) {
		t.Errorf("run = %s data=%v", runJSON(t, run), data)
	}
	if st := run.Steps[1]; !reflect.DeepEqual(st.Inputs, map[string]string{"x": "2", "label": "n2"}) ||
		!reflect.DeepEqual(st.Outputs, map[string]string{"res": "4-n2"}) {
		t.Errorf("call step = %+v", st)
	}
}

// The declared parameters of a start and return values of a stop are for the editor only: a run writes no
// parameter, a missing return value does not fail it, and a call maps its data as before.
func TestEngineDeclaredParamsRunAsBefore(t *testing.T) {
	s := newStore(t, map[string]string{"n": "2"})
	b := saveProcess(t, s, doc(withIO("startEvent", "start", "", out("x", "x"), out("unused", "unused")),
		withIO("serviceTask", "t", `r:kind="set"`, in("y", "calc", "${x} * 2")),
		withIO("endEvent", "stop", "", in("y", "data", "y"), in("never", "data", "never")),
		flow("start", "t"), flow("t", "stop")))
	run, data := mustRun(t, s, oneStep(withIO("callActivity", "t", `r:process="`+b+`"`, in("x", "data", "n"), out("y", "res"))))
	if run.Status != "ok" || !reflect.DeepEqual(data, map[string]string{"n": "2", "res": "4"}) {
		t.Errorf("run = %s data=%v", runJSON(t, run), data)
	}
	callee, err := s.LoadData(b)
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]string{"x": "2", "y": "4"}; !reflect.DeepEqual(callee, want) {
		t.Errorf("callee data = %v, want %v", callee, want)
	}
	// Run on its own: the declared parameter p is not created, and the missing return value q does not fail it.
	g, err := parseBPMN(doc(withIO("startEvent", "start", "", out("p", "p")), withIO("endEvent", "stop", "", in("q", "data", "q")),
		flow("start", "stop")))
	if err != nil {
		t.Fatal(err)
	}
	run2 := execute(context.Background(), s, g, Process{ID: "p1", Name: "p1"}, "tester", true, allAdmins)
	d, err := s.LoadData("p1")
	if err != nil {
		t.Fatal(err)
	}
	if run2.Status != "ok" || !reflect.DeepEqual(d, map[string]string{"n": "2", "res": "4"}) {
		t.Errorf("run = %s data=%v", runJSON(t, run2), d)
	}
}

func TestEngineIOSecretNotLeakedThroughInputs(t *testing.T) {
	api := newFakeAPI(t, 200, claudeReply)
	s := newStore(t, nil)
	putSecret(t, s, "claude", "sk-claude-123", api.URL)
	x := withSettings(doc(start,
		withIO("serviceTask", "a", `r:kind="ai"`, in("prompt", "text", "hi")),
		withIO("scriptTask", "b", "", in("script", "text", "echo got=$RUNNER_K"), in("k", "text", "key sk-claude-123"), out("kv:got", "got")),
		stop, flow("start", "a"), flow("a", "b"), flow("b", "stop")), `r:aiBaseURL="`+api.URL+`"`, `r:aiSecret="claude"`)
	run, data := mustRun(t, s, x)
	if run.Status != "ok" || data["got"] != "key [secret]" {
		t.Errorf("run = %s data=%v", runJSON(t, run), data)
	}
	if j := runJSON(t, run); strings.Contains(j, "sk-claude-123") {
		t.Errorf("run log holds the key: %s", j)
	}
}

func TestScriptEnvHidesKeys(t *testing.T) {
	t.Setenv("SECRET_KEY", "key-in-env")
	t.Setenv("SMTP_PASS", "pass-in-env")
	t.Setenv("KEPT_VAR", "kept")
	env := strings.Join(scriptEnv(nil, nil), "\n")
	if strings.Contains(env, "key-in-env") || strings.Contains(env, "pass-in-env") || !strings.Contains(env, "KEPT_VAR=kept") {
		t.Errorf("env = %s", env)
	}
}

func TestScriptEnvInputOverridesData(t *testing.T) {
	env := scriptEnv(map[string]string{"a-b": "data", "c": "3"}, map[string]string{"a_b": "input"})
	got := map[string]bool{}
	for _, e := range env {
		if strings.HasPrefix(e, "RUNNER_") {
			got[e] = true
		}
	}
	if want := map[string]bool{"RUNNER_A_B=input": true, "RUNNER_C=3": true}; !reflect.DeepEqual(got, want) {
		t.Errorf("env = %v, want %v", got, want)
	}
}

var update = flag.Bool("update", false, "rewrite the golden files (go test -run TestIoSpecsGolden -update)")

// ioSpecsFile is ioSpecs as JSON for the editor: runner-types.spec.ts checks RUNNER_TYPES against it.
const ioSpecsFile = "../frontend/src/app/editor/io-specs.json"

// ioSpecJSON is the part of an ioSpec that RUNNER_TYPES also has, with its names. lines has no counterpart
// there: the editor shows the headers input like any other.
type ioSpecJSON struct {
	Inputs         []string `json:"inputs"`
	Outputs        []string `json:"outputs"`
	Raw            string   `json:"raw,omitempty"`
	ExtraInputs    bool     `json:"extraInputs,omitempty"`
	ExtraOutputs   bool     `json:"extraOutputs,omitempty"`
	KV             bool     `json:"kv,omitempty"`
	OutputPrefixes []string `json:"outputPrefixes,omitempty"`
	Assign         bool     `json:"assign,omitempty"`
}

// A-M3: io-specs.json is ioSpecs as it is now, so the frontend spec that compares RUNNER_TYPES with it
// compares with the backend.
func TestIoSpecsGolden(t *testing.T) {
	m := map[string]ioSpecJSON{}
	for typ, sp := range ioSpecs {
		m[typ] = ioSpecJSON{Inputs: append([]string{}, sp.in...), Outputs: append([]string{}, sp.out...), Raw: sp.raw,
			ExtraInputs: sp.extraIn, ExtraOutputs: sp.extraOut, KV: sp.kv, OutputPrefixes: sp.outPrefixes, Assign: sp.assign}
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	b = append(b, '\n')
	if *update {
		if err := os.WriteFile(ioSpecsFile, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(ioSpecsFile)
	if err != nil {
		t.Fatalf("%v (create it with go test -run TestIoSpecsGolden -update)", err)
	}
	if !bytes.Equal(got, b) {
		t.Errorf("%s differs from ioSpecs: run go test -run TestIoSpecsGolden -update, then the frontend tests", ioSpecsFile)
	}
}
