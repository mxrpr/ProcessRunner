package main

import (
	"bytes"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapserver"
	"github.com/emersion/go-imap/v2/imapserver/imapmemserver"
)

// acceptCounter reports every accepted connection on n.
type acceptCounter struct {
	net.Listener
	n chan struct{}
}

func (l acceptCounter) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err == nil {
		l.n <- struct{}{}
	}
	return c, err
}

// imapServer starts an in-memory IMAP server with user bob and an empty INBOX.
// It returns the port, the user (to append mails) and a channel that gets a value per connection.
func imapServer(t *testing.T) (string, *imapmemserver.User, chan struct{}) {
	mem := imapmemserver.New()
	user := imapmemserver.NewUser("bob", "imap-pw-789")
	if err := user.Create("INBOX", nil); err != nil {
		t.Fatal(err)
	}
	mem.AddUser(user)
	srv := imapserver.New(&imapserver.Options{
		NewSession: func(*imapserver.Conn) (imapserver.Session, *imapserver.GreetingData, error) {
			return mem.NewSession(), nil, nil
		},
		Caps:         imap.CapSet{imap.CapIMAP4rev1: {}},
		InsecureAuth: true,
		Logger:       nopLogger{},
	})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	accepts := make(chan struct{}, 1000)
	go srv.Serve(acceptCounter{ln, accepts})
	t.Cleanup(func() { srv.Close() })
	_, port, _ := net.SplitHostPort(ln.Addr().String())
	return port, user, accepts
}

type nopLogger struct{}

func (nopLogger) Printf(string, ...any) {}

func appendMail(t *testing.T, u *imapmemserver.User, from, subject, rest string) {
	t.Helper()
	raw := "From: " + from + "\r\nSubject: " + subject + "\r\nDate: Mon, 02 Jan 2006 15:04:05 +0000\r\n" + rest
	if _, err := u.Append("INBOX", bytes.NewReader([]byte(raw)), &imap.AppendOptions{}); err != nil {
		t.Fatal(err)
	}
}

func unseen(t *testing.T, u *imapmemserver.User) uint32 {
	t.Helper()
	st, err := u.Status("INBOX", &imap.StatusOptions{NumUnseen: true})
	if err != nil {
		t.Fatal(err)
	}
	return *st.NumUnseen
}

// fastPolls makes timeoutSec and pollSec count in 10 ms steps for this test.
func fastPolls(t *testing.T) {
	pollUnit = 10 * time.Millisecond
	t.Cleanup(func() { pollUnit = time.Second })
}

func receiveXML(port, task string) string {
	return withSettings(doc(start, task, stop, flow("start", "r"), flow("r", "stop")),
		`r:imapHost="127.0.0.1"`, `r:imapPort="`+port+`"`, `r:imapUser="bob"`, `r:imapSecret="imap"`, `r:imapTLS="none"`)
}

func TestReceiveMailFiltersOldestAndMarksSeen(t *testing.T) {
	port, user, _ := imapServer(t)
	s := newStore(t, nil)
	putSecret(t, s, "imap", "imap-pw-789", "127.0.0.1:"+port)
	appendMail(t, user, "alice@x.y", "Invoice 0", "\r\nfrom alice")
	appendMail(t, user, "bob@x.y", "Hello", "\r\nwrong subject")
	appendMail(t, user, "Bob <bob@x.y>", "Invoice 1", "Content-Type: multipart/alternative; boundary=b\r\n\r\n"+
		"--b\r\nContent-Type: text/html\r\n\r\n<p>html</p>\r\n--b\r\nContent-Type: text/plain; charset=utf-8\r\n\r\nfirst invoice\r\n--b--\r\n")
	appendMail(t, user, "bob@x.y", "Invoice 2", "\r\nsecond invoice")
	xml := receiveXML(port, `<bpmn:receiveTask id="r" r:from="bob" r:subject="Invoice" r:outputVar="mail" r:timeoutSec="5"/>`)

	run, data := mustRun(t, s, xml)
	if run.Status != "ok" {
		t.Fatalf("run = %s", runJSON(t, run))
	}
	want := map[string]string{"mail_from": "bob@x.y", "mail_subject": "Invoice 1", "mail_body": "first invoice",
		"mail_date": "2006-01-02T15:04:05Z"}
	for k, v := range want {
		if data[k] != v {
			t.Errorf("%s = %q, want %q", k, data[k], v)
		}
	}
	if strings.Contains(runJSON(t, run), "imap-pw-789") {
		t.Errorf("run log holds the password")
	}
	// Invoice 1 is \Seen now, so the next run takes Invoice 2.
	if run, data = mustRun(t, s, xml); run.Status != "ok" || data["mail_subject"] != "Invoice 2" || data["mail_body"] != "second invoice" {
		t.Errorf("second run: %s data=%v", runJSON(t, run), data)
	}
	if n := unseen(t, user); n != 2 {
		t.Errorf("unseen = %d, want 2 (alice's and the Hello mail)", n)
	}
}

func TestReceiveMailLaterPoll(t *testing.T) {
	fastPolls(t)
	port, user, accepts := imapServer(t)
	s := newStore(t, nil)
	putSecret(t, s, "imap", "imap-pw-789", "127.0.0.1:"+port)
	go func() {
		<-accepts
		<-accepts // the second poll started, so the first one found nothing
		appendMail(t, user, "carol@x.y", "Late", "\r\nlate body")
	}()
	run, data := mustRun(t, s, receiveXML(port, `<bpmn:receiveTask id="r" r:outputVar="m" r:pollSec="2" r:timeoutSec="1000"/>`))
	if run.Status != "ok" || data["m_subject"] != "Late" || data["m_from"] != "carol@x.y" {
		t.Errorf("run = %s data=%v", runJSON(t, run), data)
	}
}

func TestReceiveMailTimeout(t *testing.T) {
	fastPolls(t)
	port, user, _ := imapServer(t)
	s := newStore(t, nil)
	putSecret(t, s, "imap", "imap-pw-789", "127.0.0.1:"+port)
	appendMail(t, user, "bob@x.y", "Other", "\r\nnot matching")
	xml := receiveXML(port, `<bpmn:receiveTask id="r" r:subject="Invoice" r:outputVar="m" r:pollSec="2" r:timeoutSec="10"/>`)
	run, data := mustRun(t, s, strings.Replace(xml, `r:imapTLS="none"`, `r:imapTLS="none" r:logLevel="debug"`, 1))
	if run.Status != "failed" || !strings.Contains(run.Error, "no matching unseen mail within 10s") || data["m_subject"] != "" {
		t.Errorf("run = %s data=%v", runJSON(t, run), data)
	}
	wantLines(t, "process log", readLog(t, s, "p1"), []string{
		`level=DEBUG msg="receive_mail poll" run=` + run.ID + ` node=r type=receive_mail poll=1 found=false`,
		`level=WARN msg="receive_mail gave up: no matching unseen mail" run=` + run.ID + ` node=r type=receive_mail timeoutSec=10`,
	}, []string{"imap-pw-789"})
	if n := unseen(t, user); n != 1 {
		t.Errorf("unseen = %d, want 1: a non-matching mail must stay unseen", n)
	}
}

func TestReceiveMailSettingsErrors(t *testing.T) {
	s := newStore(t, nil)
	putSecret(t, s, "imap", "imap-pw-789", "mail.x:143")
	task := `<bpmn:receiveTask id="r" r:outputVar="m"/>`
	xml := func(settings ...string) string {
		return withSettings(doc(start, task, stop, flow("start", "r"), flow("r", "stop")), settings...)
	}
	for want, x := range map[string]string{
		"needs the process settings imapHost": xml(`r:imapUser="bob"`, `r:imapSecret="imap"`),
		"only allowed for localhost":          xml(`r:imapHost="mail.x"`, `r:imapUser="bob"`, `r:imapSecret="imap"`, `r:imapTLS="none"`),
		"not to mail.x:993":                   xml(`r:imapHost="mail.x"`, `r:imapUser="bob"`, `r:imapSecret="imap"`),
	} {
		if run, _ := mustRun(t, s, x); run.Status != "failed" || !strings.Contains(run.Error, want) {
			t.Errorf("want %q: run = %+v", want, run)
		}
	}
}

func TestParseReceiveMail(t *testing.T) {
	for want, task := range map[string]string{
		"outputVar":  `<bpmn:receiveTask id="r"/>`,
		"pollSec":    `<bpmn:receiveTask id="r" r:outputVar="m" r:pollSec="1"/>`,
		"timeoutSec": `<bpmn:receiveTask id="r" r:outputVar="m" r:timeoutSec="3601"/>`,
	} {
		if _, err := parseBPMN(doc(start, task, stop, flow("start", "r"), flow("r", "stop"))); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v", task, err)
		}
	}
}

func TestTextBody(t *testing.T) {
	html := "Content-Type: text/html\r\n\r\n<p>only html</p>"
	for raw, want := range map[string]string{
		"Subject: x\r\n\r\nplain without content type": "plain without content type",
		html: html,
		"Content-Type: multipart/mixed; boundary=b\r\n\r\n--b\r\nContent-Type: text/plain\r\nContent-Disposition: attachment\r\n\r\nfile\r\n" +
			"--b\r\nContent-Type: text/plain\r\n\r\ninline text\r\n--b--\r\n": "inline text",
	} {
		if got := textBody([]byte(raw)); got != want {
			t.Errorf("textBody(%q) = %q, want %q", raw, got, want)
		}
	}
	big := "Content-Type: text/plain\r\n\r\n" + strings.Repeat("a", maxOutput+10)
	if got := textBody([]byte(big)); len(got) != maxOutput {
		t.Errorf("len = %d, want %d", len(got), maxOutput)
	}
}
