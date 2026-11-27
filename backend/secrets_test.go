package main

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net"
	"strings"
	"testing"
)

// withSettings puts process settings (runner attributes, e.g. `r:smtpHost="x"`) on the bpmn:process of a doc() XML.
func withSettings(xml string, attrs ...string) string {
	return strings.Replace(xml, `<bpmn:process id="p">`, `<bpmn:process id="p" `+strings.Join(attrs, " ")+`>`, 1)
}

func putSecret(t *testing.T, s *Store, name, value, host string) {
	t.Helper()
	if err := s.PutSecret(name, Secret{Value: value, Host: host}); err != nil {
		t.Fatal(err)
	}
}

func runJSON(t *testing.T, run *Run) string {
	t.Helper()
	b, err := json.Marshal(run)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestAPISecrets(t *testing.T) {
	e := newAPI(t)
	root, ed, vi := e.login("root"), e.login("ed"), e.login("vi")

	code, body := e.do(ed, "PUT", "/api/secrets/smtp", `{"value":"pw-1","host":"mail.x:587"}`)
	expect(t, "editor put", code, 403, body)
	code, body = e.do(root, "PUT", "/api/secrets/smtp", `{"value":"pw-1","host":"mail.x:587"}`)
	expect(t, "admin put", code, 200, body)
	code, body = e.do(root, "PUT", "/api/secrets/ai", `{"value":"key-2","host":"https://api.anthropic.com"}`)
	expect(t, "admin put second", code, 200, body)
	code, body = e.do(root, "PUT", "/api/secrets/smtp", `{"value":"pw-3","host":"mail.y:465"}`)
	expect(t, "admin replace", code, 200, body)

	code, body = e.do(vi, "GET", "/api/secrets", "")
	expect(t, "viewer list", code, 403, body)
	for _, who := range []string{ed, root} {
		code, body = e.do(who, "GET", "/api/secrets", "")
		want := `[{"host":"https://api.anthropic.com","name":"ai"},{"host":"mail.y:465","name":"smtp"}]` + "\n"
		if code != 200 || body != want {
			t.Errorf("list: %d %s, want %s", code, body, want)
		}
		for _, v := range []string{"pw-1", "key-2", "pw-3"} {
			if strings.Contains(body, v) {
				t.Errorf("list shows the value %s", v)
			}
		}
	}

	code, body = e.do(ed, "DELETE", "/api/secrets/ai", "")
	expect(t, "editor delete", code, 403, body)
	code, body = e.do(root, "DELETE", "/api/secrets/ai", "")
	expect(t, "admin delete", code, 204, body)
	code, body = e.do(root, "DELETE", "/api/secrets/ai", "")
	expect(t, "delete again", code, 404, body)
	code, body = e.do(ed, "GET", "/api/secrets", "")
	if body != `[{"host":"mail.y:465","name":"smtp"}]`+"\n" {
		t.Errorf("after delete: %d %s", code, body)
	}
}

func TestAPISecretValidation(t *testing.T) {
	e := newAPI(t)
	root := e.login("root")
	for _, c := range []struct{ name, body string }{
		{"bad%20name", `{"value":"v","host":"h:1"}`},
		{strings.Repeat("n", 65), `{"value":"v","host":"h:1"}`},
		{"ok", `{"value":"","host":"h:1"}`},
		{"ok", `{"value":"` + strings.Repeat("v", maxSecretLen+1) + `","host":"h:1"}`},
		{"ok", `{"value":"a\u0000b","host":"h:1"}`},
		{"ok", `{"value":"v","host":""}`},
		{"ok", `{"value":"v","host":"h:1 "}`},
		{"ok", `{"value":"v","host":"` + strings.Repeat("h", maxSecretHostLen+1) + `"}`},
		{"ok", `not json`},
	} {
		code, body := e.do(root, "PUT", "/api/secrets/"+c.name, c.body)
		expect(t, "put "+c.name+" "+c.body[:min(len(c.body), 40)], code, 400, body)
	}
	code, body := e.do(root, "PUT", "/api/secrets/ok", `{"value":"`+strings.Repeat("v", maxSecretLen)+`","host":"h:1"}`)
	expect(t, "value at the cap", code, 200, body)
}

func TestAPIProcessSettingsValidation(t *testing.T) {
	e := newAPI(t)
	root, ed := e.login("root"), e.login("ed")
	code, body := e.do(root, "PUT", "/api/secrets/mail", `{"value":"pw","host":"mail.x:587"}`)
	expect(t, "put secret", code, 200, body)
	for attrs, want := range map[string]int{
		`r:smtpTLS="ssl"`:                   400,
		`r:imapTLS="starttls"`:              201,
		`r:imapTLS="maybe"`:                 400,
		`r:smtpPort="587"`:                  201,
		`r:smtpPort="abc"`:                  400,
		`r:imapPort="70000"`:                400,
		`r:aiProvider="gemini"`:             400,
		`r:aiProvider="openai"`:             201,
		`r:aiFallback="no"`:                 400,
		`r:aiFallback="false"`:              201,
		`r:aiBaseURL="ftp://x"`:             400,
		`r:aiBaseURL="http://localhost/v1"`: 201,
		`r:smtpSecret="mail"`:               201,
		`r:imapSecret="nope"`:               400,
		`r:aiSecret="nope"`:                 400,
		`r:logEnabled="false"`:              201,
		`r:logEnabled="no"`:                 400,
		`r:logLevel="debug"`:                201,
		`r:logLevel="trace"`:                400,
		`r:logLevel="INFO"`:                 400,
	} {
		code, body := e.do(ed, "POST", "/api/processes", processBody(t, "p", withSettings(plainXML, attrs)))
		expect(t, attrs, code, want, body)
	}
}

// fakeSMTP is a minimal SMTP server on 127.0.0.1 that offers AUTH PLAIN but no STARTTLS.
// Each finished session sends its transcript to the returned channel.
func fakeSMTP(t *testing.T) (string, chan string) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	got := make(chan string, 10)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				var log strings.Builder
				r := bufio.NewReader(conn)
				fmt.Fprint(conn, "220 fake\r\n")
				for {
					line, err := r.ReadString('\n')
					if err != nil {
						return
					}
					log.WriteString(line)
					switch strings.ToUpper(strings.SplitN(strings.TrimSpace(line), " ", 2)[0]) {
					case "EHLO":
						fmt.Fprint(conn, "250-fake\r\n250 AUTH PLAIN\r\n")
					case "AUTH":
						fmt.Fprint(conn, "235 ok\r\n")
					case "DATA":
						fmt.Fprint(conn, "354 go\r\n")
						for line != ".\r\n" {
							if line, err = r.ReadString('\n'); err != nil {
								return
							}
							log.WriteString(line)
						}
						fmt.Fprint(conn, "250 ok\r\n")
					case "QUIT":
						fmt.Fprint(conn, "221 bye\r\n")
						got <- log.String()
						return
					default:
						fmt.Fprint(conn, "250 ok\r\n")
					}
				}
			}()
		}
	}()
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	return port, got
}

func mailXML(settings ...string) string {
	return withSettings(doc(start, `<bpmn:sendTask id="m" r:to="a@b.c" r:subject="hi" r:body="text"/>`, stop,
		flow("start", "m"), flow("m", "stop")), settings...)
}

func TestSendMailProcessSettings(t *testing.T) {
	port, got := fakeSMTP(t)
	s := newStore(t, nil)
	putSecret(t, s, "mail", "smtp-pw-123", "127.0.0.1:"+port)
	t.Setenv("SMTP_HOST", "192.0.2.1") // unreachable: the process settings must win
	settings := []string{`r:smtpHost="127.0.0.1"`, `r:smtpPort="` + port + `"`, `r:smtpTLS="none"`,
		`r:smtpUser="bob"`, `r:smtpSecret="mail"`, `r:smtpFrom="me@x.y"`}
	run, data := mustRun(t, s, mailXML(settings...))
	if run.Status != "ok" || data["mail_status"] != "sent" {
		t.Fatalf("run = %s", runJSON(t, run))
	}
	log := <-got
	auth := "AUTH PLAIN " + base64.StdEncoding.EncodeToString([]byte("\x00bob\x00smtp-pw-123"))
	for _, want := range []string{auth, "MAIL FROM:<me@x.y>", "RCPT TO:<a@b.c>", "Subject: hi", "text"} {
		if !strings.Contains(log, want) {
			t.Errorf("transcript lacks %q:\n%s", want, log)
		}
	}
	if strings.Contains(runJSON(t, run), "smtp-pw-123") {
		t.Errorf("run log holds the password: %s", runJSON(t, run))
	}

	// smtpTLS defaults to starttls, which is required: the fake does not offer it.
	run, _ = mustRun(t, s, mailXML(settings[0], settings[1], settings[5]))
	if run.Status != "failed" || !strings.Contains(run.Error, "does not offer STARTTLS") {
		t.Errorf("starttls required: %+v", run)
	}
}

func TestSendMailEnvFallback(t *testing.T) {
	port, got := fakeSMTP(t)
	t.Setenv("SMTP_HOST", "127.0.0.1")
	t.Setenv("SMTP_PORT", port)
	t.Setenv("SMTP_FROM", "env@x.y")
	t.Setenv("SMTP_USER", "")
	run, _ := mustRun(t, newStore(t, nil), mailXML())
	if run.Status != "ok" {
		t.Fatalf("run = %+v", run)
	}
	if log := <-got; !strings.Contains(log, "MAIL FROM:<env@x.y>") || strings.Contains(log, "AUTH") {
		t.Errorf("transcript:\n%s", log)
	}
}

func TestSecretHostBinding(t *testing.T) {
	s := newStore(t, nil)
	putSecret(t, s, "mail", "smtp-pw-123", "mail.example.com:587")
	putSecret(t, s, "ai", "ai-key-456", "https://api.anthropic.com")
	aiXML := func(settings ...string) string {
		return withSettings(doc(start, `<bpmn:serviceTask id="a" r:kind="ai" r:prompt="hi" r:outputVar="out"/>`, stop,
			flow("start", "a"), flow("a", "stop")), settings...)
	}
	cases := map[string]struct{ xml, want string }{
		"smtp other host": {mailXML(`r:smtpHost="evil.example.com"`, `r:smtpPort="587"`, `r:smtpUser="u"`, `r:smtpSecret="mail"`, `r:smtpFrom="a@b.c"`),
			"secret mail may only be sent to mail.example.com:587, not to evil.example.com:587"},
		"smtp other port": {mailXML(`r:smtpHost="mail.example.com"`, `r:smtpPort="25"`, `r:smtpUser="u"`, `r:smtpSecret="mail"`, `r:smtpFrom="a@b.c"`),
			"not to mail.example.com:25"},
		"ai other base URL": {aiXML(`r:aiBaseURL="http://127.0.0.1:9"`, `r:aiSecret="ai"`),
			"secret ai may only be sent to https://api.anthropic.com, not to http://127.0.0.1:9"},
		"ai openai with claude key": {aiXML(`r:aiProvider="openai"`, `r:aiModel="m"`, `r:aiBaseURL="https://api.anthropic.com.evil.io"`, `r:aiSecret="ai"`),
			"not to https://api.anthropic.com.evil.io"},
		"secret deleted since save": {aiXML(`r:aiSecret="gone"`), "secret gone does not exist"},
	}
	for name, c := range cases {
		run, _ := mustRun(t, s, c.xml)
		j := runJSON(t, run)
		if run.Status != "failed" || !strings.Contains(run.Error, c.want) {
			t.Errorf("%s: run = %s", name, j)
		}
		if strings.Contains(j, "smtp-pw-123") || strings.Contains(j, "ai-key-456") {
			t.Errorf("%s: run JSON holds a secret value: %s", name, j)
		}
	}
}

func TestScrubRemovesUsedSecrets(t *testing.T) {
	r := &runner{used: []string{"k3y"}}
	step := &Step{Inputs: map[string]string{"a": "x k3y"}, Outputs: map[string]string{"b": "k3yk3y"}}
	writes := map[string]string{"c": "k3y", "d": "clean", "x-k3y": "1"}
	err := r.scrub(step, writes, fmt.Errorf("server said k3y"))
	if step.Inputs["a"] != "x [secret]" || step.Outputs["b"] != "[secret][secret]" || writes["c"] != "[secret]" ||
		writes["d"] != "clean" || len(writes) != 2 || err.Error() != "server said [secret]" {
		t.Errorf("inputs=%v outputs=%v writes=%v err=%v", step.Inputs, step.Outputs, writes, err)
	}
}
