package main

import (
	"cmp"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
)

// maxLogSize is the size at which a process log is renamed to <id>.log.1; tests shrink it.
var maxLogSize int64 = 5 << 20

const maxLogStderr = 1 << 10 // bytes of run_bash_ps stderr in a process log warning

var logLevels = map[string]slog.Level{"debug": slog.LevelDebug, "info": slog.LevelInfo, "warn": slog.LevelWarn, "error": slog.LevelError}

// processLogger returns the logger of process id for one run, as set by its logEnabled and logLevel
// settings (validated by parseBPMN). Every line carries run=<runID>.
func processLogger(s *Store, id, runID string, settings map[string]string) *slog.Logger {
	if settings["logEnabled"] == "false" {
		return slog.New(slog.DiscardHandler)
	}
	h := slog.NewTextHandler(logWriter{s, id}, &slog.HandlerOptions{Level: logLevels[cmp.Or(settings["logLevel"], "info")]})
	return slog.New(h).With("run", runID)
}

// logWriter appends each slog record (one line) to the log of process id.
type logWriter struct {
	s  *Store
	id string
}

func (w logWriter) Write(p []byte) (int, error) {
	err := w.s.appendLog(w.id, p)
	if errors.Is(err, ErrNotFound) { // the process was deleted during the run: drop the line
		return len(p), nil
	}
	if err != nil {
		if !w.s.logFailing.Swap(true) { // report once until a write succeeds again, not on every line
			slog.Error("write process log", "process", w.id, "err", err)
		}
		return 0, err
	}
	w.s.logFailing.Store(false)
	return len(p), nil
}

// logFile returns the current log file of process id, or ErrNotFound when the process does not exist.
func (s *Store) logFile(id string) (string, error) {
	if _, err := s.dataFile(id); err != nil {
		return "", err
	}
	return filepath.Join(s.dir, "logs", id+".log"), nil
}

// appendLog appends line to the log of process id; when that would make the file larger than
// maxLogSize, the file is first renamed to .log.1 (replacing the old one).
// logMu makes concurrent runs append whole lines and rotate once, and keeps DeleteProcess from
// racing a write that would recreate the file.
func (s *Store) appendLog(id string, line []byte) error {
	s.logMu.Lock()
	defer s.logMu.Unlock()
	path, err := s.logFile(id)
	if err != nil {
		return err
	}
	st, err := os.Stat(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err == nil && st.Size() > 0 && st.Size()+int64(len(line)) > maxLogSize {
		if err := os.Rename(path, path+".1"); err != nil {
			return err
		}
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(line)
	return errors.Join(err, f.Close())
}

// LogTail returns the last n lines of the current log of process id; none when there is no log yet.
// The file is at most maxLogSize plus one line, so reading it whole is bounded.
func (s *Store) LogTail(id string, n int) ([]string, error) {
	s.logMu.Lock()
	defer s.logMu.Unlock()
	path, err := s.logFile(id)
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) || len(b) == 0 {
		return []string{}, nil
	}
	if err != nil {
		return nil, err
	}
	lines := strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
	return lines[max(0, len(lines)-n):], nil
}

// removeLogs deletes the log files of process id. The caller has already removed the process,
// so under logMu no write can bring them back.
func (s *Store) removeLogs(id string) error {
	s.logMu.Lock()
	defer s.logMu.Unlock()
	path := filepath.Join(s.dir, "logs", id+".log")
	for _, p := range []string{path, path + ".1"} {
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}
