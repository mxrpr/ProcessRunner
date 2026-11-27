package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

var ErrNotFound = errors.New("not found")

// idRe guards every id that becomes part of a file name (no path traversal).
var idRe = regexp.MustCompile(`^[a-z0-9-]{1,64}$`)

const (
	maxRunsListed    = 100 // runs of one process
	maxAllRunsListed = 50  // runs across all processes
	runIndexTTL      = 10 * time.Second
)

type Process struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	XML  string `json:"xml"`
	// SavedBy is the user who last saved the process (set by the API, not by the client); scheduled runs
	// run as this user.
	SavedBy string `json:"savedBy"`
}

// Store keeps everything as JSON files under one directory, plus the in-memory list of active runs.
type Store struct {
	dir    string
	mu     sync.Mutex // process create/update/delete; taken before dataMu
	dataMu sync.Mutex // pdata/*.json read-modify-write, shared by all runs
	secMu  sync.Mutex // secrets.json read-modify-write
	logMu  sync.Mutex // logs/*.log append and rotation, shared by all runs; taken after dataMu
	active activeRuns
	// procGen counts process creates, updates and deletes, so the scheduler knows when to read them again.
	procGen atomic.Int64

	logFailing atomic.Bool // a process log write failed and was reported; see logWriter

	runsMu   sync.Mutex // runIndex cache
	runsGen  atomic.Int64
	runsAt   time.Time
	runsSeen int64 // runsGen the cache was built from
	runs     []RunSummary
}

// Secret is a password or API key that the engine sends only to Host
// (a host:port, or a base URL), so a process edited by an editor cannot redirect it.
type Secret struct {
	Value string `json:"value"`
	Host  string `json:"host"`
}

func NewStore(dir string) (*Store, error) {
	for _, d := range []string{"processes", "runs", "pdata", "logs"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o700); err != nil {
			return nil, err
		}
	}
	s := &Store{dir: dir}
	return s, s.migrateData()
}

// migrateData copies the old global data.json into every process that has no data file yet,
// then renames it to data.json.migrated. A crash in between is repaired by the next start:
// processes already copied have a file and are skipped.
func (s *Store) migrateData() error {
	old := filepath.Join(s.dir, "data.json")
	m, err := loadMap(old)
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("migrate data: %w", err)
	}
	entries, err := os.ReadDir(filepath.Join(s.dir, "processes"))
	if err != nil {
		return fmt.Errorf("migrate data: %w", err)
	}
	n := 0
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || !idRe.MatchString(id) {
			continue
		}
		path := filepath.Join(s.dir, "pdata", id+".json")
		if _, err := os.Stat(path); err == nil {
			continue
		} else if !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("migrate data: %w", err)
		}
		if err := writeFileAtomic(path, m); err != nil {
			return fmt.Errorf("migrate data: %w", err)
		}
		n++
	}
	if err := os.Rename(old, old+".migrated"); err != nil {
		return fmt.Errorf("migrate data: %w", err)
	}
	slog.Info("migrated data.json into the processes without data; renamed it to data.json.migrated", "keys", len(m), "processes", n)
	return nil
}

func randHex(n int) string {
	b := make([]byte, n)
	rand.Read(b) // crypto/rand.Read never returns an error since Go 1.24
	return hex.EncodeToString(b)
}

// writeFileAtomic replaces path in one step so readers and crashes never see a half-written file.
func writeFileAtomic(path string, v any) error {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name()) // no-op after a successful rename
	if _, err := f.Write(b); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func readJSONFile(path string, v any) error {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if err := json.Unmarshal(b, v); err != nil {
		return fmt.Errorf("%s: %w", filepath.Base(path), err)
	}
	return nil
}

func (s *Store) file(kind, id string) (string, error) {
	if !idRe.MatchString(id) {
		return "", ErrNotFound
	}
	return filepath.Join(s.dir, kind, id+".json"), nil
}

func (s *Store) GetProcess(id string) (Process, error) {
	var p Process
	path, err := s.file("processes", id)
	if err == nil {
		err = readJSONFile(path, &p)
	}
	return p, err
}

// ListProcesses returns id and name only, sorted by name.
func (s *Store) ListProcesses() ([]Process, error) {
	entries, err := os.ReadDir(filepath.Join(s.dir, "processes"))
	if err != nil {
		return nil, err
	}
	list := []Process{}
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || !idRe.MatchString(id) {
			continue
		}
		p, err := s.GetProcess(id)
		if errors.Is(err, ErrNotFound) { // deleted meanwhile
			continue
		}
		if err != nil {
			return nil, err
		}
		list = append(list, Process{ID: p.ID, Name: p.Name})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	return list, nil
}

func (s *Store) CreateProcess(name, xml, savedBy string) (Process, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	defer s.procGen.Add(1)
	p := Process{ID: randHex(8), Name: name, XML: xml, SavedBy: savedBy}
	path, _ := s.file("processes", p.ID)
	return p, writeFileAtomic(path, p)
}

func (s *Store) UpdateProcess(p Process) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	path, err := s.file("processes", p.ID)
	if err != nil {
		return err
	}
	if _, err := os.Stat(path); err != nil {
		return ErrNotFound
	}
	defer s.procGen.Add(1)
	return writeFileAtomic(path, p)
}

// DeleteProcess removes the process, its data and its log files. dataMu is held so no data write
// recreates the data file in between (data writes check that the process exists).
func (s *Store) DeleteProcess(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dataMu.Lock()
	defer s.dataMu.Unlock()
	path, err := s.file("processes", id)
	if err != nil {
		return err
	}
	defer s.procGen.Add(1)
	err = os.Remove(path)
	if errors.Is(err, os.ErrNotExist) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if err := os.Remove(filepath.Join(s.dir, "pdata", id+".json")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return s.removeLogs(id)
}

// NewRunID sorts by time when compared as strings (fixed 19-digit nanoseconds until 2286).
func NewRunID() string {
	return fmt.Sprintf("%d-%s", time.Now().UnixNano(), randHex(4))
}

func (s *Store) SaveRun(r *Run) error {
	path, err := s.file("runs", r.ID)
	if err != nil {
		return err
	}
	defer s.runsGen.Add(1) // invalidates the runIndex cache
	return writeFileAtomic(path, r)
}

func (s *Store) GetRun(id string) (*Run, error) {
	var r Run
	path, err := s.file("runs", id)
	if err == nil {
		err = readJSONFile(path, &r)
	}
	return &r, err
}

// ListRuns returns the newest maxRunsListed runs of one process, or with processID "" the newest
// maxAllRunsListed runs of all processes, newest first.
// shortcut: scans every run file of all processes; keep a per-process index if runs/ grows past ~10k files.
func (s *Store) ListRuns(processID string) ([]*Run, error) {
	limit := maxRunsListed
	if processID == "" {
		limit = maxAllRunsListed
	}
	entries, err := os.ReadDir(filepath.Join(s.dir, "runs"))
	if err != nil {
		return nil, err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() > entries[j].Name() })
	list := []*Run{}
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || !idRe.MatchString(id) {
			continue
		}
		r, err := s.GetRun(id)
		if err != nil {
			return nil, err
		}
		if processID == "" || r.ProcessID == processID {
			list = append(list, r)
			if len(list) == limit {
				break
			}
		}
	}
	return list, nil
}

// RunSummary is what the dashboard and the stats need of a run.
type RunSummary struct {
	ID         string    `json:"id"`
	ProcessID  string    `json:"-"`
	Status     string    `json:"status"`
	StartedAt  time.Time `json:"startedAt"`
	DurationMs int64     `json:"-"`
}

// RunIndex returns a summary of every run, in no particular order; callers must not modify the slice.
// SaveRun invalidates the cache.
// shortcut: reads every run file (up to once per runIndexTTL, and after each new run); keep an index file
// updated by SaveRun if runs/ grows past ~10k files.
func (s *Store) RunIndex() ([]RunSummary, error) {
	s.runsMu.Lock()
	defer s.runsMu.Unlock()
	gen := s.runsGen.Load() // read before the scan: a run saved during the scan makes the next call rescan
	if s.runs != nil && s.runsSeen == gen && time.Since(s.runsAt) < runIndexTTL {
		return s.runs, nil
	}
	entries, err := os.ReadDir(filepath.Join(s.dir, "runs"))
	if err != nil {
		return nil, err
	}
	list := []RunSummary{}
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || !idRe.MatchString(id) {
			continue
		}
		r, err := s.GetRun(id)
		if err != nil {
			return nil, err
		}
		sum := RunSummary{ID: r.ID, ProcessID: r.ProcessID, Status: r.Status, StartedAt: r.StartedAt}
		for _, st := range r.Steps {
			if !strings.Contains(st.NodeID, "/") { // a call step's duration already holds its nested steps
				sum.DurationMs += st.DurationMs
			}
		}
		list = append(list, sum)
	}
	s.runs, s.runsAt, s.runsSeen = list, time.Now(), gen
	return list, nil
}

// loadMap reads a flat string map; a missing file is ErrNotFound, "null" is an empty map.
func loadMap(path string) (map[string]string, error) {
	var m map[string]string
	if err := readJSONFile(path, &m); err != nil {
		return nil, err
	}
	if m == nil {
		m = map[string]string{}
	}
	return m, nil
}

// dataFile returns the data file of process id, or ErrNotFound when the process does not exist.
// Callers hold dataMu (logMu for logFile), so a deleted process cannot get its file back.
func (s *Store) dataFile(id string) (string, error) {
	path, err := s.file("processes", id)
	if err != nil {
		return "", err
	}
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return "", ErrNotFound
	} else if err != nil {
		return "", err
	}
	return filepath.Join(s.dir, "pdata", id+".json"), nil
}

// loadData returns the data of process id; a process without a data file has empty data.
func (s *Store) loadData(id string) (string, map[string]string, error) {
	path, err := s.dataFile(id)
	if err != nil {
		return "", nil, err
	}
	m, err := loadMap(path)
	if errors.Is(err, ErrNotFound) {
		return path, map[string]string{}, nil
	}
	return path, m, err
}

func (s *Store) LoadData(id string) (map[string]string, error) {
	s.dataMu.Lock()
	defer s.dataMu.Unlock()
	_, m, err := s.loadData(id)
	return m, err
}

func (s *Store) ReplaceData(id string, m map[string]string) error {
	s.dataMu.Lock()
	defer s.dataMu.Unlock()
	path, err := s.dataFile(id)
	if err != nil {
		return err
	}
	return writeFileAtomic(path, m)
}

// MergeData re-reads the data of process id under the lock, so concurrent runs keep each other's writes.
func (s *Store) MergeData(id string, kv map[string]string) error {
	s.dataMu.Lock()
	defer s.dataMu.Unlock()
	path, m, err := s.loadData(id)
	if err != nil {
		return err
	}
	maps.Copy(m, kv)
	return writeFileAtomic(path, m)
}

func (s *Store) LoadUsers() ([]User, error) {
	var u []User
	err := readJSONFile(filepath.Join(s.dir, "users.json"), &u)
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	return u, err
}

func (s *Store) SaveUsers(u []User) error {
	return writeFileAtomic(filepath.Join(s.dir, "users.json"), u)
}

func (s *Store) loadSecrets() (map[string]Secret, error) {
	var m map[string]Secret
	err := readJSONFile(filepath.Join(s.dir, "secrets.json"), &m)
	if m == nil && (err == nil || errors.Is(err, ErrNotFound)) { // no file, or "null"
		return map[string]Secret{}, nil
	}
	return m, err
}

func (s *Store) LoadSecrets() (map[string]Secret, error) {
	s.secMu.Lock()
	defer s.secMu.Unlock()
	return s.loadSecrets()
}

// PutSecret adds or replaces one secret; the name is validated by the API layer.
func (s *Store) PutSecret(name string, sec Secret) error {
	s.secMu.Lock()
	defer s.secMu.Unlock()
	m, err := s.loadSecrets()
	if err != nil {
		return err
	}
	m[name] = sec
	return writeFileAtomic(filepath.Join(s.dir, "secrets.json"), m)
}

func (s *Store) DeleteSecret(name string) error {
	s.secMu.Lock()
	defer s.secMu.Unlock()
	m, err := s.loadSecrets()
	if err != nil {
		return err
	}
	if _, ok := m[name]; !ok {
		return ErrNotFound
	}
	delete(m, name)
	return writeFileAtomic(filepath.Join(s.dir, "secrets.json"), m)
}
