package main

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// timerXML is a timer start with cycle -> body (one task with id t, or none) -> stop; enabled sets timerEnabled.
func timerXML(cycle string, enabled bool, task string) string {
	ts := `<bpmn:startEvent id="start"><bpmn:timerEventDefinition><bpmn:timeCycle>` + cycle +
		`</bpmn:timeCycle></bpmn:timerEventDefinition></bpmn:startEvent>`
	xml := doc(ts, stop, flow("start", "stop"))
	if task != "" {
		xml = doc(ts, task, stop, flow("start", "t"), flow("t", "stop"))
	}
	if enabled {
		xml = withSettings(xml, `r:timerEnabled="true"`)
	}
	return xml
}

var beatTask = withIO("serviceTask", "t", `r:kind="set"`, in("beats", "calc", "${beats} + 1"))

// save creates (id "") or updates a process as who and returns its id.
func (e *apiEnv) save(who, id, xml string) string {
	e.t.Helper()
	method, path, want := "POST", "/api/processes", 201
	if id != "" {
		method, path, want = "PUT", "/api/processes/"+id, 200
	}
	code, body := e.do(who, method, path, processBody(e.t, "timer", xml))
	expect(e.t, method+" "+path, code, want, body)
	var p Process
	if err := json.Unmarshal([]byte(body), &p); err != nil {
		e.t.Fatal(err)
	}
	return p.ID
}

// runsOf waits for the scheduled runs and returns the runs of process id, newest first.
func (e *apiEnv) runsOf(id string) []RunSummary {
	e.t.Helper()
	e.sched.wg.Wait()
	runs, err := e.s.ListRuns(id)
	if err != nil {
		e.t.Fatal(err)
	}
	return runs
}

func TestSchedulerFires(t *testing.T) {
	e := newAPI(t)
	ed, vi := e.login("ed"), e.login("vi")
	on := e.save(ed, "", timerXML("1m", true, beatTask))
	off := e.save(ed, "", timerXML("1m", false, beatTask))
	for _, id := range []string{on, off} {
		if err := e.s.ReplaceData(id, map[string]string{"beats": "0"}); err != nil {
			t.Fatal(err)
		}
	}
	t0 := time.Date(2026, 11, 27, 10, 0, 0, 0, time.Local)
	ctx := context.Background()
	e.sched.tick(ctx, t0)
	_, body := e.do(vi, "GET", "/api/processes", "")
	var list []struct {
		ID      string
		NextRun *time.Time
	}
	if err := json.Unmarshal([]byte(body), &list); err != nil {
		t.Fatal(err)
	}
	for _, p := range list {
		if p.ID == on && (p.NextRun == nil || !p.NextRun.Equal(t0.Add(time.Minute))) || p.ID == off && p.NextRun != nil {
			t.Errorf("nextRun of %s = %v (on=%s)", p.ID, p.NextRun, on)
		}
	}
	e.sched.tick(ctx, t0.Add(59*time.Second))
	if runs := e.runsOf(on); len(runs) != 0 {
		t.Fatalf("fired early: %+v", runs)
	}
	e.sched.tick(ctx, t0.Add(time.Minute))
	e.runsOf(on)
	e.sched.tick(ctx, t0.Add(2*time.Minute))
	runs := e.runsOf(on)
	if len(runs) != 2 || runs[0].Status != "ok" || runs[0].StartedBy != "scheduler:ed" {
		t.Fatalf("runs = %+v", runs)
	}
	if d, _ := e.s.LoadData(on); d["beats"] != "2" {
		t.Errorf("data = %v", d)
	}
	if runs := e.runsOf(off); len(runs) != 0 {
		t.Errorf("disabled timer fired: %+v", runs)
	}
}

func TestSchedulerSkipsWhileRunningAndStopsWithCtx(t *testing.T) {
	e := newAPI(t)
	root := e.login("root")
	logs := captureSystemLog(t)
	// The script waits until the test creates the file at $RUNNER_GO.
	id := e.save(root, "", timerXML("1m", true, script("t", `while [ ! -e &quot;$RUNNER_GO&quot; ]; do sleep 0.05; done`, "")))
	if err := e.s.ReplaceData(id, map[string]string{"go": filepath.Join(t.TempDir(), "go")}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t0 := time.Now()
	e.sched.tick(ctx, t0)
	e.sched.tick(ctx, t0.Add(time.Minute)) // starts the run
	for deadline := time.Now().Add(10 * time.Second); len(e.s.active.list()) == 0 && time.Now().Before(deadline); {
		time.Sleep(10 * time.Millisecond)
	}
	if a := e.s.active.list(); len(a) != 1 || a[0].StartedBy != "scheduler:root" || a[0].ProcessID != id {
		t.Errorf("active = %+v", a)
	}
	e.sched.tick(ctx, t0.Add(2*time.Minute)) // still running: skipped
	if !strings.Contains(logs.String(), `level=WARN msg="scheduled run skipped: the previous one is still running" process=`+id) {
		t.Errorf("log = %s", logs)
	}
	// Shutdown: run returns once the cancelled run has ended and was saved.
	cancel()
	e.sched.run(ctx)
	runs := e.runsOf(id)
	// The file never appears, so only the cancelled ctx (which kills the script) ends the run.
	if len(runs) != 1 || runs[0].Status != "failed" || !strings.Contains(runs[0].Error, "signal: killed") {
		t.Errorf("runs = %d, first %+v", len(runs), runs)
	}
}

func TestSchedulerUsesSavedByRole(t *testing.T) {
	e := newAPI(t)
	root, ed := e.login("root"), e.login("ed")
	logs := captureSystemLog(t)
	bash := e.save(root, "", bashXML)
	// An editor may save a call to a script process, but a scheduled run as the editor is skipped.
	edScript := e.save(ed, "", timerXML("1m", true, callTask("t", bash)))
	code, body := e.do(root, "POST", "/api/users", `{"username":"temp","password":"password-temp","role":"admin"}`)
	expect(t, "create temp", code, 201, body)
	temp := e.login("temp")
	gone := e.save(temp, "", timerXML("1m", true, ""))
	code, body = e.do(root, "DELETE", "/api/users/temp", "")
	expect(t, "delete temp", code, 204, body)
	// A new account with the old name does not get the old one's timer, only what it saves itself.
	code, body = e.do(root, "POST", "/api/users", `{"username":"temp","password":"password-temp","role":"admin"}`)
	expect(t, "create temp again", code, 201, body)
	again := e.save(e.login("temp"), "", timerXML("1m", true, ""))
	// The same script process saved by an admin runs, as that admin.
	rootScript := e.save(root, "", timerXML("1m", true, callTask("t", bash)))

	t0 := time.Now()
	e.sched.tick(context.Background(), t0)
	e.sched.tick(context.Background(), t0.Add(time.Minute))
	if runs := e.runsOf(edScript); len(runs) != 0 {
		t.Errorf("editor's script process ran: %+v", runs)
	}
	if runs := e.runsOf(gone); len(runs) != 0 {
		t.Errorf("deleted user's process ran: %+v", runs)
	}
	if runs := e.runsOf(again); len(runs) != 1 || runs[0].Status != "ok" || runs[0].StartedBy != "scheduler:temp" {
		t.Errorf("new temp's process: %+v", runs)
	}
	if runs := e.runsOf(rootScript); len(runs) != 1 || runs[0].Status != "ok" || runs[0].StartedBy != "scheduler:root" {
		t.Errorf("admin's script process: %+v", runs)
	}
	for _, want := range []string{
		`msg="scheduled run skipped" process=` + edScript + ` savedBy=ed reason="the process reaches a run_bash_ps step and the user is not an admin"`,
		`msg="scheduled run skipped" process=` + gone + ` savedBy=temp reason="the user does not exist"`,
	} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("log has no %s", want)
		}
	}
	// The role is read when the timer fires: after an admin re-saves it, the editor's process runs.
	e.save(root, edScript, timerXML("1m", true, callTask("t", bash)))
	e.sched.tick(context.Background(), t0.Add(2*time.Minute))
	e.sched.tick(context.Background(), t0.Add(3*time.Minute))
	if runs := e.runsOf(edScript); len(runs) != 1 || runs[0].StartedBy != "scheduler:root" {
		t.Errorf("after re-save: %+v", runs)
	}
}

func TestSchedulerPicksUpSaveAndDelete(t *testing.T) {
	e := newAPI(t)
	ed := e.login("ed")
	id := e.save(ed, "", timerXML("1h", true, ""))
	t0 := time.Now()
	e.sched.tick(context.Background(), t0)
	if n := e.sched.nextRun(id); n == nil || !n.Equal(t0.Add(time.Hour)) {
		t.Fatalf("nextRun = %v", n)
	}
	// Re-saved with 1m: the next run counts from the tick that read it.
	e.save(ed, id, timerXML("1m", true, ""))
	e.sched.tick(context.Background(), t0.Add(10*time.Second))
	if n := e.sched.nextRun(id); n == nil || !n.Equal(t0.Add(70*time.Second)) {
		t.Fatalf("nextRun after re-save = %v", n)
	}
	e.sched.tick(context.Background(), t0.Add(70*time.Second))
	if runs := e.runsOf(id); len(runs) != 1 {
		t.Fatalf("runs = %+v", runs)
	}
	// An unchanged process keeps its next run, which counts from the due time, not from the (later) tick.
	e.sched.tick(context.Background(), t0.Add(80*time.Second))
	if n := e.sched.nextRun(id); n == nil || !n.Equal(t0.Add(130*time.Second)) {
		t.Errorf("nextRun = %v", n)
	}
	e.sched.tick(context.Background(), t0.Add(130*time.Second+900*time.Millisecond))
	if n := e.sched.nextRun(id); n == nil || !n.Equal(t0.Add(190*time.Second)) {
		t.Errorf("nextRun after a late tick = %v", n)
	}
	e.runsOf(id) // the run has ended, so the next firing is not skipped
	// Missed firings (the server stalled for 10 min) do not run in a burst: one run, then from now.
	e.sched.tick(context.Background(), t0.Add(790*time.Second))
	if n := e.sched.nextRun(id); n == nil || !n.Equal(t0.Add(850*time.Second)) {
		t.Errorf("nextRun after a stall = %v", n)
	}
	if runs := e.runsOf(id); len(runs) != 3 {
		t.Errorf("runs after a stall = %d, want 3", len(runs))
	}
	// Disabled, then deleted: no next run.
	e.save(ed, id, timerXML("1m", false, ""))
	e.sched.tick(context.Background(), t0.Add(800*time.Second))
	if n := e.sched.nextRun(id); n != nil {
		t.Errorf("disabled: nextRun = %v", n)
	}
	e.save(ed, id, timerXML("1m", true, ""))
	code, body := e.do(ed, "DELETE", "/api/processes/"+id, "")
	expect(t, "delete", code, 204, body)
	e.sched.tick(context.Background(), t0.Add(20*time.Minute))
	if n := e.sched.nextRun(id); n != nil || len(e.runsOf(id)) != 3 {
		t.Errorf("deleted: nextRun = %v", n)
	}
}

func TestAPISavedBy(t *testing.T) {
	e := newAPI(t)
	root, ed, vi := e.login("root"), e.login("ed"), e.login("vi")
	savedBy := func(id string) string {
		t.Helper()
		code, body := e.do(vi, "GET", "/api/processes/"+id, "")
		var p Process
		if err := json.Unmarshal([]byte(body), &p); code != 200 || err != nil {
			t.Fatalf("get: %d %s", code, body)
		}
		return p.SavedBy
	}
	id := e.save(root, "", plainXML)
	if got := savedBy(id); got != "root" {
		t.Errorf("after create: savedBy = %q", got)
	}
	// The client cannot set savedBy: every save sets it to the caller.
	xml, _ := json.Marshal(plainXML)
	code, body := e.do(ed, "PUT", "/api/processes/"+id, `{"name":"p","xml":`+string(xml)+`,"savedBy":"root"}`)
	if code != 200 || !strings.Contains(body, `"savedBy":"ed"`) {
		t.Errorf("update: %d %s", code, body)
	}
	if got := savedBy(id); got != "ed" {
		t.Errorf("after update: savedBy = %q", got)
	}
}
