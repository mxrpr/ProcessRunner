package main

import (
	"encoding/json"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

type apiEnv struct {
	t     *testing.T
	srv   *httptest.Server
	s     *Store
	sched *scheduler // not started: tests call tick
	a     *Auth
}

func newAPI(t *testing.T) *apiEnv {
	s, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	a, err := NewAuth(s) // creates and prints the bootstrap admin
	if err != nil {
		t.Fatal(err)
	}
	for _, u := range [][2]string{{"root", "admin"}, {"ed", "editor"}, {"vi", "viewer"}} {
		if err := a.AddUser(u[0], "password-"+u[0], u[1]); err != nil {
			t.Fatal(err)
		}
	}
	static := t.TempDir()
	if err := os.WriteFile(filepath.Join(static, "index.html"), []byte("<app-root>"), 0o600); err != nil {
		t.Fatal(err)
	}
	sched := newScheduler(s, a)
	srv := httptest.NewServer(routes(s, a, sched, static))
	t.Cleanup(srv.Close)
	return &apiEnv{t, srv, s, sched, a}
}

// do sends a request with the session cookie (if any), a body as JSON and the header name, value pairs,
// and returns status and body.
func (e *apiEnv) do(cookie, method, path, body string, header ...string) (int, string) {
	e.t.Helper()
	req, err := http.NewRequest(method, e.srv.URL+path, strings.NewReader(body))
	if err != nil {
		e.t.Fatal(err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	if cookie != "" {
		req.AddCookie(&http.Cookie{Name: sessionCookie, Value: cookie})
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func (e *apiEnv) login(user string) string {
	e.t.Helper()
	resp, err := http.Post(e.srv.URL+"/api/login", "application/json",
		strings.NewReader(`{"username":"`+user+`","password":"password-`+user+`"}`))
	if err != nil {
		e.t.Fatal(err)
	}
	resp.Body.Close()
	for _, c := range resp.Cookies() {
		if c.Name == sessionCookie && c.HttpOnly && c.SameSite == http.SameSiteStrictMode {
			return c.Value
		}
	}
	e.t.Fatalf("login %s: status %d, no session cookie", user, resp.StatusCode)
	return ""
}

func processBody(t *testing.T, name, xml string) string {
	b, err := json.Marshal(map[string]string{"name": name, "xml": xml})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

var (
	bashXML  = doc(start, script("b", "echo hello=world", ""), stop, flow("start", "b"), flow("b", "stop"))
	plainXML = doc(start, stop, flow("start", "stop"))
)

func expect(t *testing.T, what string, got, want int, body string) {
	t.Helper()
	if got != want {
		t.Errorf("%s: status %d, want %d (body %s)", what, got, want, body)
	}
}

// The finding S-M2: a page on another port of the same host (same-site, so the SameSite=Strict cookie is
// sent) must not change anything, neither with a form (text/plain) nor with fetch.
func TestAPIRejectsCrossOriginAndNonJSON(t *testing.T) {
	e := newAPI(t)
	root := e.login("root")
	evil := `{"username":"evil","password":"password-evil","role":"admin"}`
	const other = "http://127.0.0.1:1" // the same host as the test server, another port

	code, body := e.do(root, "POST", "/api/users", evil, "Content-Type", "text/plain")
	expect(t, "form post", code, 415, body)
	code, body = e.do(root, "POST", "/api/users", evil, "Content-Type", "application/x-www-form-urlencoded")
	expect(t, "urlencoded form post", code, 415, body)
	code, body = e.do(root, "POST", "/api/users", evil, "Sec-Fetch-Site", "cross-site")
	expect(t, "cross-site fetch", code, 403, body)
	code, body = e.do(root, "POST", "/api/users", evil, "Sec-Fetch-Site", "same-site", "Origin", other)
	expect(t, "same-site fetch from another port", code, 403, body)
	code, body = e.do(root, "POST", "/api/users", evil, "Origin", other) // a browser without Sec-Fetch-Site
	expect(t, "old browser from another port", code, 403, body)
	if body != `{"error":"cross-origin request refused"}`+"\n" {
		t.Errorf("refusal body = %s", body)
	}
	for _, u := range e.a.Users() {
		if u.Username == "evil" {
			t.Fatal("a refused request created the user")
		}
	}
	code, body = e.do(root, "POST", "/api/users", evil, "Content-Type", "application/json; charset=utf-8",
		"Sec-Fetch-Site", "same-origin", "Origin", e.srv.URL)
	expect(t, "same-origin JSON", code, 201, body)

	login := `{"username":"ed","password":"password-ed"}`
	code, body = e.do("", "POST", "/api/login", login, "Sec-Fetch-Site", "cross-site")
	expect(t, "cross-site login", code, 403, body)
	code, body = e.do("", "POST", "/api/login", login, "Content-Type", "text/plain")
	expect(t, "form login", code, 415, body)
	code, body = e.do(root, "POST", "/api/logout", "", "Origin", other)
	expect(t, "logout from another port", code, 403, body)
	code, body = e.do(root, "GET", "/api/me", "", "Sec-Fetch-Site", "cross-site")
	expect(t, "cross-site GET (safe method)", code, 200, body)

	hook := e.newHook(root, e.save(root, "", hookXML("", nil, hookOn)))
	code, body = e.post(hook, "x", "Sec-Fetch-Site", "cross-site", "Origin", "https://elsewhere.example",
		"Content-Type", "text/plain")
	expect(t, "cross-site webhook", code, 202, body)
	e.sched.wg.Wait()
}

func TestAPIRoles(t *testing.T) {
	e := newAPI(t)
	root, ed, vi := e.login("root"), e.login("ed"), e.login("vi")

	code, body := e.do("", "GET", "/api/processes", "")
	expect(t, "anonymous list", code, 401, body)
	code, body = e.do(vi, "POST", "/api/processes", processBody(t, "p", plainXML))
	expect(t, "viewer create", code, 403, body)
	code, body = e.do(ed, "POST", "/api/processes", processBody(t, "bash", bashXML))
	expect(t, "editor create bash", code, 403, body)
	code, body = e.do(ed, "POST", "/api/processes", processBody(t, "plain", plainXML))
	expect(t, "editor create plain", code, 201, body)

	code, body = e.do(root, "POST", "/api/processes", processBody(t, "bash", bashXML))
	expect(t, "admin create bash", code, 201, body)
	var p Process
	if err := json.Unmarshal([]byte(body), &p); err != nil || !idRe.MatchString(p.ID) || p.Name != "bash" {
		t.Fatalf("created = %s (%v)", body, err)
	}

	code, body = e.do(ed, "POST", "/api/processes/"+p.ID+"/run", "")
	expect(t, "editor run bash", code, 403, body)
	code, body = e.do(ed, "PUT", "/api/processes/"+p.ID, processBody(t, "bash2", bashXML))
	expect(t, "editor update bash", code, 403, body)

	code, body = e.do(root, "POST", "/api/processes/"+p.ID+"/run", "")
	expect(t, "admin run bash", code, 200, body)
	var run Run
	if err := json.Unmarshal([]byte(body), &run); err != nil || run.Status != "ok" || run.ProcessID != p.ID || len(run.Steps) != 3 {
		t.Fatalf("run = %s (%v)", body, err)
	}
	if run.StartedBy != "root" {
		t.Errorf("startedBy = %q", run.StartedBy)
	}
	code, body = e.do(vi, "GET", "/api/processes/"+p.ID+"/data", "")
	if code != 200 || body != `{"hello":"world"}`+"\n" {
		t.Errorf("data: %d %s", code, body)
	}
	// P-M2: the list has the summary of each run, without its steps; the run itself has them.
	code, body = e.do(vi, "GET", "/api/runs?process="+p.ID, "")
	var list []map[string]any
	if err := json.Unmarshal([]byte(body), &list); code != 200 || err != nil || len(list) != 1 {
		t.Fatalf("runs list: %d %s (%v)", code, body, err)
	}
	if keys := slices.Sorted(maps.Keys(list[0])); !slices.Equal(keys, []string{"durationMs", "error", "id", "processId",
		"startedAt", "startedBy", "status", "stepCount"}) {
		t.Errorf("fields of a listed run = %v", keys)
	}
	r := list[0]
	if r["id"] != run.ID || r["processId"] != p.ID || r["status"] != "ok" || r["error"] != "" || r["startedBy"] != "root" || r["stepCount"] != 3.0 {
		t.Errorf("listed run = %v", r)
	}
	code, body = e.do(vi, "GET", "/api/runs/"+run.ID, "")
	var got Run
	if err := json.Unmarshal([]byte(body), &got); code != 200 || err != nil || len(got.Steps) != 3 || got.Steps[1].Outputs["hello"] != "world" {
		t.Errorf("get run: %d %s (%v)", code, body, err)
	}

	code, body = e.do(vi, "GET", "/api/users", "")
	expect(t, "viewer users", code, 403, body)
	// Data reaches scripts as env vars, so only admins write the data of a process that reaches a script.
	code, body = e.do(ed, "PUT", "/api/processes/"+p.ID+"/data", `{"a":"0"}`)
	if code != 403 || !strings.Contains(body, "only admins may change the data") {
		t.Errorf("editor put data of a script process: %d %s", code, body)
	}
	caller := e.save(root, "", doc(start, callTask("c", p.ID), stop, flow("start", "c"), flow("c", "stop")))
	code, body = e.do(ed, "PUT", "/api/processes/"+caller+"/data", `{"a":"0"}`)
	expect(t, "editor put data of a process that calls a script process", code, 403, body)
	plain := e.save(root, "", plainXML)
	code, body = e.do(ed, "PUT", "/api/processes/"+plain+"/data", `{"a":"1"}`)
	expect(t, "editor put data of a process without scripts", code, 200, body)
	if _, err := e.s.db.Exec(`UPDATE processes SET xml = '<broken' WHERE id = ?`, plain); err != nil {
		t.Fatal(err)
	}
	code, body = e.do(ed, "PUT", "/api/processes/"+plain+"/data", `{"a":"0"}`)
	expect(t, "editor put data of a process that does not parse", code, 403, body)
	code, body = e.do(root, "PUT", "/api/processes/"+p.ID+"/data", `{"a":"1"}`)
	expect(t, "admin put data", code, 200, body)
	code, body = e.do(vi, "PUT", "/api/processes/"+p.ID+"/data", `{"a":"2"}`)
	expect(t, "viewer put data", code, 403, body)
	code, body = e.do("", "GET", "/api/processes/"+p.ID+"/data", "")
	expect(t, "anonymous get data", code, 401, body)
	code, body = e.do(vi, "GET", "/api/processes/"+p.ID+"/data", "")
	if code != 200 || body != `{"a":"1"}`+"\n" {
		t.Errorf("data after put: %d %s", code, body)
	}
}

func TestAPIProcessData(t *testing.T) {
	e := newAPI(t)
	ed := e.login("ed")
	create := func() string {
		code, body := e.do(ed, "POST", "/api/processes", processBody(t, "p", plainXML))
		expect(t, "create", code, 201, body)
		var p Process
		json.Unmarshal([]byte(body), &p)
		return p.ID
	}
	a, b := create(), create()
	code, body := e.do(ed, "GET", "/api/processes/"+a+"/data", "")
	if code != 200 || body != "{}\n" {
		t.Errorf("new process data: %d %s", code, body)
	}
	code, body = e.do(ed, "PUT", "/api/processes/"+a+"/data", `{"k":"a"}`)
	expect(t, "put a", code, 200, body)
	code, body = e.do(ed, "GET", "/api/processes/"+b+"/data", "")
	if code != 200 || body != "{}\n" {
		t.Errorf("b sees a's data: %d %s", code, body)
	}
	for _, m := range []string{"GET", "PUT"} {
		code, body = e.do(ed, m, "/api/processes/nope/data", `{}`)
		expect(t, m+" unknown process data", code, 404, body)
	}
	code, body = e.do(ed, "DELETE", "/api/processes/"+a, "")
	expect(t, "delete a", code, 204, body)
	code, body = e.do(ed, "GET", "/api/processes/"+a+"/data", "")
	expect(t, "data of deleted process", code, 404, body)
	if n := dataRows(t, e.s, a); n != 1 { // kept for an undelete
		t.Errorf("%d data rows after the soft delete, want 1", n)
	}
	for _, old := range []string{"GET", "PUT"} {
		code, body = e.do(ed, old, "/api/data", `{}`)
		expect(t, old+" removed /api/data", code, 404, body)
	}
}

func TestAPIValidation(t *testing.T) {
	e := newAPI(t)
	root := e.login("root")
	cases := []struct {
		method, path, body string
		want               int
	}{
		{"POST", "/api/processes", processBody(t, "", plainXML), 400},
		{"POST", "/api/processes", processBody(t, strings.Repeat("x", 201), plainXML), 400},
		{"POST", "/api/processes", processBody(t, "p", doc(stop)), 400},
		{"POST", "/api/processes", `not json`, 400},
		{"POST", "/api/processes", `{"name":"p","xml":"` + strings.Repeat("x", maxBody) + `"}`, 413},
		{"GET", "/api/processes/..%2f..%2fusers", "", 404},
		{"PUT", "/api/processes/nope", processBody(t, "p", plainXML), 404},
		{"DELETE", "/api/processes/nope", "", 404},
		{"GET", "/api/runs?process=../x", "", 400},
		{"GET", "/api/runs?process=", "", 400},
		{"PUT", "/api/processes/nope/data", `{"bad key":"1"}`, 400},
		{"PUT", "/api/processes/nope/data", `{"k":"a\u0000b"}`, 400},
		{"POST", "/api/users", `{"username":"new","password":"short","role":"viewer"}`, 400},
		{"POST", "/api/users", `{"username":"new","password":"long-enough","role":"boss"}`, 400},
		{"POST", "/api/users", `{"username":"a/b","password":"long-enough","role":"viewer"}`, 400},
		{"POST", "/api/users", `{"username":"ed","password":"long-enough","role":"viewer"}`, 409},
		{"DELETE", "/api/users/root", "", 400}, // own account
		{"DELETE", "/api/users/nobody", "", 404},
		{"GET", "/api/nothing", "", 404},
	}
	for _, c := range cases {
		code, body := e.do(root, c.method, c.path, c.body)
		expect(t, c.method+" "+c.path, code, c.want, body)
		if !strings.Contains(body, `"error":`) {
			t.Errorf("%s %s: body %s has no error field", c.method, c.path, body)
		}
	}
}

func TestAPISessionAndUsers(t *testing.T) {
	e := newAPI(t)
	root := e.login("root")
	code, body := e.do(root, "GET", "/api/me", "")
	if code != 200 || body != `{"role":"admin","username":"root"}`+"\n" {
		t.Errorf("me: %d %s", code, body)
	}
	code, body = e.do("", "POST", "/api/login", `{"username":"root","password":"wrong-password"}`)
	expect(t, "wrong password", code, 401, body)
	code, body = e.do("", "POST", "/api/login", `{"username":"ghost","password":"password-root"}`)
	expect(t, "unknown user", code, 401, body)

	code, body = e.do(root, "POST", "/api/users", `{"username":"new","password":"password-new","role":"editor"}`)
	expect(t, "create user", code, 201, body)
	newTok := e.login("new")
	code, body = e.do(root, "DELETE", "/api/users/new", "")
	expect(t, "delete user", code, 204, body)
	code, body = e.do(newTok, "GET", "/api/me", "")
	expect(t, "deleted user's session", code, 401, body)

	// A new role or password ends the user's sessions; the role is the one set, the old password is dead.
	code, body = e.do(root, "POST", "/api/users", `{"username":"new","password":"password-new","role":"editor"}`)
	expect(t, "create user again", code, 201, body)
	newTok = e.login("new")
	code, body = e.do(root, "PUT", "/api/users/new", `{"role":"viewer"}`)
	expect(t, "change role", code, 204, body)
	code, body = e.do(newTok, "GET", "/api/me", "")
	expect(t, "session after the role change", code, 401, body)
	newTok = e.login("new") // the password is unchanged
	code, body = e.do(newTok, "GET", "/api/me", "")
	if code != 200 || body != `{"role":"viewer","username":"new"}`+"\n" {
		t.Errorf("me after the role change: %d %s", code, body)
	}
	code, body = e.do(root, "PUT", "/api/users/new", `{"password":"second-password"}`)
	expect(t, "change password", code, 204, body)
	code, body = e.do(newTok, "GET", "/api/me", "")
	expect(t, "session after the password change", code, 401, body)
	code, body = e.do("", "POST", "/api/login", `{"username":"new","password":"password-new"}`)
	expect(t, "old password", code, 401, body)
	code, body = e.do("", "POST", "/api/login", `{"username":"new","password":"second-password"}`)
	if code != 200 || body != `{"role":"viewer","username":"new"}`+"\n" { // the role stayed
		t.Errorf("login with the new password: %d %s", code, body)
	}
	for in, want := range map[string]string{
		`{}`:                   "role or password is required",
		`{"role":"root"}`:      "role must be admin, editor or viewer",
		`{"password":"short"}`: "password must be 8 to 72 bytes",
		`{"role":"admin","password":"` + strings.Repeat("x", 73) + `"}`: "password must be 8 to 72 bytes",
	} {
		if code, body = e.do(root, "PUT", "/api/users/new", in); code != 400 || !strings.Contains(body, want) {
			t.Errorf("PUT %s: %d %s, want 400 %s", in, code, body, want)
		}
	}
	code, body = e.do("", "POST", "/api/login", `{"username":"new","password":"second-password"}`)
	expect(t, "login after refused changes", code, 200, body) // a refused change changes nothing
	code, body = e.do(root, "PUT", "/api/users/ghost", `{"role":"viewer"}`)
	expect(t, "change unknown user", code, 404, body)
	code, body = e.do(e.login("ed"), "PUT", "/api/users/new", `{"role":"admin"}`)
	expect(t, "editor changes a role", code, 403, body)

	// One admin always remains: of the two (root and the bootstrap admin), the second to go is refused.
	code, body = e.do(root, "PUT", "/api/users/admin", `{"role":"editor"}`)
	expect(t, "demote one of two admins", code, 204, body)
	code, body = e.do(root, "PUT", "/api/users/root", `{"role":"editor"}`)
	if code != 409 || !strings.Contains(body, "last admin") {
		t.Errorf("demote the last admin: %d %s", code, body)
	}
	code, body = e.do(root, "PUT", "/api/users/root", `{"role":"admin","password":"password-root"}`)
	expect(t, "last admin keeps the role, new password", code, 204, body)
	root = e.login("root")
	code, body = e.do(root, "DELETE", "/api/users/root", "")
	expect(t, "delete yourself", code, 400, body)
	if err := e.a.DeleteUser("root"); err != errLastAdmin {
		t.Errorf("delete the last admin: %v", err)
	}
	if err := e.a.DeleteUser("admin"); err != nil { // an editor now
		t.Errorf("delete a former admin: %v", err)
	}

	code, body = e.do(root, "POST", "/api/logout", "")
	expect(t, "logout", code, 204, body)
	code, body = e.do(root, "GET", "/api/me", "")
	expect(t, "after logout", code, 401, body)
}

func TestSPAFallback(t *testing.T) {
	e := newAPI(t)
	for _, p := range []string{"/", "/processes/abc", "/../../etc/passwd"} {
		code, body := e.do("", "GET", p, "")
		if code != 200 || body != "<app-root>" {
			t.Errorf("%s: %d %q", p, code, body)
		}
	}
}

func TestAPICallProcess(t *testing.T) {
	e := newAPI(t)
	root, ed := e.login("root"), e.login("ed")
	callXML := func(target string) string {
		return doc(start, callTask("c1", target), stop, flow("start", "c1"), flow("c1", "stop"))
	}
	create := func(who, what, xml string, want int) string {
		t.Helper()
		code, body := e.do(who, "POST", "/api/processes", processBody(t, what, xml))
		expect(t, what, code, want, body)
		var p Process
		json.Unmarshal([]byte(body), &p)
		return p.ID
	}
	create(ed, "call without target", doc(start, `<bpmn:callActivity id="c1"/>`, stop, flow("start", "c1"), flow("c1", "stop")), 400)
	create(ed, "call unknown target", callXML("nope"), 400)

	b := create(root, "bash callee", bashXML, 201)
	plain := create(ed, "plain callee", plainXML, 201)
	code, body := e.do(ed, "POST", "/api/processes", processBody(t, "bad mapping",
		doc(start, callMap("c1", plain, "a=b=c", ""), stop, flow("start", "c1"), flow("c1", "stop"))))
	if code != 400 || !strings.Contains(body, `inputs: item \"a=b=c\" must be key=key or key`) {
		t.Errorf("bad mapping: %d %s", code, body)
	}
	a := create(ed, "editor saves call to bash", callXML(b), 201)
	c := create(ed, "editor saves call to plain", callXML(plain), 201)

	d := create(ed, "editor saves call to call to bash", callXML(a), 201)
	self := create(ed, "self caller", plainXML, 201)
	code, body = e.do(ed, "PUT", "/api/processes/"+self, processBody(t, "self caller", callXML(self)))
	expect(t, "editor saves self call", code, 200, body)

	code, body = e.do(ed, "POST", "/api/processes/"+a+"/run", "")
	expect(t, "editor run call to bash", code, 403, body)
	code, body = e.do(ed, "POST", "/api/processes/"+d+"/run", "")
	expect(t, "editor run call to call to bash", code, 403, body)
	// The script check must stop at the cycle; the run itself then fails at the depth cap.
	code, body = e.do(ed, "POST", "/api/processes/"+self+"/run", "")
	if code != 200 || !strings.Contains(body, "nested deeper than 10") {
		t.Errorf("editor run self call: %d %s", code, body)
	}
	code, body = e.do(ed, "POST", "/api/processes/"+c+"/run", "")
	expect(t, "editor run call to plain", code, 200, body)
	code, body = e.do(root, "POST", "/api/processes/"+a+"/run", "")
	if code != 200 || !strings.Contains(body, `"status":"ok"`) || !strings.Contains(body, `"nodeId":"c1/b"`) {
		t.Errorf("admin run call to bash: %d %s", code, body)
	}
}

func TestAPIActiveRuns(t *testing.T) {
	e := newAPI(t)
	root, vi := e.login("root"), e.login("vi")
	code, body := e.do(vi, "GET", "/api/runs/active", "")
	if code != 200 || body != "[]\n" {
		t.Fatalf("no runs: %d %s", code, body)
	}
	code, body = e.do("", "GET", "/api/runs/active", "")
	expect(t, "anonymous active", code, 401, body)

	// The script waits until the test creates the file at $RUNNER_GO.
	wait := doc(start, script("w", `while [ ! -e &quot;$RUNNER_GO&quot; ]; do sleep 0.05; done`, `name="Wait"`), stop,
		flow("start", "w"), flow("w", "stop"))
	code, body = e.do(root, "POST", "/api/processes", processBody(t, "waiter", wait))
	expect(t, "create", code, 201, body)
	var p Process
	json.Unmarshal([]byte(body), &p)
	goFile := filepath.Join(t.TempDir(), "go")
	if err := e.s.ReplaceData(p.ID, map[string]string{"go": goFile}); err != nil {
		t.Fatal(err)
	}
	done := make(chan string)
	go func() {
		_, body := e.do(root, "POST", "/api/processes/"+p.ID+"/run", "")
		done <- body
	}()
	var active []ActiveRun
	for deadline := time.Now().Add(10 * time.Second); len(active) == 0 && time.Now().Before(deadline); {
		_, body = e.do(vi, "GET", "/api/runs/active", "")
		if err := json.Unmarshal([]byte(body), &active); err != nil {
			t.Fatal(err)
		}
		if len(active) == 0 || active[0].CurrentNodeID != "w" {
			active = nil
			time.Sleep(20 * time.Millisecond)
		}
	}
	// A-M1: while it runs, the run is stored as running, and only finished runs count in the stats.
	if len(active) == 1 {
		checkStoredWhileRunning(t, e, vi, p.ID, active[0].ID)
	}
	if err := os.WriteFile(goFile, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	var run Run
	json.Unmarshal([]byte(<-done), &run)
	if len(active) != 1 {
		t.Fatalf("active = %+v", active)
	}
	code, body = e.do(vi, "GET", "/api/runs/"+run.ID, "")
	var stored Run
	if err := json.Unmarshal([]byte(body), &stored); err != nil || code != 200 || stored.Status != "ok" || len(stored.Steps) != 3 {
		t.Errorf("stored run after the end: %d %s", code, body)
	}
	a := active[0]
	if a.ID != run.ID || a.ProcessID != p.ID || a.ProcessName != "waiter" || a.StartedBy != "root" ||
		a.CurrentNodeName != "Wait" || a.StepCount != 2 || !a.StartedAt.Equal(run.StartedAt) {
		t.Errorf("active = %+v, run = %+v", a, run)
	}
	code, body = e.do(vi, "GET", "/api/runs/active", "")
	if code != 200 || body != "[]\n" {
		t.Errorf("after the run: %d %s", code, body)
	}
}

// checkStoredWhileRunning checks that run id of process pid, in progress, is stored with status running and
// shown as such by the run, run list and process list endpoints, and is left out of the stats.
func checkStoredWhileRunning(t *testing.T, e *apiEnv, cookie, pid, id string) {
	t.Helper()
	code, body := e.do(cookie, "GET", "/api/runs/"+id, "")
	var r Run
	if err := json.Unmarshal([]byte(body), &r); err != nil || code != 200 || r.Status != "running" || r.ProcessID != pid {
		t.Errorf("run while running: %d %s", code, body)
	}
	var list []Run
	_, body = e.do(cookie, "GET", "/api/runs?process="+pid, "")
	if err := json.Unmarshal([]byte(body), &list); err != nil || len(list) != 1 || list[0].Status != "running" {
		t.Errorf("runs while running: %s", body)
	}
	var procs []struct{ LastRun LastRun }
	_, body = e.do(cookie, "GET", "/api/processes", "")
	if err := json.Unmarshal([]byte(body), &procs); err != nil || len(procs) != 1 || procs[0].LastRun.Status != "running" {
		t.Errorf("process list while running: %s", body)
	}
	var stats struct{ Runs runStats }
	_, body = e.do(cookie, "GET", "/api/stats", "")
	if err := json.Unmarshal([]byte(body), &stats); err != nil || stats.Runs != (runStats{Active: 1}) {
		t.Errorf("stats while running: %s", body)
	}
}

// O-M2: the health check needs no session and tells only ok or not.
func TestHealthz(t *testing.T) {
	e := newAPI(t)
	code, body := e.do("", "GET", "/healthz", "")
	if code != 200 || body != "{\"status\":\"ok\"}\n" {
		t.Errorf("healthz: %d %s", code, body)
	}
	e.s.db.Close()
	code, body = e.do("", "GET", "/healthz", "")
	if code != 503 || body != "{\"status\":\"unavailable\"}\n" {
		t.Errorf("healthz without the database: %d %s", code, body)
	}
}

func TestActiveRunsOrder(t *testing.T) {
	var a activeRuns
	a.add(ActiveRun{ID: "2-b"})
	a.add(ActiveRun{ID: "1-a"})
	a.step("1-a", "n", "N", 3)
	a.step("gone", "n", "N", 1)
	got := a.list()
	if len(got) != 2 || got[0].ID != "1-a" || got[0].StepCount != 3 || got[1].ID != "2-b" || got[1].StepCount != 0 {
		t.Errorf("list = %+v", got)
	}
	a.remove("1-a")
	if got := a.list(); len(got) != 1 || got[0].ID != "2-b" {
		t.Errorf("after remove = %+v", got)
	}
}

func TestAPIDashboardLists(t *testing.T) {
	e := newAPI(t)
	ed, vi := e.login("ed"), e.login("vi")
	create := func(name, xml string) string {
		code, body := e.do(ed, "POST", "/api/processes", processBody(t, name, xml))
		expect(t, "create "+name, code, 201, body)
		var p Process
		json.Unmarshal([]byte(body), &p)
		return p.ID
	}
	run := func(id string) Run {
		code, body := e.do(ed, "POST", "/api/processes/"+id+"/run", "")
		expect(t, "run", code, 200, body)
		var r Run
		json.Unmarshal([]byte(body), &r)
		return r
	}
	type item struct {
		ID, Name string
		LastRun  *struct {
			ID, Status string
			StartedAt  time.Time
		}
	}
	list := func() map[string]item {
		code, body := e.do(vi, "GET", "/api/processes", "")
		expect(t, "list", code, 200, body)
		var items []item
		if err := json.Unmarshal([]byte(body), &items); err != nil {
			t.Fatal(err)
		}
		m := map[string]item{}
		for _, it := range items {
			m[it.ID] = it
		}
		return m
	}
	a := create("a", plainXML)
	b := create("b", doc(start, `<bpmn:exclusiveGateway id="if1" r:kind="if" r:condition="${nope} == 1"/>`,
		`<bpmn:exclusiveGateway id="else1" r:kind="else"/>`, stop,
		flow("start", "if1"), flow("if1", "stop"), flow("if1", "else1"), flow("else1", "stop")))
	never := create("never", plainXML)
	if it := list()[a]; it.Name != "a" || it.LastRun != nil {
		t.Errorf("before any run: %+v", it)
	}
	run(a)
	a2, b1 := run(a), run(b)
	got := list() // right after the runs
	if l := got[a].LastRun; l == nil || l.ID != a2.ID || l.Status != "ok" || !l.StartedAt.Equal(a2.StartedAt) {
		t.Errorf("a lastRun = %+v, want %s", l, a2.ID)
	}
	if l := got[b].LastRun; l == nil || l.ID != b1.ID || l.Status != "failed" {
		t.Errorf("b lastRun = %+v", l)
	}
	if got[never].LastRun != nil || len(got) != 3 {
		t.Errorf("list = %+v", got)
	}

	code, body := e.do(vi, "GET", "/api/runs", "")
	var runs []Run
	if err := json.Unmarshal([]byte(body), &runs); err != nil || code != 200 {
		t.Fatalf("all runs: %d %s", code, body)
	}
	if len(runs) != 3 || runs[0].ID != b1.ID || runs[0].ProcessID != b || runs[1].ID != a2.ID || runs[2].ProcessID != a {
		t.Errorf("all runs = %s", body)
	}
	code, body = e.do(vi, "GET", "/api/runs?process="+a, "")
	if err := json.Unmarshal([]byte(body), &runs); err != nil || code != 200 || len(runs) != 2 || runs[0].ID != a2.ID {
		t.Errorf("runs of a: %d %s", code, body)
	}
}

func TestAPIStats(t *testing.T) {
	e := newAPI(t)
	ed, vi := e.login("ed"), e.login("vi")
	code, body := e.do("", "GET", "/api/stats", "")
	expect(t, "anonymous stats", code, 401, body)
	code, body = e.do(ed, "POST", "/api/processes", processBody(t, "a", plainXML))
	var p Process
	json.Unmarshal([]byte(body), &p)
	e.do(ed, "POST", "/api/processes/"+p.ID+"/run", "")

	code, body = e.do(vi, "GET", "/api/stats", "")
	expect(t, "viewer stats", code, 200, body)
	var got map[string]any
	if err := json.Unmarshal([]byte(body), &got); err != nil {
		t.Fatal(err)
	}
	shape := map[string][]string{
		"host": {"cpuPercent", "memTotalBytes", "memUsedBytes", "load1", "load5", "load15", "uptimeSec",
			"diskTotalBytes", "diskFreeBytes", "numCPU"},
		"server": {"pid", "uptimeSec", "rssBytes", "heapBytes", "goroutines"},
		"runs":   {"total", "today", "failedToday", "active", "avgDurationMsToday"},
	}
	for group, keys := range shape {
		m, ok := got[group].(map[string]any)
		if !ok || len(m) != len(keys)+map[string]int{"server": 1}[group] {
			t.Errorf("%s = %v", group, got[group])
			continue
		}
		for _, k := range keys {
			if _, ok := m[k].(float64); !ok {
				t.Errorf("%s.%s = %v, want a number", group, k, m[k])
			}
		}
	}
	if server, _ := got["server"].(map[string]any); server["goVersion"] != runtime.Version() || server["rssBytes"] == 0.0 {
		t.Errorf("server = %v", server)
	}
	if host, _ := got["host"].(map[string]any); host["memTotalBytes"] == 0.0 || host["diskTotalBytes"] == 0.0 {
		t.Errorf("host = %v", host)
	}
	runs, _ := got["runs"].(map[string]any)
	if runs["total"] != 1.0 || runs["today"] != 1.0 || runs["failedToday"] != 0.0 || runs["active"] != 0.0 || got["processes"] != 1.0 || len(got) != 4 {
		t.Errorf("stats = %s", body)
	}
}
