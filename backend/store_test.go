package main

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"
)

// dataRows counts the stored data keys of process id, also when the process is gone.
func dataRows(t *testing.T, s *Store, id string) int {
	t.Helper()
	var n int
	if err := s.db.QueryRow(`SELECT count(*) FROM process_data WHERE process_id = ?`, id).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// writeOld writes the files of the JSON storage (path relative to dir => content).
func writeOld(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

var oldStorage = map[string]string{
	"processes/aa.json":   `{"id":"aa","name":"Beta","xml":"<a/>","savedBy":"ann"}`,
	"processes/bb.json":   `{"id":"bb","name":"Alpha","xml":"<b/>","savedBy":"bob"}`,
	"processes/.tmp-123":  `{"id":"half`, // a leftover temporary file: never read
	"runs/Not An Id.json": `{"id":"half`, // not a run id: never read
	"pdata/aa.json":       `{"own":"a"}`,
	"pdata/gone.json":     `{"orphan":"1"}`, // its process was deleted: not imported
	"data.json":           `{"g":"1","h":"2"}`,
	"runs/1700000000-a.json": `{"id":"1700000000-a","processId":"aa","status":"ok","error":"","startedAt":"2024-05-01T10:00:00+02:00","startedBy":"ann",
		"steps":[{"nodeId":"c1","durationMs":100},{"nodeId":"c1/start","durationMs":60},{"nodeId":"stop","durationMs":5}]}`,
	"runs/1700000001-b.json": `{"id":"1700000001-b","processId":"bb","status":"failed","error":"boom","startedAt":"2024-05-02T11:00:00Z","startedBy":"bob","steps":[]}`,
	"users.json":             `[{"username":"ann","hash":"h1","role":"admin"},{"username":"bob","hash":"h2","role":"editor"}]`,
	"secrets.json":           `{"k1":{"value":"v1","host":"a.example:443"},"k2":{"value":"v2","host":"https://b.example"}}`,
}

// checkImported compares everything in s with oldStorage; dataBB is the expected data of process bb.
func checkImported(t *testing.T, s *Store, dataBB map[string]string) {
	t.Helper()
	if got, err := s.ListProcesses(); err != nil || !reflect.DeepEqual(got, []Process{{ID: "bb", Name: "Alpha"}, {ID: "aa", Name: "Beta"}}) {
		t.Errorf("processes = %+v (%v)", got, err)
	}
	if got, err := s.GetProcess("aa"); err != nil || got != (Process{ID: "aa", Name: "Beta", XML: "<a/>", SavedBy: "ann", CurrentVersion: 1}) {
		t.Errorf("process aa = %+v (%v)", got, err)
	}
	for id, want := range map[string]map[string]string{"aa": {"own": "a"}, "bb": dataBB} {
		if got, err := s.LoadData(id); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("data of %s = %v (%v), want %v", id, got, err, want)
		}
	}
	if n := dataRows(t, s, "gone"); n != 0 {
		t.Errorf("%d data rows of a process that does not exist", n)
	}
	runs, err := s.ListRuns("")
	if err != nil || len(runs) != 2 || runs[0].ID != "1700000001-b" || runs[1].ID != "1700000000-a" {
		t.Fatalf("runs = %+v (%v)", runs, err)
	}
	if r := runs[0]; r.ProcessID != "bb" || r.Status != "failed" || r.Error != "boom" || r.StartedBy != "bob" {
		t.Errorf("run b = %+v", r)
	}
	if r := runs[1]; len(r.Steps) != 3 || r.Steps[1].NodeID != "c1/start" || r.Steps[1].DurationMs != 60 {
		t.Errorf("steps of run a = %+v", r.Steps)
	}
	index, err := s.RunIndex()
	if err != nil || len(index) != 2 {
		t.Fatalf("index = %+v (%v)", index, err)
	}
	for _, r := range index {
		want := RunSummary{ID: "1700000001-b", ProcessID: "bb", Status: "failed", StartedAt: time.Date(2024, 5, 2, 11, 0, 0, 0, time.UTC)}
		if r.ID == "1700000000-a" {
			want = RunSummary{ID: "1700000000-a", ProcessID: "aa", Status: "ok", DurationMs: 105,
				StartedAt: time.Date(2024, 5, 1, 8, 0, 0, 0, time.UTC)}
		}
		if !r.StartedAt.Equal(want.StartedAt) {
			t.Errorf("run %s started at %v, want %v", r.ID, r.StartedAt, want.StartedAt)
		}
		if r.StartedAt = want.StartedAt; r != want {
			t.Errorf("summary = %+v, want %+v", r, want)
		}
	}
	if got, err := s.LoadUsers(); err != nil || !reflect.DeepEqual(got, []User{{"ann", "h1", "admin"}, {"bob", "h2", "editor"}}) {
		t.Errorf("users = %+v (%v)", got, err)
	}
	want := map[string]Secret{"k1": {"v1", "a.example:443"}, "k2": {"v2", "https://b.example"}}
	if got, err := s.LoadSecrets(); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("secrets = %+v (%v)", got, err)
	}
}

// checkRenamed expects every old file under its .migrated name only, with its content.
func checkRenamed(t *testing.T, dir string) {
	t.Helper()
	for _, name := range oldFiles {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Errorf("%s still there (%v)", name, err)
		}
	}
	for name, want := range oldStorage {
		first, rest, _ := strings.Cut(name, "/") // processes/aa.json is now processes.migrated/aa.json
		path := filepath.Join(dir, first+".migrated", rest)
		if b, err := os.ReadFile(path); err != nil || string(b) != want {
			t.Errorf("%s = %q (%v)", path, b, err)
		}
	}
}

func TestImportJSON(t *testing.T) {
	dir := t.TempDir()
	writeOld(t, dir, oldStorage)
	s, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	checkImported(t, s, map[string]string{"g": "1", "h": "2"}) // bb had no data file: it gets data.json
	checkRenamed(t, dir)

	// A restart imports nothing and keeps what changed since.
	if err := s.ReplaceData("bb", map[string]string{"changed": "yes"}); err != nil {
		t.Fatal(err)
	}
	if s, err = NewStore(dir); err != nil {
		t.Fatal(err)
	}
	checkImported(t, s, map[string]string{"changed": "yes"})
	checkRenamed(t, dir)
}

// A crash after the commit leaves the old files in place: the next start must not import them again.
func TestImportCrashBeforeRename(t *testing.T) {
	dir := t.TempDir()
	writeOld(t, dir, oldStorage)
	s, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.ReplaceData("bb", map[string]string{"changed": "yes"}); err != nil {
		t.Fatal(err)
	}
	for _, name := range oldFiles[1:] { // as if "processes" had been renamed before the crash
		if err := os.Rename(filepath.Join(dir, name+".migrated"), filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	if s, err = NewStore(dir); err != nil {
		t.Fatal(err)
	}
	checkImported(t, s, map[string]string{"changed": "yes"})
	checkRenamed(t, dir)
}

func TestImportCorruptFile(t *testing.T) {
	for _, bad := range []string{"processes/cc.json", "pdata/aa.json", "runs/1700000002-c.json", "users.json", "secrets.json", "data.json"} {
		t.Run(bad, func(t *testing.T) {
			dir := t.TempDir()
			writeOld(t, dir, oldStorage)
			writeOld(t, dir, map[string]string{bad: `{"id": "half`})
			_, err := NewStore(dir)
			if err == nil || !strings.Contains(err.Error(), filepath.Join(dir, bad)) {
				t.Fatalf("err = %v, want one naming %s", err, bad)
			}
			for _, name := range oldFiles {
				if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
					t.Errorf("%s was renamed by a failed import: %v", name, err)
				}
			}
			// Nothing was imported: with the file repaired, the whole import runs (a second insert of
			// the same row would fail).
			if bad == "processes/cc.json" || bad == "runs/1700000002-c.json" {
				if err := os.Remove(filepath.Join(dir, bad)); err != nil {
					t.Fatal(err)
				}
			} else {
				writeOld(t, dir, map[string]string{bad: oldStorage[bad]})
			}
			s, err := NewStore(dir)
			if err != nil {
				t.Fatal(err)
			}
			checkImported(t, s, map[string]string{"g": "1", "h": "2"})
			checkRenamed(t, dir)
		})
	}
}

// An existing .migrated file (data.json.migrated of an older version) is never replaced.
func TestImportKeepsExistingMigrated(t *testing.T) {
	dir := t.TempDir()
	writeOld(t, dir, map[string]string{"data.json": `{"new":"1"}`, "data.json.migrated": `{"old":"1"}`, "users.json": `[]`})
	if _, err := NewStore(dir); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"data.json": `{"new":"1"}`, "data.json.migrated": `{"old":"1"}`, "users.json.migrated": `[]`} {
		if b, err := os.ReadFile(filepath.Join(dir, name)); err != nil || string(b) != want {
			t.Errorf("%s = %q (%v), want %q", name, b, err, want)
		}
	}
}

func TestNewStoreFreshDir(t *testing.T) {
	dir := t.TempDir()
	s, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	id := saveProcess(t, s, plainXML) // a write, so the -wal file exists
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
		if info, err := e.Info(); err != nil || (!e.IsDir() && info.Mode().Perm() != 0o600) {
			t.Errorf("%s: mode %v (%v), want 0600", e.Name(), info.Mode().Perm(), err)
		}
	}
	if want := []string{"logs", "runner.db", "runner.db-shm", "runner.db-wal", "secret.key"}; !reflect.DeepEqual(names, want) {
		t.Errorf("files = %v, want %v", names, want)
	}
	if s, err = NewStore(dir); err != nil { // a restart keeps the data
		t.Fatal(err)
	}
	if p, err := s.GetProcess(id); err != nil || p.XML != plainXML || p.SavedBy != "tester" {
		t.Errorf("process after restart = %+v (%v)", p, err)
	}
}

func TestNewerSchemaIsRefused(t *testing.T) {
	dir := t.TempDir()
	s, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	var v int
	if err := s.db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil || v != len(migrations) {
		t.Fatalf("user_version = %d (%v), want %d", v, err, len(migrations))
	}
	if _, err := s.db.Exec(fmt.Sprintf(`PRAGMA user_version = %d`, len(migrations)+1)); err != nil {
		t.Fatal(err)
	}
	if _, err := NewStore(dir); err == nil || !strings.Contains(err.Error(), "newer") {
		t.Errorf("err = %v, want a refusal of the newer schema", err)
	}
}

func TestDataBelongsToItsProcess(t *testing.T) {
	s := newStore(t, nil)
	a := saveProcess(t, s, plainXML)
	b := saveProcess(t, s, plainXML)
	if err := s.MergeData(a, map[string]string{"x": "a", "y": "a2"}); err != nil {
		t.Fatal(err)
	}
	if err := s.MergeData(b, map[string]string{"x": "b"}); err != nil {
		t.Fatal(err)
	}
	if err := s.MergeData(a, map[string]string{"y": "a3"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.LoadData(a); !reflect.DeepEqual(got, map[string]string{"x": "a", "y": "a3"}) {
		t.Errorf("a = %v", got)
	}
	if err := s.DeleteProcess(a); err != nil {
		t.Fatal(err)
	}
	_, updateErr := s.UpdateProcess(Process{ID: a, Name: "late"}, "")
	for name, err := range map[string]error{
		"merge":   s.MergeData(a, map[string]string{"x": "late"}),
		"replace": s.ReplaceData(a, map[string]string{"x": "late"}),
		"invalid": s.MergeData("../x", map[string]string{"x": "late"}),
		"delete":  s.DeleteProcess(a),
		"update":  updateErr,
	} {
		if err != ErrNotFound {
			t.Errorf("%s on a deleted process: %v, want ErrNotFound", name, err)
		}
	}
	if _, err := s.LoadData(a); err != ErrNotFound {
		t.Errorf("load of a deleted process: %v, want ErrNotFound", err)
	}
	if n := dataRows(t, s, "../x"); n != 0 {
		t.Errorf("a late write stored %d data rows", n)
	}
	// The data is kept, unchanged by the late writes, and comes back with the process.
	if err := s.UndeleteProcess(a); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.LoadData(a); !reflect.DeepEqual(got, map[string]string{"x": "a", "y": "a3"}) {
		t.Errorf("a after undelete = %v", got)
	}
	if got, _ := s.LoadData(b); !reflect.DeepEqual(got, map[string]string{"x": "b"}) {
		t.Errorf("b = %v", got)
	}
	if err := s.ReplaceData(b, nil); err != nil {
		t.Fatal(err)
	}
	if got, err := s.LoadData(b); err != nil || got == nil || len(got) != 0 {
		t.Errorf("b after replace with nothing = %v (%v), want an empty map", got, err)
	}
}

// Concurrent runs each write their own keys: none may be lost and none may fail with SQLITE_BUSY.
func TestMergeDataTwoProcessesConcurrent(t *testing.T) {
	s := newStore(t, nil)
	ids := []string{saveProcess(t, s, plainXML), saveProcess(t, s, plainXML)}
	const workers, keys = 16, 10
	var wg sync.WaitGroup
	for w := range workers {
		wg.Go(func() {
			for k := range keys {
				key := fmt.Sprintf("w%d-k%d", w, k)
				if err := s.MergeData(ids[w%2], map[string]string{key: key}); err != nil {
					t.Error(err)
				}
				if _, err := s.LoadData(ids[w%2]); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
	for i, id := range ids {
		got, err := s.LoadData(id)
		if err != nil || len(got) != workers/2*keys {
			t.Errorf("process %d has %d keys (%v), want %d", i, len(got), err, workers/2*keys)
		}
		for w := i; w < workers; w += 2 {
			if key := fmt.Sprintf("w%d-k%d", w, keys-1); got[key] != key {
				t.Errorf("process %d: %s = %q", i, key, got[key])
			}
		}
	}
}

func TestListRunsNewestFirst(t *testing.T) {
	s := newStore(t, nil)
	for i := range maxRunsListed + 2 {
		for _, p := range []string{"p1", "p2"} {
			if err := s.SaveRun(&Run{ID: fmt.Sprintf("%04d-%s", i, p), ProcessID: p, Status: "ok"}); err != nil {
				t.Fatal(err)
			}
		}
	}
	all, err := s.ListRuns("")
	if err != nil || len(all) != maxAllRunsListed || all[0].ID != "0101-p2" || all[1].ID != "0101-p1" {
		t.Errorf("all runs: %d, first %+v (%v)", len(all), all[:min(2, len(all))], err)
	}
	one, err := s.ListRuns("p1")
	if err != nil || len(one) != maxRunsListed || one[0].ID != "0101-p1" || one[1].ID != "0100-p1" || one[99].ID != "0002-p1" {
		t.Errorf("runs of p1: %d (%v)", len(one), err)
	}
	if err := s.SaveRun(&Run{ID: "0101-p1", ProcessID: "p1", Status: "failed"}); err != nil { // saved again: replaced
		t.Fatal(err)
	}
	if r, err := s.GetRun("0101-p1"); err != nil || r.Status != "failed" {
		t.Errorf("run saved twice = %+v (%v)", r, err)
	}
	if err := s.SaveRun(&Run{ID: "../x"}); err != ErrNotFound {
		t.Errorf("save with an invalid id: %v, want ErrNotFound", err)
	}
	if _, err := s.GetRun("9999-none"); err != ErrNotFound {
		t.Errorf("unknown run: %v, want ErrNotFound", err)
	}
}

func TestRunIndexDuration(t *testing.T) {
	s := newStore(t, nil)
	for _, r := range []*Run{
		{ID: "1-a", ProcessID: "p1", Status: "ok", Steps: []Step{{NodeID: "c1", DurationMs: 100}, {NodeID: "c1/start", DurationMs: 60},
			{NodeID: "c1/c2/x", DurationMs: 30}, {NodeID: "stop", DurationMs: 5}}},
		{ID: "2-b", ProcessID: "p2", Status: "failed", Steps: []Step{{NodeID: "start", DurationMs: 7}}},
	} {
		if err := s.SaveRun(r); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.RunIndex()
	want := map[string]RunSummary{"1-a": {ID: "1-a", ProcessID: "p1", Status: "ok", DurationMs: 105},
		"2-b": {ID: "2-b", ProcessID: "p2", Status: "failed", DurationMs: 7}}
	if err != nil || len(got) != 2 || got[0] != want[got[0].ID] || got[1] != want[got[1].ID] {
		t.Errorf("index = %+v, %v", got, err)
	}
}
