package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// Schema step 2 on a database of step 1: every process becomes its version 1.
func TestMigrateVersions(t *testing.T) {
	dir := t.TempDir()
	db, err := sql.Open("sqlite", filepath.Join(dir, "runner.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(migrations[0] + `; PRAGMA user_version = 1;
		INSERT INTO processes(id, name, xml, saved_by) VALUES('aa', 'A', '<a/>', 'ann'), ('bb', 'B', '<b/>', 'bob');
		INSERT INTO process_data(process_id, key, value) VALUES('aa', 'k', 'v');`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	s, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]Process{"aa": {"aa", "A", "<a/>", "ann", 1, ""}, "bb": {"bb", "B", "<b/>", "bob", 1, ""}} {
		got, err := s.GetProcess(id)
		v, err2 := s.GetVersion(id, 1)
		if err2 != nil || got.SavedAt != v.SavedAt { // checked below
			t.Errorf("process %s saved at %q, its version at %q (%v)", id, got.SavedAt, v.SavedAt, err2)
		}
		if got.SavedAt = ""; err != nil || got != want {
			t.Errorf("process %s = %+v (%v), want %+v", id, got, err, want)
		}
		v, err = s.GetVersion(id, 1)
		if err != nil || v.Name != want.Name || v.XML != want.XML || v.SavedBy != want.SavedBy || v.Note != "" {
			t.Errorf("version 1 of %s = %+v (%v)", id, v, err)
		}
		if at, err := time.Parse(time.RFC3339, v.SavedAt); err != nil || time.Since(at) > time.Minute {
			t.Errorf("savedAt of %s = %q (%v), want the migration time", id, v.SavedAt, err)
		}
	}
	if got, err := s.LoadData("aa"); err != nil || !reflect.DeepEqual(got, map[string]string{"k": "v"}) {
		t.Errorf("data of aa = %v (%v)", got, err)
	}
}

func TestUpdateProcessVersions(t *testing.T) {
	s := newStore(t, nil)
	a, err := s.CreateProcess("a", "<a1/>", "ann")
	if err != nil || a.CurrentVersion != 1 {
		t.Fatalf("create = %+v (%v)", a, err)
	}
	b := saveProcess(t, s, "<b1/>") // a second process, so versions of one cannot show up in the other
	save := func(p Process, note string, want int) {
		t.Helper()
		got, err := s.UpdateProcess(p, note)
		if err != nil || got.CurrentVersion != want {
			t.Fatalf("update %+v = %+v (%v), want version %d", p, got, err, want)
		}
		stored, _ := s.GetProcess(p.ID)
		if stored.SavedAt = ""; stored != got { // only GetProcess reads SavedAt
			t.Errorf("stored %+v, returned %+v", stored, got)
		}
	}
	save(Process{ID: a.ID, Name: "a", XML: "<a2/>", SavedBy: "ann"}, "second", 2)
	save(Process{ID: a.ID, Name: "a", XML: "<a2/>", SavedBy: "ann"}, "same again", 2) // nothing changed
	save(Process{ID: a.ID, Name: "a2", XML: "<a2/>", SavedBy: "ann"}, "", 3)          // the name counts
	save(Process{ID: a.ID, Name: "a2", XML: "<a2/>", SavedBy: "bob"}, "", 4)          // so does the user
	list, err := s.ListVersions(a.ID)
	if err != nil {
		t.Fatal(err)
	}
	for i := range list {
		list[i].SavedAt = "" // checked in TestMigrateVersions
	}
	want := []ProcessVersion{
		{Version: 4, Name: "a2", SavedBy: "bob"},
		{Version: 3, Name: "a2", SavedBy: "ann"},
		{Version: 2, Name: "a", SavedBy: "ann", Note: "second"},
		{Version: 1, Name: "a", SavedBy: "ann"},
	}
	if !reflect.DeepEqual(list, want) {
		t.Errorf("versions = %+v, want %+v", list, want)
	}
	if v, err := s.GetVersion(a.ID, 1); err != nil || v.XML != "<a1/>" {
		t.Errorf("version 1 = %+v (%v)", v, err)
	}
	if list, err := s.ListVersions(b); err != nil || len(list) != 1 {
		t.Errorf("versions of b = %+v (%v)", list, err)
	}
	for name, err := range map[string]error{
		"version 0":          second(s.GetVersion(a.ID, 0)),
		"version 5":          second(s.GetVersion(a.ID, 5)),
		"b has no version 2": second(s.GetVersion(b, 2)),
		"unknown process":    second(s.ListVersions("nope")),
		"unknown update":     second(s.UpdateProcess(Process{ID: "nope", Name: "x"}, "")),
	} {
		if err != ErrNotFound {
			t.Errorf("%s: %v, want ErrNotFound", name, err)
		}
	}
}

// second returns the error of a (value, error) call.
func second[T any](_ T, err error) error { return err }

func TestAPIVersions(t *testing.T) {
	e := newAPI(t)
	root, ed, vi := e.login("root"), e.login("ed"), e.login("vi")
	id := e.save(root, "", bashXML)
	put := func(who, xml, note string) (int, string) {
		b, _ := json.Marshal(map[string]string{"name": "timer", "xml": xml, "note": note})
		return e.do(who, "PUT", "/api/processes/"+id, string(b))
	}
	code, body := put(root, plainXML, "no script")
	if code != 200 || !strings.Contains(body, `"currentVersion":2`) {
		t.Fatalf("update: %d %s", code, body)
	}
	code, body = e.do(vi, "GET", "/api/processes/"+id, "")
	if code != 200 || !strings.Contains(body, `"currentVersion":2`) {
		t.Errorf("get: %d %s", code, body)
	}
	code, body = e.do(vi, "GET", "/api/processes/"+id+"/versions", "")
	if code != 200 || strings.Contains(body, "xml") || !strings.Contains(body, `"version":2,"name":"timer","savedBy":"root"`) ||
		!strings.Contains(body, `"note":"no script"`) || strings.Index(body, `"version":2`) > strings.Index(body, `"version":1`) {
		t.Errorf("versions: %d %s", code, body)
	}
	code, body = e.do(vi, "GET", "/api/processes/"+id+"/versions/1", "")
	var v1 ProcessVersion
	if err := json.Unmarshal([]byte(body), &v1); code != 200 || err != nil || v1.XML != bashXML || v1.Version != 1 {
		t.Fatalf("version 1: %d %s", code, body)
	}
	for _, path := range []string{"/nope/versions", "/nope/versions/1", "/" + id + "/versions/3", "/" + id + "/versions/x"} {
		code, body = e.do(vi, "GET", "/api/processes"+path, "")
		expect(t, path, code, 404, body)
	}
	code, body = put(ed, plainXML, strings.Repeat("n", 201))
	expect(t, "note too long", code, 400, body)

	// A restore is a save of the old xml: an editor may not restore the version with the script step.
	note := "restored from version 1"
	code, body = put(ed, v1.XML, note)
	expect(t, "editor restores a script version", code, 403, body)
	code, body = put(root, v1.XML, note)
	if code != 200 || !strings.Contains(body, `"currentVersion":3`) {
		t.Errorf("admin restore: %d %s", code, body)
	}
	code, body = e.do(vi, "GET", "/api/processes/"+id+"/versions", "")
	if !strings.Contains(body, `"version":3,"name":"timer","savedBy":"root"`) || !strings.Contains(body, `"note":"`+note+`"`) {
		t.Errorf("versions after restore: %d %s", code, body)
	}

	// A run records the version it ran.
	code, body = e.do(root, "POST", "/api/processes/"+id+"/run", "")
	var run Run
	if err := json.Unmarshal([]byte(body), &run); code != 200 || err != nil || run.Version != 3 {
		t.Fatalf("run: %d %s", code, body)
	}
	if got, err := e.s.GetRun(run.ID); err != nil || got.Version != 3 {
		t.Errorf("stored run = %+v (%v)", got, err)
	}
}

// A deleted process is not found anywhere until an admin undeletes it; its data comes back with it.
func TestAPISoftDelete(t *testing.T) {
	e := newAPI(t)
	root, ed, vi := e.login("root"), e.login("ed"), e.login("vi")
	callee := e.save(ed, "", timerXML("1m", true, ""))
	other := e.save(ed, "", plainXML) // stays live: a mixed-up id would show up
	caller := e.save(ed, "", doc(start, callTask("c1", callee), stop, flow("start", "c1"), flow("c1", "stop")))
	code, body := e.do(ed, "PUT", "/api/processes/"+callee+"/data", `{"k":"kept"}`)
	expect(t, "put data", code, 200, body)
	t0 := time.Now()
	e.sched.tick(context.Background(), t0)
	if e.sched.nextRun(callee) == nil {
		t.Fatal("not scheduled before the delete")
	}

	code, body = e.do(ed, "DELETE", "/api/processes/"+callee, "")
	expect(t, "delete", code, 204, body)
	for _, req := range [][2]string{
		{"GET", ""}, {"PUT", ""}, {"DELETE", ""}, {"POST", "/run"}, {"GET", "/data"}, {"PUT", "/data"},
		{"GET", "/log"}, {"GET", "/versions"}, {"GET", "/versions/1"},
	} {
		code, body = e.do(ed, req[0], "/api/processes/"+callee+req[1], processBody(t, "x", plainXML))
		expect(t, req[0]+" "+req[1]+" of a deleted process", code, 404, body)
	}
	code, body = e.do(vi, "GET", "/api/processes", "")
	if code != 200 || strings.Contains(body, callee) || !strings.Contains(body, other) {
		t.Errorf("list: %d %s", code, body)
	}
	code, body = e.do(ed, "POST", "/api/processes/"+caller+"/run", "")
	if code != 200 || !strings.Contains(body, "process "+callee+" does not exist") {
		t.Errorf("run of a caller: %d %s", code, body)
	}
	code, body = e.do(ed, "PUT", "/api/processes/"+caller, processBody(t, "caller",
		doc(start, callTask("c2", callee), stop, flow("start", "c2"), flow("c2", "stop"))))
	expect(t, "save a call to a deleted process", code, 400, body)
	e.sched.tick(context.Background(), t0.Add(time.Minute))
	if n := e.sched.nextRun(callee); n != nil || len(e.runsOf(callee)) != 0 {
		t.Errorf("deleted process still scheduled: %v", n)
	}

	for _, who := range []string{ed, vi} {
		code, body = e.do(who, "GET", "/api/processes/deleted", "")
		expect(t, "deleted list as non-admin", code, 403, body)
		code, body = e.do(who, "POST", "/api/processes/"+callee+"/undelete", "")
		expect(t, "undelete as non-admin", code, 403, body)
	}
	code, body = e.do(root, "GET", "/api/processes/deleted", "")
	var deleted []DeletedProcess
	if err := json.Unmarshal([]byte(body), &deleted); code != 200 || err != nil || len(deleted) != 1 ||
		deleted[0].ID != callee || deleted[0].Name != "timer" || deleted[0].DeletedAt == "" {
		t.Errorf("deleted list: %d %s", code, body)
	}
	for _, id := range []string{other, "nope"} {
		code, body = e.do(root, "POST", "/api/processes/"+id+"/undelete", "")
		expect(t, "undelete of "+id, code, 404, body)
	}

	code, body = e.do(root, "POST", "/api/processes/"+callee+"/undelete", "")
	expect(t, "undelete", code, 204, body)
	code, body = e.do(vi, "GET", "/api/processes/"+callee+"/data", "")
	if code != 200 || body != `{"k":"kept"}`+"\n" {
		t.Errorf("data after undelete: %d %s", code, body)
	}
	code, body = e.do(root, "GET", "/api/processes/deleted", "")
	if code != 200 || body != "[]\n" {
		t.Errorf("deleted list after undelete: %d %s", code, body)
	}
	code, body = e.do(ed, "POST", "/api/processes/"+caller+"/run", "")
	if code != 200 || !strings.Contains(body, `"status":"ok"`) {
		t.Errorf("run of a caller after undelete: %d %s", code, body)
	}
	e.sched.tick(context.Background(), t0.Add(2*time.Minute))
	if e.sched.nextRun(callee) == nil {
		t.Error("not scheduled again after the undelete")
	}
}
