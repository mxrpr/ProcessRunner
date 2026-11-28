package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// readLog returns the current process log of id ("" when there is none).
func readLog(t *testing.T, s *Store, id string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(s.dir, "logs", id+".log"))
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	return string(b)
}

func wantLines(t *testing.T, what, log string, want, notWant []string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(log, w) {
			t.Errorf("%s: log lacks %q:\n%s", what, w, log)
		}
	}
	for _, w := range notWant {
		if strings.Contains(log, w) {
			t.Errorf("%s: log has %q:\n%s", what, w, log)
		}
	}
}

// lockedBuffer is a bytes.Buffer that the server goroutines and the test may use at once.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// captureSystemLog sends the system log (slog's default logger, at info) to the returned buffer.
func captureSystemLog(t *testing.T) *lockedBuffer {
	buf := &lockedBuffer{}
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(buf, nil)))
	t.Cleanup(func() { slog.SetDefault(old) })
	return buf
}

// noisyScript writes to stderr and exits with 3: two warnings.
var noisyScript = script("b", "echo out=1; echo oops 1&gt;&amp;2; exit 3", "")

func TestProcessLogLevels(t *testing.T) {
	s := newStore(t, nil)
	xml := doc(start, noisyScript, stop, flow("start", "b"), flow("b", "stop"))

	run, _ := mustRun(t, s, xml) // default level: info
	log := readLog(t, s, "p1")
	wantLines(t, "info", log, []string{
		`level=INFO msg="run started" run=` + run.ID + ` startedBy=tester`,
		`level=WARN msg="script wrote to stderr" run=` + run.ID + ` node=b type=run_bash_ps stderr="oops\n"`,
		`level=WARN msg="script exit code is not 0" run=` + run.ID + ` node=b type=run_bash_ps exit=3`,
		`level=INFO msg="run finished" run=` + run.ID + ` status=ok`,
		`steps=3`,
	}, []string{"level=DEBUG"})
	if n := strings.Count(log, "\n"); n != 4 {
		t.Errorf("info: %d lines, want 4:\n%s", n, log)
	}

	run, _ = mustRun(t, s, withSettings(xml, `r:logLevel="debug"`))
	wantLines(t, "debug", readLog(t, s, "p1"), []string{
		`level=DEBUG msg="step started" run=` + run.ID + ` node=start type=start`,
		`level=DEBUG msg="step finished" run=` + run.ID + ` node=b type=run_bash_ps inputs="map[script:echo out=1; echo oops 1>&2; exit 3 shell:]" outputs="map[out:1 stderr:oops\n]"`,
	}, nil)

	run, _ = mustRun(t, s, withSettings(xml, `r:logLevel="error"`))
	if log := readLog(t, s, "p1"); strings.Contains(log, run.ID) {
		t.Errorf("error level logged an ok run:\n%s", log)
	}
}

func TestProcessLogStderrIsCut(t *testing.T) {
	s := newStore(t, nil)
	mustRun(t, s, doc(start, script("b", "printf %2000s x 1&gt;&amp;2", ""), stop, flow("start", "b"), flow("b", "stop")))
	wantLines(t, "stderr", readLog(t, s, "p1"), []string{`stderr="` + strings.Repeat(" ", 1024) + `"`}, []string{strings.Repeat(" ", 1025)})
}

func TestProcessLogFailedRun(t *testing.T) {
	s := newStore(t, nil)
	run, _ := mustRun(t, s, doc(start, `<bpmn:sendTask id="m" r:to="not an address"/>`, stop, flow("start", "m"), flow("m", "stop")))
	wantLines(t, "failed", readLog(t, s, "p1"), []string{
		`level=ERROR msg="step failed" run=` + run.ID + ` node=m type=send_mail error="invalid recipient list`,
		`level=ERROR msg="run finished" run=` + run.ID + ` status=failed`,
	}, nil)
}

func TestProcessLogDisabled(t *testing.T) {
	sys := captureSystemLog(t)
	s := newStore(t, nil)
	run, _ := mustRun(t, s, withSettings(doc(start, noisyScript, stop, flow("start", "b"), flow("b", "stop")),
		`r:logEnabled="false"`, `r:logLevel="debug"`))
	if _, err := os.Stat(filepath.Join(s.dir, "logs", "p1.log")); !os.IsNotExist(err) {
		t.Errorf("logEnabled=false wrote a log file: %v", err)
	}
	wantLines(t, "system log", sys.String(), []string{
		`msg="run started" run=` + run.ID + ` process=p1 startedBy=tester`,
		`msg="run finished" run=` + run.ID + ` process=p1 startedBy=tester status=ok`,
	}, nil)
}

func TestProcessLogCalleeWritesOwnLog(t *testing.T) {
	s := newStore(t, nil)
	b := saveProcess(t, s, withSettings(doc(start, script("b1", "echo x=1", ""), stop, flow("start", "b1"), flow("b1", "stop")),
		`r:logLevel="debug"`))
	run, _ := mustRun(t, s, doc(start, callTask("c1", b), stop, flow("start", "c1"), flow("c1", "stop")))
	if run.Status != "ok" {
		t.Fatalf("run = %s", runJSON(t, run))
	}
	wantLines(t, "caller", readLog(t, s, "p1"), []string{
		`level=INFO msg="call_process entered" run=` + run.ID + ` node=c1 type=call_process process=` + b,
		`level=INFO msg="call_process left" run=` + run.ID + ` node=c1 type=call_process process=` + b + ` status=ok`,
	}, []string{"c1/", "level=DEBUG"})
	wantLines(t, "callee", readLog(t, s, b), []string{
		`level=DEBUG msg="step finished" run=` + run.ID + ` node=c1/b1 type=run_bash_ps`,
	}, []string{"run started", "call_process"})
}

func TestProcessLogRotation(t *testing.T) {
	old := maxLogSize
	maxLogSize = 10
	t.Cleanup(func() { maxLogSize = old })
	s := newStore(t, nil)
	path := filepath.Join(s.dir, "logs", "p1.log")
	for _, line := range []string{"aaaa\n", "AAAA\n", "bbbb\n", "cccc\n", "dddd\n"} {
		if err := s.appendLog("p1", []byte(line)); err != nil {
			t.Fatal(err)
		}
	}
	cur, _ := os.ReadFile(path)
	prev, _ := os.ReadFile(path + ".1")
	// "bbbb" rotated "aaaa AAAA" out; "dddd" replaced that with "bbbb cccc".
	if string(cur) != "dddd\n" || string(prev) != "bbbb\ncccc\n" {
		t.Errorf("log = %q, log.1 = %q", cur, prev)
	}
	for _, p := range []string{path, path + ".1"} {
		if st, err := os.Stat(p); err != nil || st.Mode().Perm() != 0o600 {
			t.Errorf("%s: mode %v (%v), want 0600", p, st.Mode().Perm(), err)
		}
	}
}

func TestProcessLogConcurrentRuns(t *testing.T) {
	s := newStore(t, nil)
	var wg sync.WaitGroup
	for g := range 20 {
		wg.Go(func() {
			log := processLogger(s, "p1", fmt.Sprint("r", g), nil)
			for i := range 50 {
				log.Info("line", "i", i)
			}
		})
	}
	wg.Wait()
	lines, err := s.LogTail("p1", maxLogLines)
	if err != nil || len(lines) != 1000 {
		t.Fatalf("%d lines (%v), want 1000", len(lines), err)
	}
	for _, l := range lines {
		if !strings.HasPrefix(l, "time=") || !strings.Contains(l, ` level=INFO msg=line run=r`) {
			t.Fatalf("torn line %q", l)
		}
	}
}

func TestProcessLogHasNoSecrets(t *testing.T) {
	// The server echoes the Authorization header into the reply and into an error.
	for _, status := range []int{200, 500} {
		api := newFakeAPI(t, status, `{"choices":[{"message":{"role":"assistant","content":"key is $AUTH"}}],"error":"$AUTH"}`)
		s := newStore(t, map[string]string{"tone": "", "what": ""})
		putSecret(t, s, "local", "sk-openai-456", api.URL)
		mustRun(t, s, aiXML(aiTask, `r:aiProvider="openai"`, `r:aiModel="m"`, `r:aiBaseURL="`+api.URL+`"`,
			`r:aiSecret="local"`, `r:logLevel="debug"`))
		log := readLog(t, s, "p1")
		wantLines(t, fmt.Sprint(status), log, []string{"Bearer [secret]", "type=ai_prompt"}, []string{"sk-openai-456"})
	}
}

func TestAPIProcessLog(t *testing.T) {
	e := newAPI(t)
	ed, vi := e.login("ed"), e.login("vi")
	create := func() string {
		code, body := e.do(ed, "POST", "/api/processes", processBody(t, "p", plainXML))
		expect(t, "create", code, 201, body)
		var p Process
		json.Unmarshal([]byte(body), &p)
		return p.ID
	}
	a, b := create(), create()
	var lines []string
	for i := range 6000 {
		lines = append(lines, fmt.Sprint("line ", i))
	}
	if err := os.WriteFile(filepath.Join(e.s.dir, "logs", a+".log"), []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	get := func(cookie, query string) (int, []string) {
		code, body := e.do(cookie, "GET", "/api/processes/"+a+"/log"+query, "")
		var out struct{ Lines []string }
		json.Unmarshal([]byte(body), &out)
		return code, out.Lines
	}
	if code, got := get(vi, "?lines=2"); code != 200 || strings.Join(got, ",") != "line 5998,line 5999" {
		t.Errorf("lines=2: %d %q", code, got)
	}
	if code, got := get(vi, ""); code != 200 || len(got) != 500 || got[0] != "line 5500" {
		t.Errorf("default: %d, %d lines", code, len(got))
	}
	if code, got := get(vi, "?lines=99999"); code != 200 || len(got) != 5000 || got[0] != "line 1000" {
		t.Errorf("cap: %d, %d lines", code, len(got))
	}
	for _, q := range []string{"?lines=0", "?lines=-1", "?lines=abc"} {
		code, body := e.do(vi, "GET", "/api/processes/"+a+"/log"+q, "")
		expect(t, q, code, 400, body)
	}
	code, body := e.do("", "GET", "/api/processes/"+a+"/log", "")
	expect(t, "anonymous", code, 401, body)
	code, body = e.do(vi, "GET", "/api/processes/"+b+"/log", "")
	if code != 200 || body != `{"lines":[]}`+"\n" {
		t.Errorf("no log yet: %d %s", code, body)
	}
	for _, id := range []string{"nope", "../x"} {
		code, body = e.do(vi, "GET", "/api/processes/"+id+"/log", "")
		expect(t, "unknown "+id, code, 404, body)
	}
}

// A deleted process keeps its log files, but its log can neither be read nor written by a new run until it is
// undeleted.
func TestDeleteProcessKeepsLog(t *testing.T) {
	e := newAPI(t)
	root, ed := e.login("root"), e.login("ed")
	code, body := e.do(ed, "POST", "/api/processes", processBody(t, "p", plainXML))
	expect(t, "create", code, 201, body)
	var p Process
	json.Unmarshal([]byte(body), &p)
	code, body = e.do(ed, "POST", "/api/processes/"+p.ID+"/run", "")
	expect(t, "run", code, 200, body)
	before := readLog(t, e.s, p.ID)
	code, body = e.do(ed, "DELETE", "/api/processes/"+p.ID, "")
	expect(t, "delete", code, 204, body)
	code, body = e.do(ed, "GET", "/api/processes/"+p.ID+"/log", "")
	expect(t, "log of a deleted process", code, 404, body)
	// A run that starts now writes nothing to it (P-M3: the process is looked up once, for the logger).
	processLogger(e.s, p.ID, "late", nil).Info("late")
	if err := e.s.appendLog("../x", []byte("late\n")); err != ErrNotFound {
		t.Errorf("append with an invalid id: %v, want ErrNotFound", err)
	}
	if got := readLog(t, e.s, p.ID); got != before || before == "" {
		t.Errorf("log after delete = %q, want %q", got, before)
	}
	code, body = e.do(root, "POST", "/api/processes/"+p.ID+"/undelete", "")
	expect(t, "undelete", code, 204, body)
	code, body = e.do(ed, "GET", "/api/processes/"+p.ID+"/log", "")
	if code != 200 || !strings.Contains(body, "run started") {
		t.Errorf("log after undelete: %d %s", code, body)
	}
}

func TestSystemLogRequests(t *testing.T) {
	sys := captureSystemLog(t)
	e := newAPI(t)
	vi := e.login("vi")
	e.do(vi, "GET", "/api/users", "")
	e.do(vi, "GET", "/api/me", "")
	e.do("", "POST", "/api/login", `{"username":"vi","password":"wrong-password-123"}`)
	e.do("", "GET", "/some/page", "")
	log := sys.String()
	wantLines(t, "system log", log, []string{
		`level=INFO msg=login user=vi remote=127.0.0.1:`,
		`level=WARN msg=request method=GET path=/api/users status=403 `,
		`level=INFO msg=request method=GET path=/api/me status=200 `,
		`level=WARN msg="login failed" user=vi remote=127.0.0.1:`,
	}, []string{"wrong-password-123", "password-vi", "/some/page"})
	for _, l := range strings.Split(log, "\n") {
		if strings.Contains(l, "path=/api/me ") && !strings.HasSuffix(l, " user=vi") {
			t.Errorf("request line lacks the user: %s", l)
		}
	}
}

// P-M3: LogTail reads the end of a large log: lines across the first chunk of tailChunk bytes, without a line
// still being written, and the whole file when it has fewer lines than asked for.
func TestLogTailOfLargeFile(t *testing.T) {
	s := newStore(t, nil)
	var b strings.Builder
	for i := range 250000 { // 20 bytes a line: about 5 MB
		fmt.Fprintf(&b, "line %014d\n", i)
	}
	b.WriteString("half a li") // being appended: no newline yet
	if err := os.WriteFile(filepath.Join(s.dir, "logs", "p1.log"), []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	for n, want := range map[int][2]string{
		1:    {"line 00000000249999", "line 00000000249999"},
		3276: {"line 00000000246724", "line 00000000249999"}, // 65520 bytes: just inside the first chunk
		5000: {"line 00000000245000", "line 00000000249999"}, // past the first chunk
	} {
		lines, err := s.LogTail("p1", n)
		if err != nil || len(lines) != n || lines[0] != want[0] || lines[n-1] != want[1] {
			t.Errorf("%d lines: got %d (%v), want %q to %q", n, len(lines), err, want[0], want[1])
		}
	}
	if err := os.WriteFile(filepath.Join(s.dir, "logs", "p1.log"), []byte("a\nb\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if lines, err := s.LogTail("p1", 5); err != nil || strings.Join(lines, ",") != "a,b" {
		t.Errorf("short log: %q (%v)", lines, err)
	}
}
