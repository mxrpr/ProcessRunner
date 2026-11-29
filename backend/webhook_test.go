package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// hookXML is a webhook start with outputs outs -> body (one task with id t, or none) -> stop; settings are
// the process settings, such as r:webhookEnabled="true".
func hookXML(task string, outs []string, settings ...string) string {
	ws := `<bpmn:startEvent id="start"><bpmn:extensionElements><r:io>` + strings.Join(outs, "") +
		`</r:io></bpmn:extensionElements><bpmn:messageEventDefinition/></bpmn:startEvent>`
	xml := doc(ws, stop, flow("start", "stop"))
	if task != "" {
		xml = doc(ws, task, stop, flow("start", "t"), flow("t", "stop"))
	}
	return withSettings(xml, settings...)
}

const hookOn = `r:webhookEnabled="true"`

// newHook creates the webhook URL of process id as who and returns its path.
func (e *apiEnv) newHook(who, id string) string {
	e.t.Helper()
	code, body := e.do(who, "POST", "/api/processes/"+id+"/webhook", "")
	expect(e.t, "create webhook", code, 200, body)
	var out struct{ Path string }
	if err := json.Unmarshal([]byte(body), &out); err != nil || !strings.HasPrefix(out.Path, "/api/hooks/") {
		e.t.Fatalf("create webhook = %s (%v)", body, err)
	}
	return out.Path
}

// post sends a webhook request and returns the status and the run id, or the error text.
func (e *apiEnv) post(path, body string, header ...string) (int, string) {
	e.t.Helper()
	req, err := http.NewRequest("POST", e.srv.URL+path, strings.NewReader(body))
	if err != nil {
		e.t.Fatal(err)
	}
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	var out struct{ RunID, Error string }
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		e.t.Fatal(err)
	}
	return resp.StatusCode, out.RunID + out.Error
}

func TestParseWebhookStart(t *testing.T) {
	g, err := parseBPMN(hookXML("", []string{out("json:a.b", "x"), out("header:X-Id", "id"), out("query:q", "q"), out("body", "raw"), out("method", "")}))
	if err != nil || g.Nodes[g.Start].Type != "webhook_start" || len(g.Nodes[g.Start].Outputs) != 5 || g.Timer != nil {
		t.Fatalf("webhook start = %+v (%v)", g, err)
	}
	if g, err := parseBPMN(plainXML); err != nil || g.Nodes[g.Start].Type != "start" {
		t.Errorf("plain start = %+v (%v)", g, err)
	}
	for name, c := range map[string]struct{ xml, want string }{
		"plain start with outputs": {doc(withIO("startEvent", "start", "", out("json:a", "b")), stop, flow("start", "stop")), `has no output "json:a"`},
		"unknown output":           {hookXML("", []string{out("status", "s")}), `has no output "status"`},
		"timer and message": {doc(`<bpmn:startEvent id="start"><bpmn:timerEventDefinition><bpmn:timeCycle>1m</bpmn:timeCycle></bpmn:timerEventDefinition><bpmn:messageEventDefinition/></bpmn:startEvent>`,
			stop, flow("start", "stop")), "cannot be both"},
		"webhookEnabled": {hookXML("", nil, `r:webhookEnabled="yes"`), "webhookEnabled must be one of true, false"},
		"two flows":      {doc(strings.Replace(start, "/>", "><bpmn:messageEventDefinition/></bpmn:startEvent>", 1), stop, flow("start", "stop"), `<bpmn:sequenceFlow id="f2" sourceRef="start" targetRef="stop"/>`), "exactly 1 outgoing"},
	} {
		if _, err := parseBPMN(c.xml); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: err = %v, want %q", name, err, c.want)
		}
	}
}

// Schema step 4 on a database of step 3: the processes stay, none has a webhook.
func TestMigrateWebhooks(t *testing.T) {
	dir := t.TempDir()
	db, err := sql.Open("sqlite", filepath.Join(dir, "runner.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(strings.Join(migrations[:3], ";") + `; PRAGMA user_version = 3;
		INSERT INTO processes(id, name, xml, saved_by, current_version) VALUES('aa', 'A', '<a/>', 'ann', 1);`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	s, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	var v int
	if err := s.db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil || v != len(migrations) {
		t.Errorf("user_version = %d (%v), want %d", v, err, len(migrations))
	}
	if p, err := s.GetProcess("aa"); err != nil || p.Name != "A" {
		t.Errorf("process = %+v (%v)", p, err)
	}
	if has, err := s.HasWebhook("aa"); err != nil || has {
		t.Errorf("HasWebhook = %v (%v)", has, err)
	}
	token, err := s.SetWebhook("aa", "ann")
	if p, by, _, err2 := s.WebhookProcess(token); err != nil || err2 != nil || p.ID != "aa" || by == "" {
		t.Errorf("WebhookProcess = %+v (%v, %v)", p, err, err2)
	}
}

func TestWebhookToken(t *testing.T) {
	e := newAPI(t)
	ed, vi := e.login("ed"), e.login("vi")
	id := e.save(ed, "", hookXML("", nil, hookOn))
	other := e.save(ed, "", hookXML("", nil, hookOn))
	hasWebhook := func(id string) bool {
		t.Helper()
		code, body := e.do(vi, "GET", "/api/processes/"+id, "")
		var p struct {
			ID         string
			HasWebhook *bool
		}
		if err := json.Unmarshal([]byte(body), &p); code != 200 || err != nil || p.ID != id || p.HasWebhook == nil {
			t.Fatalf("get: %d %s", code, body)
		}
		return *p.HasWebhook
	}
	if hasWebhook(id) {
		t.Error("hasWebhook before create")
	}
	code, body := e.do(vi, "POST", "/api/processes/"+id+"/webhook", "")
	expect(t, "viewer create", code, 403, body)
	code, body = e.do("", "POST", "/api/processes/"+id+"/webhook", "")
	expect(t, "anonymous create", code, 401, body)
	code, body = e.do(ed, "POST", "/api/processes/nope/webhook", "")
	expect(t, "create for an unknown process", code, 404, body)
	code, body = e.do(ed, "DELETE", "/api/processes/"+id+"/webhook", "")
	expect(t, "delete without a webhook", code, 404, body)

	first := e.newHook(ed, id)
	otherPath := e.newHook(ed, other)
	token := strings.TrimPrefix(first, "/api/hooks/")
	if len(token) != 43 || first == otherPath { // 32 random bytes in base64url
		t.Errorf("paths = %q, %q", first, otherPath)
	}
	if !hasWebhook(id) {
		t.Error("hasWebhook after create")
	}
	// Only the hash is stored, and nothing the API returns later has the token.
	var hash, by string
	if err := e.s.db.QueryRow(`SELECT token_hash, created_by FROM webhooks WHERE process_id = ?`, id).Scan(&hash, &by); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(token))
	if hash != hex.EncodeToString(sum[:]) || by != "ed" {
		t.Errorf("stored hash = %q by %q", hash, by)
	}
	var dump string
	if err := e.s.db.QueryRow(`SELECT group_concat(process_id || token_hash || created_at || created_by) FROM webhooks`).Scan(&dump); err != nil || strings.Contains(dump, token) {
		t.Errorf("webhooks rows hold the token (%v)", err)
	}
	if _, body := e.do(vi, "GET", "/api/processes/"+id, ""); strings.Contains(body, token) {
		t.Error("GET process returns the token")
	}

	code, body = e.post(first, "")
	expect(t, "first token", code, 202, body)
	// Rotation: the old URL stops working, the new one and the other process's work.
	second := e.newHook(ed, id)
	code, body = e.post(first, "")
	expect(t, "old token after rotation", code, 404, body)
	code, body = e.post(second, "")
	expect(t, "new token", code, 202, body)
	code, body = e.post(otherPath, "")
	expect(t, "other process", code, 202, body)

	code, body = e.do(vi, "DELETE", "/api/processes/"+id+"/webhook", "")
	expect(t, "viewer delete", code, 403, body)
	code, body = e.do(ed, "DELETE", "/api/processes/"+id+"/webhook", "")
	expect(t, "delete", code, 204, body)
	code, body = e.post(second, "")
	expect(t, "token after delete", code, 404, body)
	if hasWebhook(id) || !hasWebhook(other) {
		t.Error("hasWebhook after delete")
	}
	code, body = e.post(otherPath, "")
	expect(t, "other process after delete", code, 202, body)
	if runs := e.runsOf(id); len(runs) != 2 {
		t.Errorf("runs of %s = %d, want 2", id, len(runs))
	}
	if runs := e.runsOf(other); len(runs) != 2 {
		t.Errorf("runs of %s = %d, want 2", other, len(runs))
	}
}

func TestWebhookNotFoundIsUniform(t *testing.T) {
	e := newAPI(t)
	ed := e.login("ed")
	logs := captureSystemLog(t)
	offID := e.save(ed, "", hookXML("", nil))
	off := e.newHook(ed, offID)
	off2 := e.newHook(ed, e.save(ed, "", hookXML("", nil, `r:webhookEnabled="false"`)))
	plain := e.newHook(ed, e.save(ed, "", withSettings(plainXML, hookOn)))
	timer := e.newHook(ed, e.save(ed, "", withSettings(timerXML("1m", false, ""), hookOn)))
	delID := e.save(ed, "", hookXML("", nil, hookOn))
	deleted := e.newHook(ed, delID)
	code, body := e.do(ed, "DELETE", "/api/processes/"+delID, "")
	expect(t, "delete process", code, 204, body)

	for name, path := range map[string]string{"unknown": "/api/hooks/" + strings.Repeat("A", 43), "off": off, "false": off2,
		"plain start": plain, "timer start": timer, "deleted": deleted} {
		if code, body := e.do("", "POST", path, `{"a":1}`); code != 404 || body != `{"error":"not found"}`+"\n" {
			t.Errorf("%s: %d %q", name, code, body)
		}
	}
	for _, m := range []string{"GET", "PUT", "DELETE"} {
		code, body := e.do("", m, off, "")
		expect(t, m, code, 405, body)
	}
	if n := len(e.s.active.list()); n != 0 {
		t.Errorf("active runs = %d", n)
	}
	// Failures are warnings, and no log line has a token: the request log shows a placeholder.
	e.sched.wg.Wait()
	log := logs.String()
	for _, path := range []string{off, off2, plain, timer, deleted} {
		if strings.Contains(log, strings.TrimPrefix(path, "/api/hooks/")) {
			t.Fatalf("the log has a token: %s", log)
		}
	}
	for _, want := range []string{`level=WARN msg=webhook process="" status=404`, `level=WARN msg=webhook process=` + offID + ` status=404`,
		`level=WARN msg=webhook process="" status=405`, `msg=request method=POST path=/api/hooks/[token] status=404`} {
		if !strings.Contains(log, want) {
			t.Errorf("log has no %s:\n%s", want, log)
		}
	}
	// Undelete: the process has its URL again.
	root := e.login("root")
	code, body = e.do(root, "POST", "/api/processes/"+delID+"/undelete", "")
	expect(t, "undelete", code, 204, body)
	code, body = e.post(deleted, "")
	expect(t, "after undelete", code, 202, body)
	e.sched.wg.Wait()
}

func TestWebhookOutputs(t *testing.T) {
	e := newAPI(t)
	ed, vi := e.login("ed"), e.login("vi")
	logs := captureSystemLog(t)
	outs := []string{out("body", "raw"), out("method", "m"), out("json:ticket.title", "title"), out("json:n", "n"),
		out("json:missing", "missing"), out("header:X-Client", "client"), out("header:X-None", "none"),
		out("query:src", "src"), out("query:none", "qnone"), out("query:nul", "nul")}
	id := e.save(ed, "", hookXML(withIO("serviceTask", "t", `r:kind="set"`, in("summary", "text", "${title}/${src}")), outs, hookOn))
	quiet := e.save(ed, "", hookXML("", []string{out("body", "raw")}, hookOn))
	if err := e.s.ReplaceData(id, map[string]string{"missing": "kept", "none": "kept", "qnone": "kept"}); err != nil {
		t.Fatal(err)
	}
	path := e.newHook(ed, id)
	e.newHook(ed, quiet)
	payload := `{"ticket":{"title":"Printer on fire"},"n":3}`
	code, runID := e.post(path+"?src=mail&src=x&nul=a%00b", payload, "X-Client", "curl")
	expect(t, "post", code, 202, runID)
	e.sched.wg.Wait()

	code, body := e.do(vi, "GET", "/api/runs/"+runID, "")
	var run Run
	if err := json.Unmarshal([]byte(body), &run); code != 200 || err != nil {
		t.Fatalf("run %q: %d %s", runID, code, body)
	}
	want := map[string]string{"raw": payload, "m": "POST", "title": "Printer on fire", "n": "3", "client": "curl", "src": "mail", "nul": "ab"}
	if run.Status != "ok" || run.StartedBy != "webhook:ed" || run.ProcessID != id || len(run.Steps) != 3 ||
		run.Steps[0].Type != "webhook_start" || !reflect.DeepEqual(run.Steps[0].Outputs, want) {
		t.Errorf("run = %+v", run)
	}
	want["summary"] = "Printer on fire/mail"
	for _, k := range []string{"missing", "none", "qnone"} { // an output the request does not have is not written
		want[k] = "kept"
	}
	if d, _ := e.s.LoadData(id); !reflect.DeepEqual(d, want) {
		t.Errorf("data = %v, want %v", d, want)
	}
	if d, _ := e.s.LoadData(quiet); len(d) != 0 {
		t.Errorf("data of the other process = %v", d)
	}
	if log := logs.String(); !strings.Contains(log, `level=INFO msg=webhook process=`+id+` status=202 run=`+runID) ||
		strings.Contains(log, "Printer") {
		t.Errorf("log = %s", log)
	}

	// Not JSON: body is saved, no json: output; a value is cut at maxOutput and stays valid UTF-8.
	big := strings.Repeat("x", maxOutput-1) + "é" + "tail"
	code, body = e.post(path, big)
	expect(t, "post text", code, 202, body)
	e.sched.wg.Wait()
	d, _ := e.s.LoadData(id)
	if d["raw"] != strings.Repeat("x", maxOutput-1)+"\uFFFD" || d["title"] != "Printer on fire" || d["client"] != "curl" {
		t.Errorf("after text: raw has %d bytes, title %q, client %q", len(d["raw"]), d["title"], d["client"])
	}

	// A manual run of a webhook process writes no start outputs.
	code, body = e.do(ed, "POST", "/api/processes/"+id+"/run", "")
	var manual Run
	if err := json.Unmarshal([]byte(body), &manual); code != 200 || err != nil || manual.Status != "ok" || len(manual.Steps[0].Outputs) != 0 {
		t.Errorf("manual run: %d %s", code, body)
	}
}

// The start values belong to the run's own start: a called webhook process does not get them.
func TestWebhookValuesNotInCallee(t *testing.T) {
	e := newAPI(t)
	ed := e.login("ed")
	callee := e.save(ed, "", hookXML("", []string{out("body", "raw")}))
	id := e.save(ed, "", hookXML(callTask("t", callee), []string{out("body", "raw")}, hookOn))
	code, body := e.post(e.newHook(ed, id), "hello")
	expect(t, "post", code, 202, body)
	e.sched.wg.Wait()
	if d, _ := e.s.LoadData(id); d["raw"] != "hello" {
		t.Errorf("caller data = %v", d)
	}
	if d, _ := e.s.LoadData(callee); len(d) != 0 {
		t.Errorf("callee data = %v", d)
	}
}

func TestWebhookBodyLimit(t *testing.T) {
	e := newAPI(t)
	ed := e.login("ed")
	id := e.save(ed, "", hookXML("", nil, hookOn))
	path := e.newHook(ed, id)
	code, body := e.post(path, strings.Repeat("x", 1<<20))
	expect(t, "1 MiB", code, 202, body)
	code, body = e.post(path, strings.Repeat("x", 1<<20+1))
	expect(t, "1 MiB + 1", code, 413, body)
	if runs := e.runsOf(id); len(runs) != 1 {
		t.Errorf("runs = %d, want 1", len(runs))
	}
}

func TestWebhookSignature(t *testing.T) {
	e := newAPI(t)
	ed := e.login("ed")
	putSecret(t, e.s, "gh", "It's a Secret to Everybody", "webhook")
	putSecret(t, e.s, "smtp", "It's a Secret to Everybody", "smtp.example.com:587")
	id := e.save(ed, "", hookXML("", nil, hookOn, `r:webhookSecret="gh"`))
	path := e.newHook(ed, id)
	// The example of GitHub's "Validating webhook deliveries".
	const payload, sig = "Hello, World!", "sha256=757107ea0eb2509fc211221cce984b8a37570b6d7586c22c46f4379c8b043e17"
	mac := hmac.New(sha256.New, []byte("other key"))
	mac.Write([]byte(payload))
	for name, c := range map[string]struct {
		body, sig string
		want      int
	}{
		"ok":           {payload, sig, 202},
		"missing":      {payload, "", 401},
		"no prefix":    {payload, strings.TrimPrefix(sig, "sha256="), 401},
		"other key":    {payload, "sha256=" + hex.EncodeToString(mac.Sum(nil)), 401},
		"changed body": {payload + "!", sig, 401},
	} {
		var hdr []string
		if c.sig != "" {
			hdr = []string{"X-Hub-Signature-256", c.sig}
		}
		code, body := e.post(path, c.body, hdr...)
		expect(t, name, code, c.want, body)
	}
	if runs := e.runsOf(id); len(runs) != 1 {
		t.Errorf("runs = %d, want 1", len(runs))
	}
	// Saving checks that the secret exists; a secret bound to a real host is not a webhook key, so a
	// process cannot be used to test guesses of it.
	code, body := e.do(ed, "PUT", "/api/processes/"+id, processBody(t, "p", hookXML("", nil, hookOn, `r:webhookSecret="nope"`)))
	if code != 400 || !strings.Contains(body, "secret nope does not exist") {
		t.Errorf("save with an unknown secret: %d %s", code, body)
	}
	code, body = e.do(ed, "PUT", "/api/processes/"+id, processBody(t, "p", hookXML("", nil, hookOn, `r:webhookSecret="smtp"`)))
	if code != 400 || !strings.Contains(body, "webhookSecret: secret smtp must be bound to the host webhook") {
		t.Errorf("save with the secret of another host: %d %s", code, body)
	}
	// Bound to another host after the save, then deleted: both fail closed.
	e.save(ed, id, hookXML("", nil, hookOn, `r:webhookSecret="gh"`))
	putSecret(t, e.s, "gh", "It's a Secret to Everybody", "smtp.example:25")
	code, body = e.post(path, payload, "X-Hub-Signature-256", sig)
	expect(t, "secret of another host", code, 401, body)
	if err := e.s.DeleteSecret("gh"); err != nil {
		t.Fatal(err)
	}
	code, body = e.post(path, payload, "X-Hub-Signature-256", sig)
	expect(t, "deleted secret", code, 401, body)
	if runs := e.runsOf(id); len(runs) != 1 {
		t.Errorf("runs = %d, want 1", len(runs))
	}
}

func TestWebhookUsesSavedByRole(t *testing.T) {
	e := newAPI(t)
	root, ed := e.login("root"), e.login("ed")
	logs := captureSystemLog(t)
	// The payload reaches a script only as an env var, so it cannot add shell commands.
	const inject = `"; echo pwned=1; $(echo pwned=2) #`
	echo := script("t", `echo got=$RUNNER_RAW`, "")
	rootScript := e.save(root, "", hookXML(echo, []string{out("body", "raw")}, hookOn))
	rootPath := e.newHook(root, rootScript)
	code, body := e.do(ed, "POST", "/api/processes/"+rootScript+"/webhook", "")
	expect(t, "editor creates the URL of a script process", code, 403, body)
	code, body = e.post(rootPath, inject)
	expect(t, "admin's script process", code, 202, body)
	runs := e.runsOf(rootScript)
	if len(runs) != 1 || runs[0].Status != "ok" || runs[0].StartedBy != "webhook:root" {
		t.Fatalf("admin's script process: %+v", runs)
	}
	if d, _ := e.s.LoadData(rootScript); d["got"] != inject || d["pwned"] != "" {
		t.Errorf("data = %v", d)
	}

	// An editor may save a call to a script process, but not get its URL; an admin's URL for it does not
	// run as the editor.
	bash := e.save(root, "", bashXML)
	edScript := e.save(ed, "", hookXML(callTask("t", bash), nil, hookOn))
	code, body = e.do(ed, "POST", "/api/processes/"+edScript+"/webhook", "")
	expect(t, "editor creates the URL of a process that calls a script", code, 403, body)
	edPath := e.newHook(root, edScript)
	code, body = e.post(edPath, "")
	expect(t, "editor's script process", code, 403, body)
	if strings.Contains(body, "ed") && strings.Contains(body, "run_bash_ps") {
		t.Errorf("403 body tells the reason: %s", body)
	}

	code, body = e.do(root, "POST", "/api/users", `{"username":"temp","password":"password-temp","role":"admin"}`)
	expect(t, "create temp", code, 201, body)
	gone := e.save(e.login("temp"), "", hookXML("", nil, hookOn))
	gonePath := e.newHook(root, gone)
	byTemp := e.save(root, "", hookXML("", nil, hookOn))
	tempPath := e.newHook(e.login("temp"), byTemp)
	code, body = e.post(tempPath, "")
	expect(t, "temp's URL", code, 202, body)
	code, body = e.do(root, "DELETE", "/api/users/temp", "")
	expect(t, "delete temp", code, 204, body)
	code, body = e.post(gonePath, "")
	expect(t, "deleted user's process", code, 403, body)
	// A new account with the old name gets neither the old one's process nor its URL, only its own.
	code, body = e.do(root, "POST", "/api/users", `{"username":"temp","password":"password-temp","role":"admin"}`)
	expect(t, "create temp again", code, 201, body)
	code, body = e.post(gonePath, "")
	expect(t, "process saved by the old temp", code, 403, body)
	code, body = e.post(tempPath, "")
	expect(t, "URL created by the old temp", code, 403, body)
	if want := `process=` + byTemp + ` status=403 createdBy=temp reason="the user does not exist"`; !strings.Contains(logs.String(), want) {
		t.Errorf("log has no %s", want)
	}
	code, body = e.post(e.newHook(e.login("temp"), byTemp), "")
	expect(t, "URL created by the new temp", code, 202, body)
	if len(e.runsOf(edScript)) != 0 || len(e.runsOf(gone)) != 0 || len(e.runsOf(byTemp)) != 2 {
		t.Error("a skipped webhook run was recorded")
	}
	for _, want := range []string{
		`msg=webhook process=` + edScript + ` status=403 savedBy=ed reason="the process reaches a run_bash_ps step and the user is not an admin"`,
		`msg=webhook process=` + gone + ` status=403 savedBy=temp reason="the user does not exist"`,
	} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("log has no %s", want)
		}
	}
	// An editor's URL stops working when an admin adds a script step to the process.
	plain := e.save(ed, "", hookXML("", nil, hookOn))
	plainPath := e.newHook(ed, plain)
	code, body = e.post(plainPath, "")
	expect(t, "editor's URL before the script", code, 202, body)
	e.save(root, plain, hookXML(echo, nil, hookOn))
	code, body = e.post(plainPath, "")
	expect(t, "editor's URL after an admin added a script", code, 403, body)
	if runs := e.runsOf(plain); len(runs) != 1 {
		t.Errorf("runs after the script was added: %+v", runs)
	}
	if want := `status=403 createdBy=ed reason="the process reaches a run_bash_ps step and the user is not an admin"`; !strings.Contains(logs.String(), want) {
		t.Errorf("log has no %s", want)
	}
	// The role is read at each call: after an admin re-saves it, the process runs.
	e.save(root, edScript, hookXML(callTask("t", bash), nil, hookOn))
	code, body = e.post(edPath, "")
	expect(t, "after re-save", code, 202, body)
	if runs := e.runsOf(edScript); len(runs) != 1 || runs[0].Status != "ok" || runs[0].StartedBy != "webhook:root" {
		t.Errorf("after re-save: %+v", runs)
	}
}

func TestWebhookRunLimit(t *testing.T) {
	e := newAPI(t)
	root := e.login("root")
	// The script waits until the test creates the file at $RUNNER_GO.
	wait := script("t", `while [ ! -e &quot;$RUNNER_GO&quot; ]; do sleep 0.05; done`, "")
	goFile := filepath.Join(t.TempDir(), "go")
	var paths []string
	for range 2 {
		id := e.save(root, "", hookXML(wait, nil, hookOn))
		if err := e.s.ReplaceData(id, map[string]string{"go": goFile}); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, e.newHook(root, id))
	}
	ids := map[string]bool{}
	for i := range 4 {
		code, id := e.post(paths[0], "")
		expect(t, fmt.Sprint("run ", i+1), code, 202, id)
		ids[id] = true
	}
	if len(ids) != 4 {
		t.Errorf("run ids = %v", ids)
	}
	code, body := e.post(paths[0], "")
	expect(t, "run 5", code, 429, body)
	// The limit is per process.
	code, body = e.post(paths[1], "")
	expect(t, "other process", code, 202, body)
	if err := os.WriteFile(goFile, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	e.sched.wg.Wait()
	code, body = e.post(paths[0], "")
	expect(t, "after the runs ended", code, 202, body)
	e.sched.wg.Wait()
	runs, err := e.s.ListRuns("")
	if err != nil || len(runs) != 6 {
		t.Fatalf("runs = %d (%v), want 6", len(runs), err)
	}
	for _, r := range runs {
		if r.Status != "ok" {
			t.Errorf("run %s: %s %s", r.ID, r.Status, r.Error)
		}
	}
}

// P-M4: maxBackgroundRuns caps the timer and webhook runs of all processes together: beyond it a webhook
// gets 429 and a timer firing is skipped; once runs end, both start again.
func TestBackgroundRunLimit(t *testing.T) {
	old := maxBackgroundRuns
	maxBackgroundRuns = 2
	t.Cleanup(func() { maxBackgroundRuns = old })
	logs := captureSystemLog(t)
	e := newAPI(t)
	root := e.login("root")
	wait := script("t", `while [ ! -e &quot;$RUNNER_GO&quot; ]; do sleep 0.05; done`, "")
	goFile := filepath.Join(t.TempDir(), "go")
	var paths []string
	for range 3 {
		id := e.save(root, "", hookXML(wait, nil, hookOn))
		if err := e.s.ReplaceData(id, map[string]string{"go": goFile}); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, e.newHook(root, id))
	}
	timed := e.save(root, "", timerXML("1m", true, beatTask))
	if err := e.s.ReplaceData(timed, map[string]string{"beats": "0"}); err != nil {
		t.Fatal(err)
	}
	for i, p := range paths[:2] {
		code, body := e.post(p, "")
		expect(t, fmt.Sprint("process ", i+1), code, 202, body)
	}
	code, body := e.post(paths[2], "")
	expect(t, "third process", code, 429, body)
	if !strings.Contains(body, "too many timer and webhook runs are in progress") {
		t.Errorf("429 body = %s", body)
	}
	t0 := time.Now()
	e.sched.tick(context.Background(), t0)
	e.sched.tick(context.Background(), t0.Add(time.Minute))
	if !strings.Contains(logs.String(), `level=WARN msg="scheduled run skipped: too many timer and webhook runs are in progress" process=`+timed+` limit=2`) {
		t.Errorf("log = %s", logs)
	}
	if err := os.WriteFile(goFile, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	e.sched.wg.Wait()
	code, body = e.post(paths[2], "")
	expect(t, "third process after the runs ended", code, 202, body)
	e.sched.tick(context.Background(), t0.Add(2*time.Minute))
	if runs := e.runsOf(timed); len(runs) != 1 || runs[0].Status != "ok" {
		t.Errorf("timer runs = %+v, want 1 ok", runs)
	}
	if e.sched.bg != 0 {
		t.Errorf("background runs counted after all ended: %d", e.sched.bg)
	}
}

func TestWebhookDuringShutdown(t *testing.T) {
	e := newAPI(t)
	ed := e.login("ed")
	id := e.save(ed, "", hookXML("", nil, hookOn))
	path := e.newHook(ed, id)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	e.sched.run(ctx) // returns at once: the server is stopping
	code, body := e.post(path, "")
	expect(t, "post after the scheduler stopped", code, 503, body)
	if runs := e.runsOf(id); len(runs) != 0 {
		t.Errorf("runs = %d, want 0", len(runs))
	}
}
