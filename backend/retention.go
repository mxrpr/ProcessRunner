package main

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const (
	// pruneEvery is how often the scheduler deletes the runs and process logs older than runRetentionDays.
	pruneEvery = time.Hour
	// pruneBatch is how many runs one DELETE removes. With secure_delete each statement overwrites what it
	// frees, and the one connection serves the other requests between the statements.
	pruneBatch = 500
	// maxRetentionDays is the largest runRetentionDays (100 years).
	maxRetentionDays = 36500
)

// prune deletes the runs and process log files older than the global setting runRetentionDays, as of now.
// Without the setting (or 0) it keeps everything: nothing is deleted unless an admin chose a window.
func (sc *scheduler) prune(ctx context.Context, now time.Time) {
	settings, err := sc.s.LoadSettings()
	if err != nil {
		slog.Error("retention: load settings", "err", err)
		return
	}
	days, _ := strconv.Atoi(settings["runRetentionDays"]) // checked on save; "" is 0
	if days <= 0 {
		return
	}
	cutoff := now.AddDate(0, 0, -days)
	runs, err := sc.s.DeleteRunsBefore(ctx, cutoff)
	if err != nil && ctx.Err() == nil { // a stop ends the loop: the next start goes on
		slog.Error("retention: delete old runs", "deleted", runs, "err", err)
	}
	logs, lerr := sc.s.PruneLogs(cutoff)
	if lerr != nil {
		slog.Error("retention: delete old process logs", "deleted", logs, "err", lerr)
	}
	if runs > 0 || logs > 0 {
		slog.Info("retention: deleted old runs and process logs", "runs", runs, "logFiles", logs, "days", days)
	}
}

// DeleteRunsBefore deletes the runs started before cutoff, pruneBatch at a time, until none is left or ctx
// ends, and returns how many it deleted. "Started" is the time in the run id, as in RunStats, so each
// statement reads a range of the primary key. Runs still running are kept, whatever their age.
func (s *Store) DeleteRunsBefore(ctx context.Context, cutoff time.Time) (int64, error) {
	before := strconv.FormatInt(cutoff.UnixNano(), 10)
	var total int64
	for {
		res, err := s.db.ExecContext(ctx, `DELETE FROM runs WHERE id IN
			(SELECT id FROM runs WHERE id < ? AND status != 'running' LIMIT ?)`, before, pruneBatch)
		if err != nil {
			return total, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return total, err
		}
		total += n
		if n < pruneBatch {
			return total, nil
		}
	}
}

// PruneLogs deletes the process log files (<id>.log and <id>.log.1) last written before cutoff, and returns
// how many. It holds logMu, so it never deletes a file while a line is appended to it.
func (s *Store) PruneLogs(cutoff time.Time) (int, error) {
	dir := filepath.Join(s.dir, "logs")
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, err
	}
	s.logMu.Lock()
	defer s.logMu.Unlock()
	n := 0
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".log") && !strings.HasSuffix(name, ".log.1") {
			continue
		}
		info, err := e.Info() // read now, under logMu: an append since ReadDir counts
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return n, err
		}
		if !info.Mode().IsRegular() || !info.ModTime().Before(cutoff) {
			continue
		}
		if err := os.Remove(filepath.Join(dir, name)); err != nil {
			return n, err
		}
		n++
	}
	return n, nil
}
