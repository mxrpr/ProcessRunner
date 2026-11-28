package main

import (
	"bytes"
	"cmp"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
)

// maxLogSize is the size at which a process log is renamed to <id>.log.1; tests shrink it.
var maxLogSize int64 = 5 << 20

const maxLogStderr = 1 << 10 // bytes of run_bash_ps stderr in a process log warning

var logLevels = map[string]slog.Level{"debug": slog.LevelDebug, "info": slog.LevelInfo, "warn": slog.LevelWarn, "error": slog.LevelError}

// processLogger returns the logger of process id for one run, as set by the logEnabled and logLevel
// of settings (the process's merged with the global ones, both validated when saved). Every line carries run=<runID>.
// The process is looked up once here, not per line: a line must not wait for the database under logMu. A run
// of a process deleted after this point keeps writing to its log, which is kept with the process.
func processLogger(s *Store, id, runID string, settings map[string]string) *slog.Logger {
	if settings["logEnabled"] == "false" {
		return slog.New(slog.DiscardHandler)
	}
	if err := processExists(s.db, id); err != nil {
		if !errors.Is(err, ErrNotFound) {
			slog.Error("process log: look up the process", "process", id, "err", err)
		}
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
	if err := w.s.appendLog(w.id, p); err != nil {
		if !w.s.logFailing.Swap(true) { // report once until a write succeeds again, not on every line
			slog.Error("write process log", "process", w.id, "err", err)
		}
		return 0, err
	}
	w.s.logFailing.Store(false)
	return len(p), nil
}

// logPath returns the current log file of process id; ErrNotFound when id is not a valid id (the id becomes
// part of the path). It does not check that the process exists.
func (s *Store) logPath(id string) (string, error) {
	if !idRe.MatchString(id) {
		return "", ErrNotFound
	}
	return filepath.Join(s.dir, "logs", id+".log"), nil
}

// appendLog appends line to the log of process id; when that would make the file larger than
// maxLogSize, the file is first renamed to .log.1 (replacing the old one).
// logMu makes concurrent runs append whole lines and rotate once.
func (s *Store) appendLog(id string, line []byte) error {
	path, err := s.logPath(id)
	if err != nil {
		return err
	}
	s.logMu.Lock()
	defer s.logMu.Unlock()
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

// tailChunk is how much of the end of a log LogTail reads first; it doubles until it holds the lines.
const tailChunk = 64 << 10

// LogTail returns the last n lines of the current log of process id; none when there is no log yet.
// It does not take logMu: a rotation renames the file, so the open file stays whole, and a line that is
// still being appended (no newline yet) is left out. It reads from the end, at most twice the bytes the
// lines take, or the whole file (at most maxLogSize plus one line).
func (s *Store) LogTail(id string, n int) ([]string, error) {
	if err := processExists(s.db, id); err != nil {
		return nil, err
	}
	path, err := s.logPath(id)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return []string{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return nil, err
	}
	for size := int64(tailChunk); ; size *= 2 {
		off := max(0, st.Size()-size)
		b := make([]byte, st.Size()-off)
		if _, err := f.ReadAt(b, off); err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
		// n+1 newlines: the one before the first of the n lines, so that line is whole.
		if off == 0 || bytes.Count(b, []byte("\n")) > n {
			return lastLines(b, off > 0, n), nil
		}
	}
}

// lastLines returns the last n whole lines of b, without a last line that has no newline yet; cut tells that
// b starts inside a line, which is then left out too.
func lastLines(b []byte, cut bool, n int) []string {
	b = b[:bytes.LastIndexByte(b, '\n')+1]
	if len(b) == 0 {
		return []string{}
	}
	lines := strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
	if cut {
		lines = lines[1:]
	}
	return lines[max(0, len(lines)-n):]
}
