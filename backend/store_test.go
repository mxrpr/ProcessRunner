package main

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestMigrateGlobalData(t *testing.T) {
	dir := t.TempDir()
	s, err := NewStore(dir) // no data.json: nothing to migrate
	if err != nil {
		t.Fatal(err)
	}
	a := saveProcess(t, s, plainXML)
	b := saveProcess(t, s, plainXML)
	if err := s.ReplaceData(b, map[string]string{"own": "b"}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "data.json"), []byte(`{"g":"1","h":"2"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if s, err = NewStore(dir); err != nil {
		t.Fatal(err)
	}
	check := func(when string, wantA map[string]string) {
		t.Helper()
		for id, want := range map[string]map[string]string{a: wantA, b: {"own": "b"}} {
			if got, err := s.LoadData(id); err != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("%s: data of %s = %v (%v), want %v", when, id, got, err, want)
			}
		}
		if _, err := os.Stat(filepath.Join(dir, "data.json")); !os.IsNotExist(err) {
			t.Errorf("%s: data.json still there (%v)", when, err)
		}
		if b, err := os.ReadFile(filepath.Join(dir, "data.json.migrated")); err != nil || string(b) != `{"g":"1","h":"2"}` {
			t.Errorf("%s: data.json.migrated = %q (%v)", when, b, err)
		}
	}
	check("first start", map[string]string{"g": "1", "h": "2"})

	if err := s.ReplaceData(a, map[string]string{"changed": "yes"}); err != nil {
		t.Fatal(err)
	}
	if s, err = NewStore(dir); err != nil {
		t.Fatal(err)
	}
	check("second start", map[string]string{"changed": "yes"})
}

func TestDataBelongsToItsProcess(t *testing.T) {
	s := newStore(t, nil)
	a := saveProcess(t, s, plainXML)
	b := saveProcess(t, s, plainXML)
	if err := s.MergeData(a, map[string]string{"x": "a"}); err != nil {
		t.Fatal(err)
	}
	if err := s.MergeData(b, map[string]string{"x": "b"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.LoadData(a); !reflect.DeepEqual(got, map[string]string{"x": "a"}) {
		t.Errorf("a = %v", got)
	}
	if err := s.DeleteProcess(a); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(s.dir, "pdata", a+".json")); !os.IsNotExist(err) {
		t.Errorf("data file of a deleted process: %v", err)
	}
	if err := s.MergeData(a, map[string]string{"x": "late"}); err != ErrNotFound {
		t.Errorf("write to deleted process: %v, want ErrNotFound", err)
	}
	if _, err := os.Stat(filepath.Join(s.dir, "pdata", a+".json")); !os.IsNotExist(err) {
		t.Errorf("a late write recreated the data file: %v", err)
	}
	if got, _ := s.LoadData(b); !reflect.DeepEqual(got, map[string]string{"x": "b"}) {
		t.Errorf("b = %v", got)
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
