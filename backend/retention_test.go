package main

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// insertRuns stores runs of process pid with the ids <start time in ns>-<i>, one per start in at.
func insertRuns(t *testing.T, s *Store, pid, status string, at ...time.Time) {
	t.Helper()
	err := inTx(s.db, func(tx *sql.Tx) error {
		for i, a := range at {
			r := &Run{ID: fmt.Sprintf("%d-%s%04d", a.UnixNano(), pid, i), ProcessID: pid, Status: status, StartedAt: a}
			row, err := runRow(r.ID, r)
			if err == nil {
				_, err = tx.Exec(`INSERT INTO runs`+runCols, row...)
			}
			if err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func runCount(t *testing.T, s *Store, where string) int {
	t.Helper()
	var n int
	if err := s.db.QueryRow(`SELECT count(*) FROM runs WHERE ` + where).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// P-M1: DeleteRunsBefore deletes in batches until no old run is left, and keeps the runs still running and
// the newer ones, of every process.
func TestDeleteRunsBeforeBatches(t *testing.T) {
	s := newStore(t, nil)
	now := time.Now()
	var old []time.Time
	for i := range 1200 { // more than two batches of pruneBatch
		old = append(old, now.Add(-time.Duration(40*24*60+i)*time.Minute))
	}
	insertRuns(t, s, "pa", "ok", old[:700]...)
	insertRuns(t, s, "pb", "failed", old[700:]...)
	insertRuns(t, s, "pa", "running", now.AddDate(0, 0, -50))
	insertRuns(t, s, "pa", "ok", now.AddDate(0, 0, -29), now)
	insertRuns(t, s, "pb", "ok", now.Add(-time.Hour))

	n, err := s.DeleteRunsBefore(context.Background(), now.AddDate(0, 0, -30))
	if err != nil || n != 1200 {
		t.Fatalf("deleted %d (%v), want 1200", n, err)
	}
	if got := runCount(t, s, "1"); got != 4 {
		t.Errorf("%d runs left, want 4", got)
	}
	if got := runCount(t, s, "status = 'running'"); got != 1 {
		t.Errorf("%d running runs left, want the old one", got)
	}
	if n, err := s.DeleteRunsBefore(context.Background(), now.AddDate(0, 0, -30)); err != nil || n != 0 {
		t.Errorf("second pass deleted %d (%v), want 0", n, err)
	}
}

// P-M1: the scheduler prunes once per pruneEvery, only when runRetentionDays is set, and also deletes the
// process log files not written to within the window.
func TestSchedulerPrunesOldRuns(t *testing.T) {
	e := newAPI(t)
	now := time.Now()
	logs := filepath.Join(e.s.dir, "logs")
	for name, age := range map[string]time.Duration{"aa.log": 0, "aa.log.1": 40 * 24 * time.Hour, "bb.log": 31 * 24 * time.Hour} {
		path := filepath.Join(logs, name)
		if err := os.WriteFile(path, []byte("x\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, now.Add(-age), now.Add(-age)); err != nil {
			t.Fatal(err)
		}
	}
	insertRuns(t, e.s, "pa", "ok", now.AddDate(0, 0, -31), now.AddDate(0, 0, -1))
	tick := func(at time.Time) {
		e.sched.tick(context.Background(), at)
		e.sched.wg.Wait()
	}

	tick(now) // not set: kept forever
	if got := runCount(t, e.s, "1"); got != 2 {
		t.Fatalf("without runRetentionDays %d runs left, want 2", got)
	}
	setGlobal(t, e.s, map[string]string{"runRetentionDays": "30"})
	tick(now.Add(time.Minute)) // within the hour of the last prune: nothing
	if got := runCount(t, e.s, "1"); got != 2 {
		t.Fatalf("a minute later %d runs left, want 2", got)
	}
	tick(now.Add(pruneEvery))
	if got := runCount(t, e.s, "1"); got != 1 {
		t.Errorf("after an hour %d runs left, want 1", got)
	}
	entries, err := os.ReadDir(logs)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, en := range entries {
		names = append(names, en.Name())
	}
	if !slices.Equal(names, []string{"aa.log"}) {
		t.Errorf("log files left = %v, want [aa.log]", names)
	}
}

func TestRunRetentionDaysSetting(t *testing.T) {
	for v, ok := range map[string]bool{"": true, "0": true, "30": true, "36500": true, "-1": false, "36501": false, "7d": false} {
		err := checkGlobalSettings(map[string]string{"runRetentionDays": v})
		if (err == nil) != ok {
			t.Errorf("runRetentionDays %q: %v", v, err)
		}
	}
}
