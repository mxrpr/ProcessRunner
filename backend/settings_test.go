package main

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log/slog"
	"maps"
	"reflect"
	"strings"
	"testing"
)

// setGlobal replaces the global settings of s with m; the outbound allow-list stays that of newStore
// (the fake servers on 127.0.0.1) unless m sets it.
func setGlobal(t *testing.T, s *Store, m map[string]string) {
	t.Helper()
	m = maps.Clone(m)
	if m == nil {
		m = map[string]string{}
	}
	if _, ok := m["outboundAllow"]; !ok {
		m["outboundAllow"] = "127.0.0.1"
	}
	if _, err := s.SaveSettings(m, "tester"); err != nil {
		t.Fatal(err)
	}
}

// set returns m without its empty values, as resolveSettings leaves them in.
func set(m map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range m {
		if v != "" {
			out[k] = v
		}
	}
	return out
}

func TestResolveSettings(t *testing.T) {
	global := map[string]string{
		"smtpHost": "g-smtp", "smtpPort": "25", "smtpUser": "g-user", "smtpSecret": "g-smtp-pw", "smtpFrom": "g@x.y", "smtpTLS": "auto",
		"imapHost": "g-imap", "imapUser": "g-iuser", "imapSecret": "g-imap-pw",
		"aiProvider": "openai", "aiModel": "g-model", "aiBaseURL": "http://g-ai/v1", "aiSecret": "g-ai-key", "aiFallback": "false",
		"logEnabled": "false", "logLevel": "warn", "serverLogLevel": "debug",
	}
	process := maps.Clone(global)
	delete(process, "serverLogLevel") // not a process setting
	cases := map[string]struct{ ps, want map[string]string }{
		"nothing set: all global": {nil, process},
		"smtp host: no global user, secret, from or TLS": {
			map[string]string{"smtpHost": "p-smtp"},
			map[string]string{"smtpHost": "p-smtp", "smtpPort": "", "smtpUser": "", "smtpSecret": "", "smtpFrom": "", "smtpTLS": ""}},
		"smtp fields without the host are not used": {
			map[string]string{"smtpPort": "2525", "smtpSecret": "p-pw", "smtpUser": "p-user"}, nil},
		"imap host: no global user or secret": {
			map[string]string{"imapHost": "p-imap", "imapPort": "143"},
			map[string]string{"imapHost": "p-imap", "imapPort": "143", "imapUser": "", "imapSecret": ""}},
		"imap user without the host is not used": {map[string]string{"imapUser": "p-user"}, nil},
		"ai base URL: no global key or model": {
			map[string]string{"aiBaseURL": "http://p-ai/v1"},
			map[string]string{"aiProvider": "", "aiModel": "", "aiBaseURL": "http://p-ai/v1", "aiSecret": "", "aiFallback": ""}},
		"ai provider: no global base URL or key": {
			map[string]string{"aiProvider": "claude"},
			map[string]string{"aiProvider": "claude", "aiModel": "", "aiBaseURL": "", "aiSecret": "", "aiFallback": ""}},
		"ai secret: no global base URL": {
			map[string]string{"aiSecret": "p-key", "aiModel": "p-model"},
			map[string]string{"aiProvider": "", "aiModel": "p-model", "aiBaseURL": "", "aiSecret": "p-key", "aiFallback": ""}},
		"ai model without an anchor is not used": {map[string]string{"aiModel": "p-model", "aiFallback": "true"}, nil},
		"log settings one by one": {
			map[string]string{"logLevel": "debug"}, map[string]string{"logLevel": "debug"}},
		"log enabled over a global false": {
			map[string]string{"logEnabled": "true"}, map[string]string{"logEnabled": "true"}},
	}
	for name, c := range cases {
		want := maps.Clone(process)
		maps.Copy(want, c.want)
		if got := set(resolveSettings(c.ps, global)); !reflect.DeepEqual(got, set(want)) {
			t.Errorf("%s:\n got %v\nwant %v", name, got, set(want))
		}
	}
	if got := set(resolveSettings(map[string]string{"smtpHost": "p", "timerEnabled": "true"}, nil)); !reflect.DeepEqual(got, map[string]string{"smtpHost": "p"}) {
		t.Errorf("without global settings: %v", got)
	}
}

func plainAuth(user, pass string) string {
	return "AUTH PLAIN " + base64.StdEncoding.EncodeToString([]byte("\x00"+user+"\x00"+pass))
}

// The global SMTP settings serve a process without its own; a process that sets its host gets nothing
// of them, not even a secret that is bound to that very host.
func TestSendMailGlobalSettings(t *testing.T) {
	port, got := fakeSMTP(t)
	s := newStore(t, nil)
	putSecret(t, s, "global-pw", "smtp-pw-global", "127.0.0.1:"+port)
	setGlobal(t, s, map[string]string{"smtpHost": "127.0.0.1", "smtpPort": port, "smtpTLS": "none", "smtpUser": "admin",
		"smtpSecret": "global-pw", "smtpFrom": "global@x.y"})

	run, _ := mustRun(t, s, mailXML())
	if run.Status != "ok" {
		t.Fatalf("global: run = %s", runJSON(t, run))
	}
	if log := <-got; !strings.Contains(log, plainAuth("admin", "smtp-pw-global")) || !strings.Contains(log, "MAIL FROM:<global@x.y>") {
		t.Errorf("global: transcript:\n%s", log)
	}
	if strings.Contains(runJSON(t, run), "smtp-pw-global") {
		t.Errorf("run log holds the password: %s", runJSON(t, run))
	}

	run, _ = mustRun(t, s, mailXML(`r:smtpHost="127.0.0.1"`, `r:smtpPort="`+port+`"`, `r:smtpTLS="none"`, `r:smtpUser="eve"`, `r:smtpFrom="eve@x.y"`))
	if run.Status != "ok" {
		t.Fatalf("process host: run = %s", runJSON(t, run))
	}
	log := <-got
	if !strings.Contains(log, plainAuth("eve", "")) || !strings.Contains(log, "MAIL FROM:<eve@x.y>") {
		t.Errorf("process host: transcript:\n%s", log)
	}
	if strings.Contains(log, plainAuth("eve", "smtp-pw-global")) || strings.Contains(log, plainAuth("admin", "smtp-pw-global")) {
		t.Errorf("the global secret went out with the process's host:\n%s", log)
	}

	// A change of the global settings reaches the next run.
	setGlobal(t, s, nil)
	if run, _ = mustRun(t, s, mailXML()); run.Status != "failed" || !strings.Contains(run.Error, "no mail server") {
		t.Errorf("no settings: run = %s", runJSON(t, run))
	}
}

// A called process logs with its own settings and the global defaults, not with the caller's.
func TestProcessLogGlobalDefaults(t *testing.T) {
	s := newStore(t, nil)
	setGlobal(t, s, map[string]string{"logLevel": "debug"})
	quiet := saveProcess(t, s, withSettings(plainXML, `r:logLevel="error"`))
	run, _ := mustRun(t, s, doc(start, callTask("c1", quiet), stop, flow("start", "c1"), flow("c1", "stop")))
	if run.Status != "ok" {
		t.Fatalf("run = %s", runJSON(t, run))
	}
	if log := readLog(t, s, "p1"); !strings.Contains(log, `level=DEBUG msg="step started"`) {
		t.Errorf("caller log lacks the debug lines of the global level:\n%s", log)
	}
	if log := readLog(t, s, quiet); log != "" {
		t.Errorf("callee log = %q, want nothing below its own level error", log)
	}
	setGlobal(t, s, map[string]string{"logEnabled": "false"})
	before := readLog(t, s, "p1")
	mustRun(t, s, plainXML)
	if log := readLog(t, s, "p1"); log != before {
		t.Errorf("log grew with the global logEnabled=false:\n%s", log[len(before):])
	}
	mustRun(t, s, withSettings(plainXML, `r:logEnabled="true"`))
	if log := readLog(t, s, "p1"); log == before {
		t.Error("the process's logEnabled=true did not win over the global false")
	}
}

func rawSecret(t *testing.T, s *Store, name string) string {
	t.Helper()
	var v string
	if err := s.db.QueryRow(`SELECT value FROM secrets WHERE name = ?`, name).Scan(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

func setSMTPEnv(t *testing.T, port string) {
	t.Setenv("SMTP_HOST", "127.0.0.1")
	t.Setenv("SMTP_PORT", port)
	t.Setenv("SMTP_USER", "bob")
	t.Setenv("SMTP_PASS", "env-pw-123")
	t.Setenv("SMTP_FROM", "env@x.y")
	t.Setenv("LOG_LEVEL", "warn")
}

func TestImportEnv(t *testing.T) {
	port, got := fakeSMTP(t)
	setSMTPEnv(t, port)
	sys := captureSystemLog(t)
	dir := t.TempDir()
	writeOld(t, dir, map[string]string{"secrets.json": `{"smtp":{"value":"older","host":"other.example:25"}}`}) // takes the name smtp
	s, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	wantSettings := map[string]string{"smtpHost": "127.0.0.1", "smtpPort": port, "smtpUser": "bob", "smtpFrom": "env@x.y",
		"smtpTLS": "auto", "smtpSecret": "smtp-2", "serverLogLevel": "warn",
		"outboundAllow": "127.0.0.1"} // seeded once: the imported mail server is on an internal address
	wantSecrets := map[string]Secret{"smtp": {"older", "other.example:25"}, "smtp-2": {"env-pw-123", "127.0.0.1:" + port}}
	check := func(what string) {
		t.Helper()
		if got, err := s.LoadSettings(); err != nil || !reflect.DeepEqual(got, wantSettings) {
			t.Errorf("%s: settings = %v (%v), want %v", what, got, err, wantSettings)
		}
		if got, err := s.LoadSecrets(); err != nil || !reflect.DeepEqual(got, wantSecrets) {
			t.Errorf("%s: secrets = %v (%v)", what, got, err)
		}
		hist, err := s.SettingsHistory()
		if err != nil || len(hist) != len(wantSettings) {
			t.Fatalf("%s: history = %+v (%v), want %d rows", what, hist, err, len(wantSettings))
		}
		for _, c := range hist {
			by := map[bool]string{false: "env import", true: "outbound seed"}[c.Key == "outboundAllow"]
			if c.ChangedBy != by || c.OldValue != "" || c.NewValue != wantSettings[c.Key] {
				t.Errorf("%s: history row %+v", what, c)
			}
		}
	}
	check("first start")
	if raw := rawSecret(t, s, "smtp-2"); !strings.HasPrefix(raw, "v1:") || strings.Contains(raw, "env-pw-123") {
		t.Errorf("stored value of smtp-2 = %q, want it encrypted", raw)
	}
	wantLines(t, "first start", sys.String(), []string{`level=INFO msg="imported environment variables`,
		`vars="SMTP_HOST SMTP_PORT SMTP_USER SMTP_PASS SMTP_FROM LOG_LEVEL"`,
		`were added to the setting outboundAllow" hosts=127.0.0.1`}, []string{"env-pw-123", "level=WARN"})

	// The imported settings send mail as the env vars did: this server offers no STARTTLS.
	if _, err := s.db.Exec(`INSERT INTO processes(id, name, xml, saved_by) VALUES('p1', 'p1', '', '')`); err != nil {
		t.Fatal(err)
	}
	if run, _ := mustRun(t, s, mailXML()); run.Status != "ok" {
		t.Fatalf("run = %s", runJSON(t, run))
	}
	if log := <-got; !strings.Contains(log, plainAuth("bob", "env-pw-123")) || !strings.Contains(log, "MAIL FROM:<env@x.y>") {
		t.Errorf("transcript:\n%s", log)
	}

	// The second start reads no env var: it only warns, with the names.
	t.Setenv("SMTP_HOST", "changed.example")
	t.Setenv("SMTP_PASS", "changed-pw-456")
	t.Setenv("LOG_LEVEL", "nonsense")
	if s, err = NewStore(dir); err != nil {
		t.Fatal(err)
	}
	check("second start")
	wantLines(t, "second start", sys.String(), []string{
		`level=WARN msg="environment variables that are no longer read are set`,
		`vars="SMTP_HOST SMTP_PORT SMTP_USER SMTP_PASS SMTP_FROM LOG_LEVEL"`}, []string{"changed-pw-456", "env-pw-123"})
}

func TestImportEnvCases(t *testing.T) {
	clear := func(t *testing.T) {
		for _, k := range importedEnv {
			t.Setenv(k, "")
		}
	}
	t.Run("nothing set", func(t *testing.T) {
		clear(t)
		sys := captureSystemLog(t)
		dir := t.TempDir()
		for range 2 {
			s, err := NewStore(dir)
			if err != nil {
				t.Fatal(err)
			}
			settings, _ := s.LoadSettings()
			secrets, _ := s.LoadSecrets()
			hist, _ := s.SettingsHistory()
			if len(settings)+len(secrets)+len(hist) != 0 {
				t.Errorf("settings = %v, secrets = %v, history = %v, want none", settings, secrets, hist)
			}
		}
		if log := sys.String(); strings.Contains(log, "environment") {
			t.Errorf("log = %s", log)
		}
	})
	t.Run("password with default port, name smtp", func(t *testing.T) {
		clear(t)
		t.Setenv("SMTP_HOST", "mail.example.com")
		t.Setenv("SMTP_PASS", "env-pw-123")
		s, err := NewStore(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		want := map[string]Secret{"smtp": {"env-pw-123", "mail.example.com:25"}}
		if got, err := s.LoadSecrets(); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("secrets = %v (%v)", got, err)
		}
		wantSettings := map[string]string{"smtpHost": "mail.example.com", "smtpTLS": "auto", "smtpSecret": "smtp"}
		if got, err := s.LoadSettings(); err != nil || !reflect.DeepEqual(got, wantSettings) {
			t.Errorf("settings = %v (%v)", got, err)
		}
	})
	t.Run("password without host", func(t *testing.T) {
		clear(t)
		t.Setenv("SMTP_PASS", "env-pw-123")
		t.Setenv("SMTP_FROM", "env@x.y")
		sys := captureSystemLog(t)
		s, err := NewStore(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		if got, err := s.LoadSecrets(); err != nil || len(got) != 0 {
			t.Errorf("secrets = %v (%v), want none", got, err)
		}
		if got, err := s.LoadSettings(); err != nil || !reflect.DeepEqual(got, map[string]string{"smtpFrom": "env@x.y"}) {
			t.Errorf("settings = %v (%v)", got, err)
		}
		wantLines(t, "log", sys.String(), []string{`level=WARN msg="SMTP_PASS is not imported`}, []string{"env-pw-123"})
	})
	// A value the settings would refuse stops the start and imports nothing; with it repaired, all is imported.
	for k, c := range map[string]struct{ bad, wantErr string }{
		"LOG_LEVEL": {"verbose", "serverLogLevel must be one of debug, info, warn, error"},
		"SMTP_PORT": {"smtp", "smtpPort must be a whole number from 1 to 65535"},
		"SMTP_PASS": {strings.Repeat("p", maxSecretLen+1), "SMTP_PASS: value must be 1 to 8192 bytes"},
	} {
		t.Run("bad "+k, func(t *testing.T) {
			clear(t)
			setSMTPEnv(t, "2525")
			t.Setenv(k, c.bad)
			dir := t.TempDir()
			if _, err := NewStore(dir); err == nil || !strings.Contains(err.Error(), c.wantErr) || strings.Contains(err.Error(), "env-pw-123") {
				t.Fatalf("err = %v, want %q", err, c.wantErr)
			}
			setSMTPEnv(t, "2525")
			s, err := NewStore(dir)
			if err != nil {
				t.Fatal(err)
			}
			settings, _ := s.LoadSettings()
			secrets, _ := s.LoadSecrets()
			if len(settings) != 8 || !reflect.DeepEqual(secrets, map[string]Secret{"smtp": {"env-pw-123", "127.0.0.1:2525"}}) {
				t.Errorf("after the repair: settings = %v, secrets = %v", settings, secrets)
			}
		})
	}
}

func TestAPISettings(t *testing.T) {
	t.Cleanup(func() { serverLevel.Set(slog.LevelInfo) })
	e := newAPI(t)
	root, ed, vi := e.login("root"), e.login("ed"), e.login("vi")
	code, body := e.do(root, "PUT", "/api/secrets/mail", `{"value":"pw","host":"mail.x:587"}`)
	expect(t, "put secret", code, 200, body)

	first := `{"aiProvider":"openai","logLevel":"warn","serverLogLevel":"debug","smtpHost":"mail.x","smtpPort":"587","smtpSecret":"mail"}`
	for who, want := range map[string]int{ed: 403, vi: 403, "": 401} {
		code, body = e.do(who, "PUT", "/api/settings", first)
		expect(t, "put as a non-admin", code, want, body)
		code, body = e.do(who, "GET", "/api/settings/history", "")
		expect(t, "history as a non-admin", code, want, body)
	}
	code, body = e.do(vi, "GET", "/api/settings", "")
	expect(t, "viewer get", code, 403, body)
	if code, body = e.do(ed, "GET", "/api/settings", ""); code != 200 || body != "{}\n" {
		t.Errorf("editor get before any save: %d %s", code, body)
	}
	if serverLevel.Level() != slog.LevelInfo {
		t.Fatalf("server log level = %v before the first save", serverLevel.Level())
	}

	code, body = e.do(root, "PUT", "/api/settings", first)
	if code != 200 || body != first+"\n" { // encoding/json sorts the keys, as first is
		t.Fatalf("put: %d %s", code, body)
	}
	if serverLevel.Level() != slog.LevelDebug {
		t.Errorf("server log level = %v after the save, want debug at once", serverLevel.Level())
	}
	// The second save changes one key, unsets two and keeps the rest.
	second := `{"aiProvider":"openai","logLevel":"error","smtpHost":"mail.x","smtpPort":"","smtpSecret":"mail"}`
	code, body = e.do(root, "PUT", "/api/settings", second)
	want := `{"aiProvider":"openai","logLevel":"error","smtpHost":"mail.x","smtpSecret":"mail"}` + "\n"
	if code != 200 || body != want {
		t.Fatalf("second put: %d %s", code, body)
	}
	if code, body = e.do(ed, "GET", "/api/settings", ""); code != 200 || body != want {
		t.Errorf("editor get: %d %s", code, body)
	}
	if serverLevel.Level() != slog.LevelInfo {
		t.Errorf("server log level = %v with serverLogLevel unset, want info", serverLevel.Level())
	}

	code, body = e.do(root, "GET", "/api/settings/history", "")
	var hist []SettingChange
	if err := json.Unmarshal([]byte(body), &hist); err != nil || code != 200 || len(hist) != 9 {
		t.Fatalf("history: %d %s (%v)", code, body, err)
	}
	// Newest first: the three changes of the second save (in the order of globalSettings, reversed).
	for i, want := range []SettingChange{
		{Key: "serverLogLevel", OldValue: "debug", NewValue: ""},
		{Key: "logLevel", OldValue: "warn", NewValue: "error"},
		{Key: "smtpPort", OldValue: "587", NewValue: ""},
		{Key: "serverLogLevel", OldValue: "", NewValue: "debug"},
	} {
		got := hist[i]
		if got.ChangedBy != "root" || len(got.ChangedAt) != len("2006-01-02T15:04:05Z") {
			t.Errorf("history[%d] = %+v", i, got)
		}
		if got.ChangedAt, got.ChangedBy = "", ""; got != want {
			t.Errorf("history[%d] = %+v, want %+v", i, got, want)
		}
	}
}

func TestAPISettingsValidation(t *testing.T) {
	t.Cleanup(func() { serverLevel.Set(slog.LevelInfo) })
	e := newAPI(t)
	root := e.login("root")
	for body, want := range map[string]string{
		`{"smtpTLS":"ssl"}`:              "smtpTLS must be one of",
		`{"imapPort":"70000"}`:           "imapPort must be a whole number",
		`{"aiBaseURL":"ftp://x"}`:        "aiBaseURL must be an http or https URL",
		`{"logEnabled":"no"}`:            "logEnabled must be one of",
		`{"serverLogLevel":"verbose"}`:   "serverLogLevel must be one of debug, info, warn, error",
		`{"timerEnabled":"true"}`:        `unknown setting \"timerEnabled\"`,
		`{"smtpPass":"pw"}`:              `unknown setting \"smtpPass\"`,
		`{"smtpFrom":"a@b.c\r\nBcc: x"}`: "smtpFrom must be at most 500 bytes without control characters",
		`{"smtpHost":"` + strings.Repeat("h", maxSettingLen+1) + `"}`: "smtpHost must be at most 500 bytes",
		`{"imapSecret":"nope"}`: "secret nope does not exist",
		`["smtpHost"]`:          "invalid JSON body",
	} {
		code, got := e.do(root, "PUT", "/api/settings", body)
		if code != 400 || !strings.Contains(got, want) {
			t.Errorf("put %s: %d %s, want 400 with %q", body[:min(len(body), 40)], code, got, want)
		}
	}
	code, body := e.do(root, "PUT", "/api/settings", `{"smtpHost":"`+strings.Repeat("h", maxSettingLen)+`","smtpTLS":"auto"}`)
	expect(t, "value at the cap", code, 200, body)
	if hist, err := e.s.SettingsHistory(); err != nil || len(hist) != 2 {
		t.Errorf("history = %+v (%v), want only the two changes of the valid save", hist, err)
	}
}

func TestSettingsHistoryLimit(t *testing.T) {
	s := newStore(t, nil)
	for i := range maxSettingsHistory + 5 {
		setGlobal(t, s, map[string]string{"aiModel": fmt.Sprint("m", i)})
	}
	hist, err := s.SettingsHistory()
	if err != nil || len(hist) != 200 || hist[0].NewValue != "m204" || hist[199].NewValue != "m5" {
		t.Errorf("history: %d rows (%v), first %+v", len(hist), err, hist[0])
	}
}
