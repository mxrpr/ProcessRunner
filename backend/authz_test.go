package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The chain of review finding S-H1: an admin's process a calls b, which an editor saved last and pointed at
// the admin's script process s with inputs of the editor's choice. However a is started, with admin rights,
// s must not run and must not get the inputs; once an admin has saved b, the same chain runs.
func TestAdminRightsStopAtNonAdminCallee(t *testing.T) {
	e := newAPI(t)
	root, ed := e.login("root"), e.login("ed")
	s := e.save(root, "", doc(start, script("b", "echo ran=$RUNNER_PICK", ""), stop, flow("start", "b"), flow("b", "stop")))
	b := e.save(ed, "", plainXML)
	timed := e.save(root, "", timerXML("1m", true, callTask("t", b)))
	hooked := e.save(root, "", hookXML(callTask("t", b), nil, hookOn))
	hookPath := e.newHook(root, hooked)
	callS := doc(start, withIO("callActivity", "c", `r:process="`+s+`"`, in("pick", "text", "chosen-by-editor")), stop,
		flow("start", "c"), flow("c", "stop"))
	e.save(ed, b, callS)

	manual := func() RunSummary {
		t.Helper()
		code, body := e.do(root, "POST", "/api/processes/"+timed+"/run", "")
		expect(t, "admin runs the process by hand", code, 200, body)
		var run RunSummary // the fields the run lists have
		if err := json.Unmarshal([]byte(body), &run); err != nil {
			t.Fatal(err)
		}
		return run
	}
	t0 := time.Now()
	e.sched.tick(context.Background(), t0)
	e.sched.tick(context.Background(), t0.Add(time.Minute))
	code, body := e.post(hookPath, "")
	expect(t, "webhook", code, 202, body)
	want := `process ` + b + ` reaches one and it was last saved by "ed", who is not an admin`
	for name, run := range map[string]RunSummary{"timer": e.runsOf(timed)[0], "webhook": e.runsOf(hooked)[0], "manual": manual()} {
		if run.Status != "failed" || !strings.Contains(run.Error, want) {
			t.Errorf("%s run = %s %q, want failed with %q", name, run.Status, run.Error, want)
		}
	}
	if n := len(e.runsOf(timed)); n != 2 { // timer and manual
		t.Errorf("%d runs of the timer process, want 2", n)
	}
	if d, err := e.s.LoadData(s); err != nil || len(d) != 0 {
		t.Errorf("data of the script process = %v (%v), want none", d, err)
	}

	e.save(root, b, callS) // the same content, now an admin's
	e.sched.tick(context.Background(), t0.Add(2*time.Minute))
	if runs := e.runsOf(timed); len(runs) != 3 || runs[0].Status != "ok" {
		t.Errorf("timer run after an admin saved the callee: %d runs, first %+v", len(runs), runs[0])
	}
	if d, _ := e.s.LoadData(s); d["ran"] != "chosen-by-editor" {
		t.Errorf("data of the script process = %v", d)
	}
	code, body = e.post(hookPath, "")
	expect(t, "webhook after an admin saved the callee", code, 202, body)
	if run := e.runsOf(hooked)[0]; run.Status != "ok" {
		t.Errorf("webhook run after an admin saved the callee: %+v", run)
	}
	if run := manual(); run.Status != "ok" {
		t.Errorf("manual run after an admin saved the callee: %+v", run)
	}
}

// The admin right is lowered per called process and comes back for the caller: for_each over a non-admin's
// process that reaches a script fails, a non-admin's process without one runs, and the caller's own script
// after it still runs.
func TestEngineAdminRightPerCallee(t *testing.T) {
	st := newStore(t, nil)
	create := func(xml, by string) string {
		t.Helper()
		p, err := st.CreateProcess("p", xml, by)
		if err != nil {
			t.Fatal(err)
		}
		return p.ID
	}
	rootOnly := func(user, at string) bool { return user == "root" }
	run := func(xml string) *Run {
		t.Helper()
		g, err := parseBPMN(xml)
		if err != nil {
			t.Fatal(err)
		}
		return execute(context.Background(), st, g, Process{ID: "p1"}, "root", true, rootOnly)
	}
	s := create(doc(start, script("b", "echo ran=$RUNNER_ITEM", ""), stop, flow("start", "b"), flow("b", "stop")), "root")
	viaEd := create(doc(start, callTask("c", s), stop, flow("start", "c"), flow("c", "stop")), "ed")
	each := func(callee string) string {
		return doc(start, forEachTask("f", callee, "", in("items", "text", "x,y")), script("own", "echo own=1", ""), stop,
			flow("start", "f"), flow("f", "own"), flow("own", "stop"))
	}
	if r := run(each(viaEd)); r.Status != "failed" || !strings.Contains(r.Error, `process `+viaEd+` reaches one and it was last saved by "ed"`) {
		t.Errorf("for_each over a non-admin's process that calls a script: %s %q", r.Status, r.Error)
	}
	if d, _ := st.LoadData(viaEd); len(d) != 0 {
		t.Errorf("inputs were written into the refused process: %v", d)
	}
	if r := run(each(s)); r.Status != "ok" {
		t.Errorf("for_each over an admin's script process: %s %q", r.Status, r.Error)
	}
	if d, _ := st.LoadData(s); d["ran"] != "y" {
		t.Errorf("data of the script process = %v", d)
	}
	plain := create(plainXML, "ed")
	r := run(each(plain))
	if d, _ := st.LoadData("p1"); r.Status != "ok" || d["own"] != "1" {
		t.Errorf("own script after a non-admin's callee: %s %q data=%v", r.Status, r.Error, d)
	}
}

func TestCanRun(t *testing.T) {
	for _, c := range []struct {
		role   string
		script bool
		admin  bool
		reason error
	}{
		{"", false, false, errNoUser},
		{"viewer", false, false, errMayNotRun},
		{"editor", false, false, nil},
		{"editor", true, false, errNeedsAdmin},
		{"admin", false, true, nil},
		{"admin", true, true, nil},
	} {
		if admin, reason := canRun(c.role, c.script); admin != c.admin || reason != c.reason {
			t.Errorf("canRun(%q, %v) = %v, %v", c.role, c.script, admin, reason)
		}
	}
}

// An account does not count for what was done under its name before it was created.
func TestRoleAt(t *testing.T) {
	st, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SaveUsers([]User{{"old", "h", "admin", ""}, {"new", "h", "editor", "2026-03-01T10:00:00.500000000Z"}}); err != nil {
		t.Fatal(err)
	}
	a, err := NewAuth(st)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ name, at, want string }{
		{"old", "2020-01-01T00:00:00Z", "admin"}, // from before creation times: older than everything
		{"new", "2026-03-01T10:00:00.500000001Z", "editor"},
		{"new", "2026-03-01T10:00:00.500000000Z", "editor"},
		{"new", "2026-03-01T10:00:00.499999999Z", ""},
		{"new", "2026-03-01T10:00:00Z", ""}, // a time of seconds only, as stored by older versions
		{"new", "2026-03-01T10:00:01Z", "editor"},
		{"new", "", ""}, // no time: refused
		{"ghost", "2026-03-01T10:00:01Z", ""},
	} {
		if got := a.roleAt(c.name, c.at); got != c.want {
			t.Errorf("roleAt(%s, %q) = %q, want %q", c.name, c.at, got, c.want)
		}
	}
	// A change of role or password keeps the creation time, also in the database.
	if err := a.UpdateUser("new", "viewer", "password-2"); err != nil {
		t.Fatal(err)
	}
	if list, err := st.LoadUsers(); err != nil || len(list) != 2 || list[0].Username != "new" ||
		list[0].CreatedAt != "2026-03-01T10:00:00.500000000Z" || list[0].Role != "viewer" || list[1].CreatedAt != "" {
		t.Errorf("users = %+v (%v)", list, err)
	}
}

// Schema step 5 on a database of step 4: the users stay and count as older than everything.
func TestMigrateUserCreatedAt(t *testing.T) {
	dir := t.TempDir()
	db, err := sql.Open("sqlite", filepath.Join(dir, "runner.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(strings.Join(migrations[:4], ";") + `; PRAGMA user_version = 4;
		INSERT INTO users(username, hash, role) VALUES('ann', 'h1', 'admin'), ('bob', 'h2', 'editor');`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	st, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	var v int
	if err := st.db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil || v != 5 {
		t.Errorf("user_version = %d (%v), want 5", v, err)
	}
	a, err := NewAuth(st)
	if err != nil {
		t.Fatal(err)
	}
	if got := a.roleAt("bob", "2020-01-01T00:00:00Z"); got != "editor" {
		t.Errorf("roleAt of a migrated user = %q, want editor", got)
	}
	if err := a.AddUser("cy", "password-cy", "viewer"); err != nil {
		t.Fatal(err)
	}
	list, err := st.LoadUsers()
	if err != nil || len(list) != 3 || list[0] != (User{"ann", "h1", "admin", ""}) || list[1] != (User{"bob", "h2", "editor", ""}) {
		t.Fatalf("users = %+v (%v)", list, err)
	}
	if at, err := time.Parse(time.RFC3339, list[2].CreatedAt); err != nil || time.Since(at) > time.Minute {
		t.Errorf("created_at of a new user = %q (%v)", list[2].CreatedAt, err)
	}
}

// routeMinRole is the lowest role of every route in apiRoutes (main.go), written out again on purpose: a
// role changed there must be changed here too. Login, logout and /api/hooks/{token} need no session; the
// webhook token is tested in webhook_test.go.
var routeMinRole = map[string]string{
	"GET /api/me":                          "viewer",
	"GET /api/processes":                   "viewer",
	"POST /api/processes":                  "editor",
	"GET /api/processes/deleted":           "admin",
	"GET /api/processes/{id}":              "viewer",
	"PUT /api/processes/{id}":              "editor",
	"DELETE /api/processes/{id}":           "editor",
	"POST /api/processes/{id}/undelete":    "admin",
	"GET /api/processes/{id}/versions":     "viewer",
	"GET /api/processes/{id}/versions/{v}": "viewer",
	"POST /api/processes/{id}/run":         "editor",
	"GET /api/processes/{id}/data":         "viewer",
	"PUT /api/processes/{id}/data":         "editor",
	"GET /api/processes/{id}/log":          "viewer",
	"POST /api/processes/{id}/webhook":     "editor",
	"DELETE /api/processes/{id}/webhook":   "editor",
	"GET /api/runs":                        "viewer",
	"GET /api/runs/active":                 "viewer",
	"GET /api/runs/{id}":                   "viewer",
	"GET /api/stats":                       "viewer",
	"GET /api/users":                       "admin",
	"POST /api/users":                      "admin",
	"PUT /api/users/{name}":                "admin",
	"DELETE /api/users/{name}":             "admin",
	"GET /api/secrets":                     "editor",
	"PUT /api/secrets/{name}":              "admin",
	"DELETE /api/secrets/{name}":           "admin",
	"GET /api/settings":                    "editor",
	"PUT /api/settings":                    "admin",
	"GET /api/settings/history":            "admin",
}

// TestRouteRoles sends every route with no session and as each role: below the route's role it must get
// 401 (no session) or 403, at or above it anything else. Ids and names do not exist and bodies are "[]",
// so the handlers answer 404 or 400 and change nothing.
func TestRouteRoles(t *testing.T) {
	routes := apiRoutes(&api{})
	if len(routes) != len(routeMinRole) {
		t.Errorf("%d routes in apiRoutes, %d in routeMinRole", len(routes), len(routeMinRole))
	}
	e := newAPI(t)
	sessions := map[string]string{"viewer": e.login("vi"), "editor": e.login("ed"), "admin": e.login("root")}
	path := strings.NewReplacer("{id}", "nope", "{v}", "1", "{name}", "nobody")
	for _, rt := range routes {
		need, ok := routeMinRole[rt.pattern]
		if !ok || need != rt.role {
			t.Errorf("%s: role %q in apiRoutes, %q in routeMinRole", rt.pattern, rt.role, need)
			continue
		}
		method, p, _ := strings.Cut(rt.pattern, " ")
		p, body := path.Replace(p), ""
		if method != "GET" {
			body = "[]"
		}
		code, got := e.do("", method, p, body)
		expect(t, rt.pattern+" without a session", code, 401, got)
		for role, cookie := range sessions {
			code, got := e.do(cookie, method, p, body)
			if roleRank[role] < roleRank[need] {
				expect(t, rt.pattern+" as "+role, code, 403, got)
			} else if code == 401 || code == 403 {
				t.Errorf("%s as %s: status %d, want access (body %s)", rt.pattern, role, code, got)
			}
		}
	}
	code, body := e.do(sessions["admin"], "GET", "/api/users", "")
	if code != 200 || !strings.Contains(body, `{"role":"viewer","username":"vi"}`) {
		t.Errorf("users: %d %s", code, body)
	}
}
