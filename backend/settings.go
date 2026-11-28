package main

import (
	"cmp"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"unicode"
)

const (
	maxSettingLen      = 500
	maxSettingsHistory = 200
	envImportedBy      = "env import" // changed_by of the one-time import; no user can have this name (space)
)

// settingGroup is a set of settings that is only ever used whole, from one place.
type settingGroup struct {
	// anchors: when the process sets one of them, the whole group comes from the process, else from the
	// global settings.
	anchors, keys []string
}

// settingGroups are the groups that hold a server and its credentials. They are never mixed: a host
// from the process (which an editor can change) with a user or secret from the global settings (which
// only admins change) could send the admins' credentials to the editor's server.
// The AI anchors include aiSecret because a Claude process sets nothing else.
var settingGroups = []settingGroup{
	{[]string{"smtpHost"}, []string{"smtpHost", "smtpPort", "smtpUser", "smtpSecret", "smtpFrom", "smtpTLS"}},
	{[]string{"imapHost"}, []string{"imapHost", "imapPort", "imapUser", "imapSecret", "imapTLS"}},
	{[]string{"aiProvider", "aiBaseURL", "aiSecret"}, []string{"aiProvider", "aiModel", "aiBaseURL", "aiSecret", "aiFallback"}},
}

// logSettings fall back to the global settings one by one.
var logSettings = []string{"logEnabled", "logLevel"}

// globalSettings are the keys of the settings table: the process settings that have a global default,
// and the global-only serverLogLevel, outboundAllow (outbound.go) and runRetentionDays (retention.go). A
// process cannot set outboundAllow: resolveSettings does not pass it on, and outboundDial reads the global settings.
var globalSettings = []string{
	"smtpHost", "smtpPort", "smtpUser", "smtpSecret", "smtpFrom", "smtpTLS",
	"imapHost", "imapPort", "imapUser", "imapSecret", "imapTLS",
	"aiProvider", "aiModel", "aiBaseURL", "aiSecret", "aiFallback",
	"logEnabled", "logLevel", "serverLogLevel", "outboundAllow", "runRetentionDays",
}

// serverLevel is the level of the server log; the setting serverLogLevel changes it while the server runs.
var serverLevel = new(slog.LevelVar)

func applyServerLogLevel(settings map[string]string) {
	serverLevel.Set(logLevels[cmp.Or(settings["serverLogLevel"], "info")])
}

// resolveSettings returns the settings a process runs with: each of settingGroups whole from the
// process settings ps or whole from global, and each of logSettings from ps, else from global.
func resolveSettings(ps, global map[string]string) map[string]string {
	out := map[string]string{}
	for _, grp := range settingGroups {
		src := global
		if slices.ContainsFunc(grp.anchors, func(k string) bool { return ps[k] != "" }) {
			src = ps
		}
		for _, k := range grp.keys {
			out[k] = src[k]
		}
	}
	for _, k := range logSettings {
		out[k] = cmp.Or(ps[k], global[k])
	}
	return out
}

// checkGlobalSettings checks the keys and values of global settings; the formats are those of the
// process settings.
func checkGlobalSettings(m map[string]string) error {
	for k, v := range m {
		if !slices.Contains(globalSettings, k) {
			return fmt.Errorf("unknown setting %q", k[:min(len(k), 64)])
		}
		// outboundAllow may hold one entry per line; parseAllow refuses every other control character.
		if len(v) > maxSettingLen || (k != "outboundAllow" && strings.IndexFunc(v, unicode.IsControl) >= 0) {
			return fmt.Errorf("%s must be at most %d bytes without control characters", k, maxSettingLen)
		}
	}
	if _, err := parseAllow(m["outboundAllow"]); err != nil {
		return fmt.Errorf("outboundAllow: %w", err)
	}
	if err := checkInt(m, "runRetentionDays", 0, maxRetentionDays); err != nil {
		return err
	}
	return checkSettings(m)
}

// loadSettings returns the global settings that are set; q is the database or a transaction.
func loadSettings(q interface {
	Query(string, ...any) (*sql.Rows, error)
}) (map[string]string, error) {
	rows, err := q.Query(`SELECT key, value FROM settings`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	m := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		m[k] = v
	}
	return m, rows.Err()
}

func (s *Store) LoadSettings() (map[string]string, error) { return loadSettings(s.db) }

// saveSettings makes m the global settings (a key that is missing or "" is unset) and adds a history
// row for every key that changed.
func saveSettings(tx *sql.Tx, m map[string]string, by string) error {
	old, err := loadSettings(tx)
	if err != nil {
		return err
	}
	for _, k := range globalSettings {
		if old[k] == m[k] {
			continue
		}
		if m[k] == "" {
			_, err = tx.Exec(`DELETE FROM settings WHERE key = ?`, k)
		} else {
			_, err = tx.Exec(`INSERT INTO settings(key, value) VALUES(?, ?)
				ON CONFLICT(key) DO UPDATE SET value = excluded.value`, k, m[k])
		}
		if err == nil {
			_, err = tx.Exec(`INSERT INTO settings_history(changed_at, changed_by, key, old_value, new_value)
				VALUES(?, ?, ?, ?, ?)`, nowUTC(), by, k, old[k], m[k])
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// SaveSettings replaces the global settings with m (validated by the API layer), records the changes as
// made by user by, and returns the settings as stored.
func (s *Store) SaveSettings(m map[string]string, by string) (map[string]string, error) {
	var stored map[string]string
	err := inTx(s.db, func(tx *sql.Tx) (err error) {
		if err = saveSettings(tx, m, by); err == nil {
			stored, err = loadSettings(tx)
		}
		return err
	})
	return stored, err
}

// SettingChange is one row of the settings history.
type SettingChange struct {
	ChangedAt string `json:"changedAt"` // RFC 3339, UTC
	ChangedBy string `json:"changedBy"`
	Key       string `json:"key"`
	OldValue  string `json:"oldValue"`
	NewValue  string `json:"newValue"`
}

// SettingsHistory returns the newest maxSettingsHistory changes, newest first.
func (s *Store) SettingsHistory() ([]SettingChange, error) {
	rows, err := s.db.Query(`SELECT changed_at, changed_by, key, old_value, new_value FROM settings_history
		ORDER BY id DESC LIMIT ?`, maxSettingsHistory)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	list := []SettingChange{}
	for rows.Next() {
		var c SettingChange
		if err := rows.Scan(&c.ChangedAt, &c.ChangedBy, &c.Key, &c.OldValue, &c.NewValue); err != nil {
			return nil, err
		}
		list = append(list, c)
	}
	return list, rows.Err()
}

// importedEnv are the environment variables that older versions read on every start.
var importedEnv = []string{"SMTP_HOST", "SMTP_PORT", "SMTP_USER", "SMTP_PASS", "SMTP_FROM", "LOG_LEVEL"}

// importEnv copies importedEnv into the global settings, once: the settings, the SMTP_PASS secret and the
// env_import flag are written in one transaction, so a failed import changes nothing and a committed
// one never runs again. From then on the variables are not read, and a start with one still set warns.
func (s *Store) importEnv() error {
	var set []string
	for _, k := range importedEnv {
		if os.Getenv(k) != "" {
			set = append(set, k)
		}
	}
	var done string
	err := s.db.QueryRow(`SELECT value FROM meta WHERE key = 'env_import'`).Scan(&done)
	if err == nil && len(set) > 0 {
		slog.Warn("environment variables that are no longer read are set: their settings are on the Settings page",
			"vars", strings.Join(set, " "))
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	m := map[string]string{"smtpHost": os.Getenv("SMTP_HOST"), "smtpPort": os.Getenv("SMTP_PORT"),
		"smtpUser": os.Getenv("SMTP_USER"), "smtpFrom": os.Getenv("SMTP_FROM"), "serverLogLevel": os.Getenv("LOG_LEVEL")}
	if m["smtpHost"] != "" {
		m["smtpTLS"] = "auto" // what the env config did: STARTTLS when offered, default port 25
	}
	if err := checkGlobalSettings(m); err != nil {
		return fmt.Errorf("import of the environment variables %s: %w", strings.Join(set, " "), err)
	}
	// The password is bound to the server it was sent to until now, as an admin binds it on the Secrets page.
	pass := Secret{Value: os.Getenv("SMTP_PASS"), Host: net.JoinHostPort(m["smtpHost"], cmp.Or(m["smtpPort"], "25"))}
	if pass.Value != "" && m["smtpHost"] == "" {
		slog.Warn("SMTP_PASS is not imported: without SMTP_HOST there is no server to bind it to")
		pass.Value = ""
	}
	if pass.Value != "" {
		if err := checkSecret("smtp", pass); err != nil {
			return fmt.Errorf("import of the environment variable SMTP_PASS: %w", err)
		}
	}
	err = inTx(s.db, func(tx *sql.Tx) error {
		if pass.Value != "" {
			name := "smtp"
			for i := 2; ; i++ { // the first free one of smtp, smtp-2, smtp-3...
				var one int
				err := tx.QueryRow(`SELECT 1 FROM secrets WHERE name = ?`, name).Scan(&one)
				if errors.Is(err, sql.ErrNoRows) {
					break
				}
				if err != nil {
					return err
				}
				name = fmt.Sprintf("smtp-%d", i)
			}
			if _, err := tx.Exec(`INSERT INTO secrets(name, value, host) VALUES(?, ?, ?)`, name, s.seal(name, pass.Value), pass.Host); err != nil {
				return err
			}
			m["smtpSecret"] = name
		}
		if err := saveSettings(tx, m, envImportedBy); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO meta(key, value) VALUES('env_import', ?)`, nowUTC())
		return err
	})
	if err != nil {
		return fmt.Errorf("import of the environment variables: %w", err)
	}
	if len(set) > 0 {
		slog.Info("imported environment variables into the settings; they are no longer read, so remove them",
			"vars", strings.Join(set, " "))
	}
	return nil
}

func (h *api) getSettings(w http.ResponseWriter, r *http.Request) {
	m, err := h.s.LoadSettings()
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, m)
}

// putSettingsMu makes save and apply one step, so the server log level is that of the last save.
var putSettingsMu sync.Mutex

// putSettings replaces the global settings with the body, a JSON object of setting to value.
func (h *api) putSettings(w http.ResponseWriter, r *http.Request) {
	var m map[string]string
	if !readJSON(w, r, &m) {
		return
	}
	if err := checkGlobalSettings(m); err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	var names []string
	for _, k := range secretSettings {
		if m[k] != "" {
			names = append(names, m[k])
		}
	}
	if !h.secretsExist(w, names, "") {
		return
	}
	putSettingsMu.Lock()
	defer putSettingsMu.Unlock()
	stored, err := h.s.SaveSettings(m, currentUser(r).Username)
	if err != nil {
		internalError(w, err)
		return
	}
	applyServerLogLevel(stored)
	writeJSON(w, http.StatusOK, stored)
}

func (h *api) settingsHistory(w http.ResponseWriter, r *http.Request) {
	list, err := h.s.SettingsHistory()
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}
