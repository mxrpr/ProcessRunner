package main

import (
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	_ "modernc.org/sqlite" // pure Go, so the Docker image keeps building with CGO_ENABLED=0
)

var ErrNotFound = errors.New("not found")

// idRe guards every id; process ids become part of a log file name (no path traversal).
var idRe = regexp.MustCompile(`^[a-z0-9-]{1,64}$`)

const (
	maxRunsListed    = 100 // runs of one process
	maxAllRunsListed = 50  // runs across all processes
)

type Process struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	XML  string `json:"xml"`
	// SavedBy is the user who last saved the process (set by the API, not by the client); scheduled and
	// webhook runs run as this user.
	SavedBy string `json:"savedBy"`
	// CurrentVersion is the number of the version that name, xml and savedBy are a copy of.
	CurrentVersion int `json:"currentVersion"`
	// SavedAt is when the current version was saved (RFC 3339, UTC); only GetProcess and WebhookProcess
	// fill it, for Auth.roleAt.
	SavedAt string `json:"-"`
}

// ProcessVersion is one saved state of a process; versions are only ever added, never changed.
type ProcessVersion struct {
	Version int    `json:"version"`
	Name    string `json:"name"`
	XML     string `json:"xml,omitempty"` // only in GetVersion: the list leaves it out
	SavedBy string `json:"savedBy"`
	SavedAt string `json:"savedAt"` // RFC 3339, UTC
	Note    string `json:"note"`
}

// DeletedProcess is a soft-deleted process, as the admin list shows it.
type DeletedProcess struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	DeletedAt string `json:"deletedAt"` // RFC 3339, UTC
}

// Store keeps everything in one SQLite database (DATA_DIR/runner.db), except the process logs, which are
// files under DATA_DIR/logs, the key of the secret values (SECRET_KEY or DATA_DIR/secret.key), and the list
// of active runs, which is in memory.
type Store struct {
	dir    string
	db     *sql.DB
	aead   cipher.AEAD // encrypts the secret values, see initSecrets
	logMu  sync.Mutex  // logs/*.log append and rotation, shared by all runs
	active activeRuns
	// procGen counts process creates, updates and deletes, so the scheduler knows when to read them again.
	procGen atomic.Int64

	logFailing atomic.Bool // a process log write failed and was reported; see logWriter
}

// Secret is a password or API key that the engine sends only to Host
// (a host:port, or a base URL), so a process edited by an editor cannot redirect it.
type Secret struct {
	Value string `json:"value"`
	Host  string `json:"host"`
}

// migrations are the schema steps in order; PRAGMA user_version counts the steps already applied.
// Never change a released step: append a new one.
var migrations = []string{`
CREATE TABLE processes(
	id       TEXT PRIMARY KEY,
	name     TEXT NOT NULL,
	xml      TEXT NOT NULL,
	saved_by TEXT NOT NULL
) STRICT;
CREATE TABLE process_data(
	process_id TEXT NOT NULL REFERENCES processes(id) ON DELETE CASCADE,
	key        TEXT NOT NULL,
	value      TEXT NOT NULL,
	PRIMARY KEY(process_id, key)
) STRICT, WITHOUT ROWID;
-- No foreign key on process_id: runs outlive their process.
-- started_at is RFC 3339 with the zone it was recorded in, so it does not sort; id does.
CREATE TABLE runs(
	id          TEXT PRIMARY KEY,
	process_id  TEXT NOT NULL,
	status      TEXT NOT NULL,
	started_at  TEXT NOT NULL,
	duration_ms INTEGER NOT NULL,
	run         TEXT NOT NULL -- the whole Run as JSON
) STRICT;
-- Serves ListRuns of one process, and holds every column RunIndex reads, so that scan skips the run JSON.
CREATE INDEX runs_summary ON runs(process_id, id, status, started_at, duration_ms);
CREATE TABLE users(
	username TEXT PRIMARY KEY,
	hash     TEXT NOT NULL,
	role     TEXT NOT NULL
) STRICT;
CREATE TABLE secrets(
	name  TEXT PRIMARY KEY,
	value TEXT NOT NULL,
	host  TEXT NOT NULL
) STRICT;
CREATE TABLE meta(
	key   TEXT PRIMARY KEY,
	value TEXT NOT NULL
) STRICT;
`, `
-- Every save of a process; processes keeps a copy of the current one (current_version), so reads need no join.
-- shortcut: versions are kept forever (no retention); add a cleanup when the table gets large.
CREATE TABLE process_versions(
	process_id TEXT NOT NULL REFERENCES processes(id),
	version    INTEGER NOT NULL,
	name       TEXT NOT NULL,
	xml        TEXT NOT NULL,
	saved_by   TEXT NOT NULL,
	saved_at   TEXT NOT NULL, -- RFC 3339, UTC
	note       TEXT NOT NULL,
	PRIMARY KEY(process_id, version)
) STRICT;
ALTER TABLE processes ADD COLUMN current_version INTEGER NOT NULL DEFAULT 0;
-- NULL: live. Set: soft-deleted at that time (RFC 3339, UTC); the process then counts as not found.
ALTER TABLE processes ADD COLUMN deleted_at TEXT;
INSERT INTO process_versions(process_id, version, name, xml, saved_by, saved_at, note)
	SELECT id, 1, name, xml, saved_by, strftime('%Y-%m-%dT%H:%M:%SZ', 'now'), '' FROM processes;
UPDATE processes SET current_version = 1;
`, `
-- The global settings (see globalSettings); a key that is not set has no row. Secrets are named, never stored here.
CREATE TABLE settings(
	key   TEXT PRIMARY KEY,
	value TEXT NOT NULL
) STRICT, WITHOUT ROWID;
-- Every change of a setting, written in the transaction of the change; rows are only ever added.
-- shortcut: kept forever (no retention); add a cleanup when the table gets large.
CREATE TABLE settings_history(
	id         INTEGER PRIMARY KEY,
	changed_at TEXT NOT NULL, -- RFC 3339, UTC
	changed_by TEXT NOT NULL,
	key        TEXT NOT NULL,
	old_value  TEXT NOT NULL, -- '' when the key was not set
	new_value  TEXT NOT NULL  -- '' when the key was unset
) STRICT;
`, `
-- The webhook URL of a process. Only the SHA-256 (hex) of its token is stored: the token is shown once when
-- it is created, and a copy of the database does not hold a URL that works.
CREATE TABLE webhooks(
	process_id TEXT PRIMARY KEY REFERENCES processes(id) ON DELETE CASCADE,
	token_hash TEXT NOT NULL UNIQUE,
	created_at TEXT NOT NULL, -- RFC 3339, UTC
	created_by TEXT NOT NULL
) STRICT, WITHOUT ROWID;
`, `
-- When the account was created (RFC 3339, UTC), see Auth.roleAt. '' for the users from before this step:
-- they count as older than everything saved under their name.
ALTER TABLE users ADD COLUMN created_at TEXT NOT NULL DEFAULT '';
`}

func NewStore(dir string) (*Store, error) {
	if err := os.MkdirAll(filepath.Join(dir, "logs"), 0o700); err != nil {
		return nil, err
	}
	db, err := openDB(filepath.Join(dir, "runner.db"))
	if err != nil {
		return nil, fmt.Errorf("open runner.db: %w", err)
	}
	s := &Store{dir: dir, db: db}
	// In this order: both imports store secrets, which needs the key, and the seed reads the imported settings.
	for _, step := range []func() error{s.initSecrets, s.importJSON, s.importEnv, s.seedOutboundAllow, s.failLeftoverRuns} {
		if err := step(); err != nil {
			db.Close()
			return nil, err
		}
	}
	return s, nil
}

// openDB opens (or creates, with mode 0600) the database at path and brings its schema up to date.
func openDB(path string) (*sql.DB, error) {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	// SQLite would create the file with mode 0644; its -wal and -shm files copy the mode of this file.
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	// The pragmas are in the DSN so that every connection gets them (foreign_keys is per connection).
	// synchronous=FULL syncs every commit, as the JSON files were: the import renames the old files only
	// after its commit, so a power loss must not undo that commit. WAL lets a backup read while runs write.
	// busy_timeout and immediate transactions make a write wait for another program's lock (sqlite3 .backup)
	// instead of failing with SQLITE_BUSY. secure_delete overwrites what a delete or update frees, so a
	// replaced secret value (and the plaintext one of older versions) does not stay in the file.
	q := url.Values{
		"_pragma": {"busy_timeout(5000)", "journal_mode(WAL)", "synchronous(FULL)", "foreign_keys(1)", "secure_delete(1)"},
		"_txlock": {"immediate"},
	}
	db, err := sql.Open("sqlite", (&url.URL{Scheme: "file", Path: path, RawQuery: q.Encode()}).String())
	if err != nil {
		return nil, err
	}
	// One connection: SQLite has one writer anyway, and the queue in database/sql never returns SQLITE_BUSY
	// to a run. Do not query s.db inside inTx or while rows are open: that would wait for itself.
	// shortcut: reads wait for writes too (each is well under a millisecond here); add a read-only pool
	// if a slow query ever holds up the runs.
	db.SetMaxOpenConns(1)
	if err := migrate(db, path); err != nil {
		db.Close()
		return nil, err
	}
	return db, nil
}

// migrate applies the pending schema steps to the database at path, after a copy of an existing one
// (see backupBeforeMigrate).
func migrate(db *sql.DB, path string) error {
	var v int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		return err
	}
	if v > len(migrations) {
		return fmt.Errorf("schema version %d is newer than this server knows (%d)", v, len(migrations))
	}
	if v > 0 && v < len(migrations) {
		if err := backupBeforeMigrate(db, path, v); err != nil {
			return err
		}
	}
	for ; v < len(migrations); v++ {
		err := inTx(db, func(tx *sql.Tx) error {
			_, err := tx.Exec(migrations[v] + fmt.Sprintf(`; PRAGMA user_version = %d`, v+1))
			return err
		})
		if err != nil {
			return fmt.Errorf("schema step %d: %w", v+1, err)
		}
	}
	return nil
}

// backupBeforeMigrate writes a copy of the database at path, of schema version v, to path.pre-v<v> (mode
// 0600), so that a rollback to the old server has a database it can open: the steps only go forward. An
// existing copy is kept as it is: it is the one from before the first try of this upgrade.
func backupBeforeMigrate(db *sql.DB, path string, v int) error {
	dst := fmt.Sprintf("%s.pre-v%d", path, v)
	// VACUUM INTO accepts an empty file, so it keeps this mode; O_EXCL tells whether a copy exists.
	f, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, os.ErrExist) {
		slog.Info("schema upgrade: keeping the existing copy of the database", "copy", dst)
		return nil
	}
	if err != nil {
		return fmt.Errorf("copy the database before the schema upgrade: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("copy the database before the schema upgrade: %w", err)
	}
	if _, err := db.Exec(`VACUUM INTO ?`, dst); err != nil {
		os.Remove(dst) // best effort: a partial copy must not be kept as the one from before the upgrade
		return fmt.Errorf("copy the database before the schema upgrade: %w", err)
	}
	slog.Info("schema upgrade: copied the database first", "copy", dst, "from", v, "to", len(migrations))
	return nil
}

// inTx runs fn in one transaction: all of its writes are kept, or none.
func inTx(db *sql.DB, fn func(tx *sql.Tx) error) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback() // no-op after Commit
	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// oldFiles are the files and directories of the JSON storage that was used before SQLite.
var oldFiles = []string{"processes", "pdata", "runs", "users.json", "secrets.json", "data.json"}

// importJSON moves the old JSON storage into the database, once. Everything is inserted in one
// transaction together with the json_import flag, so a failed import changes nothing and a committed one
// never runs again. Only then are the old files renamed to *.migrated (never deleted); after a crash in
// between, the next start sees the flag and only finishes the renames.
func (s *Store) importJSON() error {
	var done string
	err := s.db.QueryRow(`SELECT value FROM meta WHERE key = 'json_import'`).Scan(&done)
	if errors.Is(err, sql.ErrNoRows) {
		var counts []any // nil when there was nothing to import
		err = inTx(s.db, func(tx *sql.Tx) (err error) {
			counts, err = s.importTx(tx)
			return err
		})
		if err == nil && counts != nil {
			slog.Info("imported the old JSON files into runner.db; renaming them to *.migrated", counts...)
		}
	}
	if err != nil {
		return fmt.Errorf("import old JSON files: %w", err)
	}
	for _, name := range oldFiles {
		old := filepath.Join(s.dir, name)
		if _, err := os.Lstat(old); err != nil {
			continue
		}
		// os.Rename would replace an existing file, and that one may be the only copy of older data.
		_, err := os.Lstat(old + ".migrated")
		if err == nil {
			err = errors.New("the .migrated name is taken")
		} else {
			err = os.Rename(old, old+".migrated")
		}
		if err != nil {
			slog.Warn("old file not renamed; it is no longer read", "file", old, "err", err)
		}
	}
	return nil
}

// importTx inserts the content of oldFiles and the json_import flag, and returns the counts to log;
// with none of oldFiles present it does nothing. A file that cannot be read or parsed is an error naming it.
func (s *Store) importTx(tx *sql.Tx) ([]any, error) {
	found := false
	for _, name := range oldFiles {
		if _, err := os.Lstat(filepath.Join(s.dir, name)); err == nil {
			found = true
		} else if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
	}
	if !found {
		return nil, nil
	}
	old := func(elem ...string) string { return filepath.Join(append([]string{s.dir}, elem...)...) }

	// data.json was the data of all processes in older versions: it goes to every process without its own.
	global, err := loadMap(old("data.json"))
	if err != nil && !errors.Is(err, ErrNotFound) {
		return nil, err
	}
	procs, err := oldIDs(old("processes"))
	if err != nil {
		return nil, err
	}
	for _, id := range procs {
		var p Process
		if err := readJSONFile(old("processes", id+".json"), &p); err != nil {
			return nil, err
		}
		// A data file without a process is not imported: it was unreachable before, too.
		data, err := loadMap(old("pdata", id+".json"))
		if errors.Is(err, ErrNotFound) {
			data, err = global, nil
		}
		if err != nil {
			return nil, err
		}
		err = insertProcess(tx, Process{ID: id, Name: p.Name, XML: p.XML, SavedBy: p.SavedBy})
		if err == nil {
			err = putData(tx, id, data)
		}
		if err != nil {
			return nil, fmt.Errorf("process %s: %w", id, err)
		}
	}
	runs, err := oldIDs(old("runs"))
	if err != nil {
		return nil, err
	}
	for _, id := range runs {
		var r Run
		if err := readJSONFile(old("runs", id+".json"), &r); err != nil {
			return nil, err
		}
		row, err := runRow(id, &r)
		if err == nil {
			_, err = tx.Exec(`INSERT INTO runs`+runCols, row...)
		}
		if err != nil {
			return nil, fmt.Errorf("run %s: %w", id, err)
		}
	}
	var users []User
	if err := readJSONFile(old("users.json"), &users); err != nil && !errors.Is(err, ErrNotFound) {
		return nil, err
	}
	for _, u := range users {
		if _, err := tx.Exec(`INSERT INTO users(username, hash, role) VALUES(?, ?, ?)`, u.Username, u.Hash, u.Role); err != nil {
			return nil, fmt.Errorf("user %q of users.json: %w", u.Username, err)
		}
	}
	var secrets map[string]Secret
	if err := readJSONFile(old("secrets.json"), &secrets); err != nil && !errors.Is(err, ErrNotFound) {
		return nil, err
	}
	for name, sec := range secrets {
		if _, err := tx.Exec(`INSERT INTO secrets(name, value, host) VALUES(?, ?, ?)`, name, s.seal(name, sec.Value), sec.Host); err != nil {
			return nil, fmt.Errorf("secret %q of secrets.json: %w", name, err)
		}
	}
	if _, err := tx.Exec(`INSERT INTO meta(key, value) VALUES('json_import', ?)`, time.Now().UTC().Format(time.RFC3339)); err != nil {
		return nil, err
	}
	return []any{"processes", len(procs), "runs", len(runs), "users", len(users), "secrets", len(secrets),
		"dataJSONKeys", len(global)}, nil
}

// oldIDs returns the ids of the <id>.json files in dir; none when dir does not exist.
// Other files (leftover temporary files) were never read by the JSON storage either.
func oldIDs(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	var ids []string
	for _, e := range entries {
		if id, ok := strings.CutSuffix(e.Name(), ".json"); ok && idRe.MatchString(id) {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

func randHex(n int) string {
	b := make([]byte, n)
	rand.Read(b) // crypto/rand.Read never returns an error since Go 1.24
	return hex.EncodeToString(b)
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
		return fmt.Errorf("%s: %w", path, err)
	}
	return nil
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

// notFound turns "no row" into ErrNotFound.
func notFound(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

// changed returns ErrNotFound when the statement of res changed no row.
func changed(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n > 0 {
		return err
	}
	return ErrNotFound
}

// savedAtCol reads Process.SavedAt for the processes row p: one lookup in the primary key of process_versions.
const savedAtCol = `COALESCE((SELECT saved_at FROM process_versions v
	WHERE v.process_id = p.id AND v.version = p.current_version), '')`

func (s *Store) GetProcess(id string) (Process, error) {
	if !idRe.MatchString(id) {
		return Process{}, ErrNotFound
	}
	p := Process{ID: id}
	err := s.db.QueryRow(`SELECT p.name, p.xml, p.saved_by, p.current_version, `+savedAtCol+` FROM processes p
		WHERE p.id = ? AND p.deleted_at IS NULL`, id).
		Scan(&p.Name, &p.XML, &p.SavedBy, &p.CurrentVersion, &p.SavedAt)
	if err != nil {
		return Process{}, notFound(err)
	}
	return p, nil
}

// ListProcesses returns id and name of the live processes, sorted by name.
func (s *Store) ListProcesses() ([]Process, error) {
	rows, err := s.db.Query(`SELECT id, name FROM processes WHERE deleted_at IS NULL ORDER BY name, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []Process{}
	for rows.Next() {
		var p Process
		if err := rows.Scan(&p.ID, &p.Name); err != nil {
			return nil, err
		}
		list = append(list, p)
	}
	return list, rows.Err()
}

// nowUTC is the time stored in deleted_at and changed_at.
func nowUTC() string { return time.Now().UTC().Format(time.RFC3339) }

// nowNano is the time stored in saved_at and created_at (of users and webhooks), which Auth.roleAt compares:
// RFC 3339 with the nanoseconds, so that an account created in the second of a save is not taken for older.
func nowNano() string { return time.Now().UTC().Format("2006-01-02T15:04:05.000000000Z") }

// insertProcess stores the new process p and its version 1.
func insertProcess(tx *sql.Tx, p Process) error {
	_, err := tx.Exec(`INSERT INTO processes(id, name, xml, saved_by, current_version) VALUES(?, ?, ?, ?, 1)`,
		p.ID, p.Name, p.XML, p.SavedBy)
	if err == nil {
		err = insertVersion(tx, p.ID, 1, p, "")
	}
	return err
}

func insertVersion(tx *sql.Tx, id string, v int, p Process, note string) error {
	_, err := tx.Exec(`INSERT INTO process_versions(process_id, version, name, xml, saved_by, saved_at, note)
		VALUES(?, ?, ?, ?, ?, ?, ?)`, id, v, p.Name, p.XML, p.SavedBy, nowNano(), note)
	return err
}

func (s *Store) CreateProcess(name, xml, savedBy string) (Process, error) {
	defer s.procGen.Add(1)
	p := Process{ID: randHex(8), Name: name, XML: xml, SavedBy: savedBy, CurrentVersion: 1}
	return p, inTx(s.db, func(tx *sql.Tx) error { return insertProcess(tx, p) })
}

// UpdateProcess stores p (name, xml, savedBy) as the next version, with note, and returns the process as
// stored. A save of the same name and xml by the same user changes nothing and adds no version: the
// editor's "Save and run" saves every time. Another user's save of the same content is a new version,
// because scheduled runs run as the last saver.
func (s *Store) UpdateProcess(p Process, note string) (Process, error) {
	if !idRe.MatchString(p.ID) {
		return Process{}, ErrNotFound
	}
	defer s.procGen.Add(1)
	err := inTx(s.db, func(tx *sql.Tx) error {
		var cur Process
		err := tx.QueryRow(`SELECT name, xml, saved_by, current_version FROM processes WHERE id = ? AND deleted_at IS NULL`, p.ID).
			Scan(&cur.Name, &cur.XML, &cur.SavedBy, &cur.CurrentVersion)
		if err != nil {
			return notFound(err)
		}
		if cur.Name == p.Name && cur.XML == p.XML && cur.SavedBy == p.SavedBy {
			p.CurrentVersion = cur.CurrentVersion
			return nil
		}
		p.CurrentVersion = cur.CurrentVersion + 1
		if err := insertVersion(tx, p.ID, p.CurrentVersion, p, note); err != nil {
			return err
		}
		_, err = tx.Exec(`UPDATE processes SET name = ?, xml = ?, saved_by = ?, current_version = ? WHERE id = ?`,
			p.Name, p.XML, p.SavedBy, p.CurrentVersion, p.ID)
		return err
	})
	if err != nil {
		return Process{}, err
	}
	return p, nil
}

// ListVersions returns the versions of a live process without their xml, newest first.
// shortcut: returns every version (a few hundred bytes each); page it if a process gets thousands.
func (s *Store) ListVersions(id string) ([]ProcessVersion, error) {
	if err := processExists(s.db, id); err != nil {
		return nil, err
	}
	rows, err := s.db.Query(`SELECT version, name, saved_by, saved_at, note FROM process_versions
		WHERE process_id = ? ORDER BY version DESC`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []ProcessVersion{}
	for rows.Next() {
		var v ProcessVersion
		if err := rows.Scan(&v.Version, &v.Name, &v.SavedBy, &v.SavedAt, &v.Note); err != nil {
			return nil, err
		}
		list = append(list, v)
	}
	return list, rows.Err()
}

// GetVersion returns version v of a live process, with its xml.
func (s *Store) GetVersion(id string, v int) (ProcessVersion, error) {
	pv := ProcessVersion{Version: v}
	err := s.db.QueryRow(`SELECT v.name, v.xml, v.saved_by, v.saved_at, v.note FROM process_versions v
		JOIN processes p ON p.id = v.process_id WHERE p.id = ? AND p.deleted_at IS NULL AND v.version = ?`, id, v).
		Scan(&pv.Name, &pv.XML, &pv.SavedBy, &pv.SavedAt, &pv.Note)
	if err != nil {
		return ProcessVersion{}, notFound(err)
	}
	return pv, nil
}

// DeleteProcess soft-deletes the process: from then on it counts as not found (no run, schedule, data or
// log access), but its versions, data and log files are kept until UndeleteProcess.
func (s *Store) DeleteProcess(id string) error {
	if !idRe.MatchString(id) {
		return ErrNotFound
	}
	defer s.procGen.Add(1)
	return changed(s.db.Exec(`UPDATE processes SET deleted_at = ? WHERE id = ? AND deleted_at IS NULL`, nowUTC(), id))
}

// UndeleteProcess makes a soft-deleted process live again, with its data and logs.
func (s *Store) UndeleteProcess(id string) error {
	if !idRe.MatchString(id) {
		return ErrNotFound
	}
	defer s.procGen.Add(1)
	return changed(s.db.Exec(`UPDATE processes SET deleted_at = NULL WHERE id = ? AND deleted_at IS NOT NULL`, id))
}

// ListDeletedProcesses returns the soft-deleted processes, newest delete first.
func (s *Store) ListDeletedProcesses() ([]DeletedProcess, error) {
	rows, err := s.db.Query(`SELECT id, name, deleted_at FROM processes WHERE deleted_at IS NOT NULL ORDER BY deleted_at DESC, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []DeletedProcess{}
	for rows.Next() {
		var p DeletedProcess
		if err := rows.Scan(&p.ID, &p.Name, &p.DeletedAt); err != nil {
			return nil, err
		}
		list = append(list, p)
	}
	return list, rows.Err()
}

// serverStoppedMsg is the error of a run that was still running when the server stopped.
const serverStoppedMsg = "the server stopped during the run"

// failLeftoverRuns marks the runs that are stored as running as failed: no run is in progress before the
// server starts, so these were cut off by a stop or a crash. They keep duration 0: when they ended is not
// known. The subquery scans the runs_summary index (it holds status), not the run JSON: once per start.
func (s *Store) failLeftoverRuns() error {
	res, err := s.db.Exec(`UPDATE runs SET status = 'failed', run = json_set(run, '$.status', 'failed', '$.error', ?)
		WHERE id IN (SELECT id FROM runs WHERE status = 'running')`, serverStoppedMsg)
	if err != nil {
		return fmt.Errorf("mark the runs cut off by the last stop as failed: %w", err)
	}
	if n, err := res.RowsAffected(); err == nil && n > 0 {
		slog.Warn("runs cut off by the last stop marked as failed", "runs", n)
	}
	return nil
}

// NewRunID sorts by time when compared as strings (fixed 19-digit nanoseconds until 2286).
func NewRunID() string {
	return fmt.Sprintf("%d-%s", time.Now().UnixNano(), randHex(4))
}

// runCols follows INSERT INTO runs or INSERT OR REPLACE INTO runs; runRow returns its values.
const runCols = `(id, process_id, status, started_at, duration_ms, run) VALUES(?, ?, ?, ?, ?, ?)`

// runRow returns the row of r: the columns LastRuns and RunStats read, and the whole run as JSON.
func runRow(id string, r *Run) ([]any, error) {
	b, err := json.Marshal(r)
	if err != nil {
		return nil, err
	}
	var ms int64
	for _, st := range r.Steps {
		if !strings.Contains(st.NodeID, "/") { // a call step's duration already holds its nested steps
			ms += st.DurationMs
		}
	}
	return []any{id, r.ProcessID, r.Status, r.StartedAt.Format(time.RFC3339Nano), ms, string(b)}, nil
}

func (s *Store) SaveRun(r *Run) error {
	if !idRe.MatchString(r.ID) {
		return ErrNotFound
	}
	row, err := runRow(r.ID, r)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT OR REPLACE INTO runs`+runCols, row...)
	return err
}

func (s *Store) GetRun(id string) (*Run, error) {
	var r Run
	if !idRe.MatchString(id) {
		return &r, ErrNotFound
	}
	var b []byte
	if err := s.db.QueryRow(`SELECT run FROM runs WHERE id = ?`, id).Scan(&b); err != nil {
		return &r, notFound(err)
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return &r, fmt.Errorf("run %s: %w", id, err)
	}
	return &r, nil
}

// RunSummary is a run as the run lists show it: without its steps, which may hold megabytes of inputs and
// outputs. GET /api/runs/{id} returns the whole run.
type RunSummary struct {
	ID         string `json:"id"`
	ProcessID  string `json:"processId"`
	Status     string `json:"status"`
	Error      string `json:"error"`
	StartedAt  string `json:"startedAt"` // RFC 3339, as the run JSON has it
	StartedBy  string `json:"startedBy"`
	StepCount  int    `json:"stepCount"`
	DurationMs int64  `json:"durationMs"` // the sum of the top-level steps, see runRow
}

// ListRuns returns the newest maxRunsListed runs of one process, or with processID "" the newest
// maxAllRunsListed runs of all processes, newest first. SQLite reads error, startedBy and the step count from
// the run JSON, so Go decodes none of it.
// shortcut: SQLite still parses the JSON of each listed run (about 0.5 ms per MB, BenchmarkListRuns); store these in
// columns if runs get much larger.
func (s *Store) ListRuns(processID string) ([]RunSummary, error) {
	// coalesce: runs imported from the JSON files may lack a field.
	const cols = `SELECT id, process_id, status, started_at, duration_ms, coalesce(json_extract(run, '$.error'), ''),
		coalesce(json_extract(run, '$.startedBy'), ''), coalesce(json_array_length(run, '$.steps'), 0) FROM runs`
	q, args := cols+` ORDER BY id DESC LIMIT ?`, []any{maxAllRunsListed}
	if processID != "" {
		q, args = cols+` WHERE process_id = ? ORDER BY id DESC LIMIT ?`, []any{processID, maxRunsListed}
	}
	rows, err := s.db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []RunSummary{}
	for rows.Next() {
		var r RunSummary
		if err := rows.Scan(&r.ID, &r.ProcessID, &r.Status, &r.StartedAt, &r.DurationMs, &r.Error, &r.StartedBy, &r.StepCount); err != nil {
			return nil, err
		}
		list = append(list, r)
	}
	return list, rows.Err()
}

// LastRun is the last run of a process in the process list.
type LastRun struct {
	ID        string    `json:"id"`
	Status    string    `json:"status"`
	StartedAt time.Time `json:"startedAt"`
}

// LastRuns returns the newest run of every live process that has one, by process id.
// The subquery reads one entry of the runs_summary index per process, not the runs.
func (s *Store) LastRuns() (map[string]*LastRun, error) {
	rows, err := s.db.Query(`SELECT p.id, r.id, r.status, r.started_at FROM processes p
		JOIN runs r ON r.id = (SELECT id FROM runs WHERE process_id = p.id ORDER BY id DESC LIMIT 1)
		WHERE p.deleted_at IS NULL`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	last := map[string]*LastRun{}
	for rows.Next() {
		var pid, at string
		r := &LastRun{}
		if err := rows.Scan(&pid, &r.ID, &r.Status, &at); err != nil {
			return nil, err
		}
		if r.StartedAt, err = time.Parse(time.RFC3339Nano, at); err != nil {
			return nil, fmt.Errorf("run %s: %w", r.ID, err)
		}
		last[pid] = r
	}
	return last, rows.Err()
}

// RunStats counts all finished runs, and those started at or after since with their failures and average
// duration. Runs still running are left out: Active counts them, and their duration is not known yet.
// "Started" is the time in the run id (see NewRunID; the JSON import kept the ids, which had the same
// format), so the count reads the primary key range of since, not every run; started_at does not sort.
// The id is taken a few microseconds before Run.StartedAt is set, which only matters right at since.
// Active is left 0: the active runs are in memory.
// shortcut: reads the row of every run since `since` (about 3 ms per 10k runs); add a covering index on
// (id, status, duration_ms) if a day gets far more runs than that.
func (s *Store) RunStats(since time.Time) (runStats, error) {
	var rs runStats
	var ms int64
	err := s.db.QueryRow(`SELECT (SELECT count(*) FROM runs WHERE status != 'running'), count(*),
		coalesce(sum(status = 'failed'), 0), coalesce(sum(duration_ms), 0) FROM runs
		WHERE id >= ? AND status != 'running'`, strconv.FormatInt(since.UnixNano(), 10)).
		Scan(&rs.Total, &rs.Today, &rs.FailedToday, &ms)
	if err != nil {
		return runStats{}, err
	}
	if rs.Today > 0 {
		rs.AvgDurationMsToday = ms / int64(rs.Today)
	}
	return rs, nil
}

// processExists returns ErrNotFound when there is no live process id; q is the database or a transaction.
func processExists(q interface {
	QueryRow(string, ...any) *sql.Row
}, id string) error {
	if !idRe.MatchString(id) {
		return ErrNotFound
	}
	var one int
	return notFound(q.QueryRow(`SELECT 1 FROM processes WHERE id = ? AND deleted_at IS NULL`, id).Scan(&one))
}

// putData adds or replaces the keys of m in the data of process id.
func putData(tx *sql.Tx, id string, m map[string]string) error {
	for k, v := range m {
		_, err := tx.Exec(`INSERT INTO process_data(process_id, key, value) VALUES(?, ?, ?)
			ON CONFLICT(process_id, key) DO UPDATE SET value = excluded.value`, id, k, v)
		if err != nil {
			return err
		}
	}
	return nil
}

// LoadData returns the data of process id (empty when it has none), or ErrNotFound without the live process.
func (s *Store) LoadData(id string) (map[string]string, error) {
	// One statement, so a concurrent delete gives all of the data or ErrNotFound: the LEFT JOIN returns
	// one row with a NULL key for a process without data, and no row without the process.
	rows, err := s.db.Query(`SELECT d.key, d.value FROM processes p
		LEFT JOIN process_data d ON d.process_id = p.id WHERE p.id = ? AND p.deleted_at IS NULL`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var m map[string]string
	for rows.Next() {
		var k, v sql.NullString
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		if m == nil {
			m = map[string]string{}
		}
		if k.Valid {
			m[k.String] = v.String
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if m == nil {
		return nil, ErrNotFound
	}
	return m, nil
}

func (s *Store) ReplaceData(id string, m map[string]string) error {
	return inTx(s.db, func(tx *sql.Tx) error {
		if err := processExists(tx, id); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM process_data WHERE process_id = ?`, id); err != nil {
			return err
		}
		return putData(tx, id, m)
	})
}

// MergeData writes only the keys of kv, in one transaction, so concurrent runs keep each other's writes.
func (s *Store) MergeData(id string, kv map[string]string) error {
	return inTx(s.db, func(tx *sql.Tx) error {
		if err := processExists(tx, id); err != nil {
			return err
		}
		return putData(tx, id, kv)
	})
}

func (s *Store) LoadUsers() ([]User, error) {
	rows, err := s.db.Query(`SELECT username, hash, role, created_at FROM users ORDER BY username`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []User
	for rows.Next() {
		var u User
		if err := rows.Scan(&u.Username, &u.Hash, &u.Role, &u.CreatedAt); err != nil {
			return nil, err
		}
		list = append(list, u)
	}
	return list, rows.Err()
}

// SaveUsers replaces all users with u.
func (s *Store) SaveUsers(u []User) error {
	return inTx(s.db, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`DELETE FROM users`); err != nil {
			return err
		}
		for _, u := range u {
			_, err := tx.Exec(`INSERT INTO users(username, hash, role, created_at) VALUES(?, ?, ?, ?)`,
				u.Username, u.Hash, u.Role, u.CreatedAt)
			if err != nil {
				return err
			}
		}
		return nil
	})
}

// LoadSecrets returns every secret with its decrypted value.
func (s *Store) LoadSecrets() (map[string]Secret, error) {
	rows, err := s.db.Query(`SELECT name, value, host FROM secrets`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	m := map[string]Secret{}
	for rows.Next() {
		var name string
		var sec Secret
		if err := rows.Scan(&name, &sec.Value, &sec.Host); err != nil {
			return nil, err
		}
		if sec.Value, err = s.open(name, sec.Value); err != nil {
			return nil, err
		}
		m[name] = sec
	}
	return m, rows.Err()
}

// PutSecret adds or replaces one secret, its value encrypted; the name is validated by the API layer.
func (s *Store) PutSecret(name string, sec Secret) error {
	_, err := s.db.Exec(`INSERT INTO secrets(name, value, host) VALUES(?, ?, ?)
		ON CONFLICT(name) DO UPDATE SET value = excluded.value, host = excluded.host`, name, s.seal(name, sec.Value), sec.Host)
	return err
}

func (s *Store) DeleteSecret(name string) error {
	return changed(s.db.Exec(`DELETE FROM secrets WHERE name = ?`, name))
}
