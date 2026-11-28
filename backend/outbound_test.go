package main

import (
	"net/http"
	"net/netip"
	"reflect"
	"strings"
	"testing"
)

func TestInternalAddr(t *testing.T) {
	for addr, want := range map[string]bool{
		"127.0.0.1": true, "127.255.255.254": true, "::1": true, // loopback
		"10.1.2.3": true, "172.16.0.1": true, "172.31.255.255": true, "192.168.1.1": true, "fc00::1": true, "fdff::1": true, // private
		"169.254.169.254": true, "fe80::1": true, "fe80::1%eth0": true, // link-local, with the metadata address
		"0.0.0.0": true, "0.1.2.3": true, "::": true, // unspecified, "this network"
		"224.0.0.1": true, "ff02::1": true, // multicast
		"100.64.0.1": true, "100.127.255.255": true, // CGNAT
		"::ffff:127.0.0.1": true, "::ffff:10.0.0.1": true, "::ffff:169.254.169.254": true, // IPv4-mapped
		"172.32.0.1": false, "100.128.0.1": false, "::ffff:8.8.8.8": false, "8.8.8.8": false, "93.184.216.34": false,
		"2001:4860:4860::8888": false,
	} {
		if got := internalAddr(netip.MustParseAddr(addr)); got != want {
			t.Errorf("internalAddr(%s) = %v, want %v", addr, got, want)
		}
	}
	if !internalAddr(netip.Addr{}) {
		t.Error("an invalid address must count as internal")
	}
}

func TestParseAllow(t *testing.T) {
	a, err := parseAllow("mail.corp.lan, 10.1.2.3/8\n::1\tLocalHost.\r\nmy_host,192.168.7.7")
	want := allowList{hosts: []string{"mail.corp.lan", "localhost", "my_host"},
		nets: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("::1/128"), netip.MustParsePrefix("192.168.7.7/32")}}
	if err != nil || !reflect.DeepEqual(a, want) {
		t.Fatalf("parseAllow = %+v (%v), want %+v", a, err, want)
	}
	for _, c := range []struct {
		host, ip string
		want     bool
	}{
		{"MAIL.corp.lan.", "172.16.0.9", true}, // by name, whatever it resolves to
		{"other.corp.lan", "172.16.0.9", false},
		{"other.corp.lan", "10.200.0.1", true}, // by range
		{"x", "::ffff:10.200.0.1", true},
		{"x", "11.0.0.1", false},
		{"x", "192.168.7.7", true},
		{"x", "192.168.7.8", false},
		{"x", "::1", true},
		{"x", "127.0.0.1", false},
	} {
		if got := a.allows(c.host, netip.MustParseAddr(c.ip)); got != c.want {
			t.Errorf("allows(%s, %s) = %v, want %v", c.host, c.ip, got, c.want)
		}
	}
	if a, err := parseAllow(" ,\n"); err != nil || a.hosts != nil || a.nets != nil {
		t.Errorf("empty list = %+v (%v)", a, err)
	}
	for _, bad := range []string{"10.0.0.0/33", "10.0.0", "http://x", "host/24", "::ffff:10.0.0.1", "::ffff:10.0.0.0/104",
		"fe80::1%eth0", "a\x00b", "-x", "x-", "*.corp.lan", strings.Repeat("a", 254)} {
		if _, err := parseAllow("ok.example, " + bad); err == nil || !strings.Contains(err.Error(), "must be") {
			t.Errorf("parseAllow(%q): err = %v, want an error", bad, err)
		}
	}
}

// blocked fails the test unless run failed on the outbound filter with the hint for host.
func blocked(t *testing.T, what string, run *Run, host string) {
	t.Helper()
	want := "is an internal address: an admin can add " + host + " to Settings → Outbound allow-list"
	if run.Status != "failed" || !strings.Contains(run.Error, want) {
		t.Errorf("%s: run = %s, want an error with %q", what, runJSON(t, run), want)
	}
}

// The finding S-M1: a process must not reach internal addresses, whichever element connects.
func TestOutboundBlocksInternal(t *testing.T) {
	hit := func(w http.ResponseWriter, r *http.Request) { w.Write([]byte("internal secret")) }
	api := newFakeHTTP(t, hit)
	port := strings.TrimPrefix(api.URL, "http://127.0.0.1:")
	s := newStore(t, nil)
	setGlobal(t, s, map[string]string{"outboundAllow": ""}) // as installed: no exception
	get := func(url string) *Run {
		run, _ := mustRun(t, s, httpTask(`r:timeoutSec="5"`, in("url", "text", url), out("body", "body")))
		return run
	}
	for url, host := range map[string]string{
		api.URL:                             "127.0.0.1",
		"http://[::1]:" + port:              "::1",
		"http://169.254.169.254/latest/":    "169.254.169.254",
		"http://10.0.0.1/":                  "10.0.0.1",
		"http://192.168.0.1:8080/":          "192.168.0.1",
		"http://100.64.0.1/":                "100.64.0.1",
		"http://0.0.0.0:" + port:            "0.0.0.0",
		"http://[::ffff:127.0.0.1]:" + port: "::ffff:127.0.0.1",
		"http://localhost:" + port:          "localhost", // a name that resolves to an internal address
	} {
		run := get(url)
		blocked(t, url, run, host)
		if strings.Contains(runJSON(t, run), "internal secret") {
			t.Errorf("%s: the run holds the response: %s", url, runJSON(t, run))
		}
	}
	// A process cannot allow itself anything: the setting is global only.
	run, _ := mustRun(t, s, withSettings(httpTask("", in("url", "text", api.URL)), `r:outboundAllow="127.0.0.1"`))
	blocked(t, "outboundAllow as a process setting", run, "127.0.0.1")
	if api.count() != 0 {
		t.Fatalf("the internal server got %d requests, want 0", api.count())
	}

	// Allowed by name. A redirect from the allowed server to another internal address is still refused.
	other := newFakeHTTP(t, hit)
	front := newFakeHTTP(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect" {
			http.Redirect(w, r, other.URL, http.StatusFound)
		}
	})
	frontURL := "http://LocalHost:" + strings.TrimPrefix(front.URL, "http://127.0.0.1:")
	setGlobal(t, s, map[string]string{"outboundAllow": "example.org\nlocalhost"})
	if run := get(frontURL); run.Status != "ok" {
		t.Errorf("allowed by name: run = %s", runJSON(t, run))
	}
	blocked(t, "redirect to an internal address", get(frontURL+"/redirect"), "127.0.0.1")
	blocked(t, "the same server by its address", get(front.URL), "127.0.0.1")
	if front.count() != 2 || other.count() != 0 {
		t.Errorf("requests: front %d (want 2), redirect target %d (want 0)", front.count(), other.count())
	}

	// Allowed by range, and only inside it.
	setGlobal(t, s, map[string]string{"outboundAllow": "10.0.0.0/8, 127.0.0.0/30"})
	if run := get(other.URL); run.Status != "ok" || other.count() != 1 {
		t.Errorf("allowed by range: run = %s, requests = %d", runJSON(t, run), other.count())
	}
	blocked(t, "outside the range", get("http://127.0.0.9:"+port), "127.0.0.9")
}

// The mail and AI servers of the settings pass the same filter, also when the process names them.
func TestOutboundBlocksInternalSettings(t *testing.T) {
	smtpPort, mails := fakeSMTP(t)
	imapPort, _, accepts := imapServer(t)
	ai := newFakeAPI(t, 200, claudeReply)
	s := newStore(t, map[string]string{"tone": "", "what": ""})
	putSecret(t, s, "imap", "imap-pw-789", "127.0.0.1:"+imapPort)
	putSecret(t, s, "claude", "sk-claude-123", ai.URL)
	mail := mailXML(`r:smtpHost="127.0.0.1"`, `r:smtpPort="`+smtpPort+`"`, `r:smtpTLS="none"`, `r:smtpFrom="me@x.y"`)
	receive := receiveXML(imapPort, `<bpmn:receiveTask id="r" r:outputVar="mail" r:timeoutSec="5"/>`)
	cases := map[string]string{
		"smtpHost":           mail,
		"imapHost":           receive,
		"aiBaseURL (openai)": aiXML(aiTask, `r:aiProvider="openai"`, `r:aiBaseURL="`+ai.URL+`"`, `r:aiModel="m"`),
		"aiBaseURL (claude)": aiXML(aiTask, `r:aiBaseURL="`+ai.URL+`"`, `r:aiSecret="claude"`),
	}
	setGlobal(t, s, map[string]string{"outboundAllow": "192.168.0.0/16, mail.example.org"})
	for what, xml := range cases {
		run, _ := mustRun(t, s, xml)
		blocked(t, what, run, "127.0.0.1")
	}
	ai.mu.Lock()
	aiPath := ai.path
	ai.mu.Unlock()
	if len(mails) != 0 || len(accepts) != 0 || aiPath != "" {
		t.Fatalf("connections: smtp %d, imap %d, ai path %q; want none", len(mails), len(accepts), aiPath)
	}
	setGlobal(t, s, map[string]string{"outboundAllow": "127.0.0.1"})
	for what, xml := range map[string]string{"smtpHost": mail, "aiBaseURL (claude)": cases["aiBaseURL (claude)"]} {
		if run, _ := mustRun(t, s, xml); run.Status != "ok" {
			t.Errorf("%s, allowed: run = %s", what, runJSON(t, run))
		}
	}
	// The fake answers in Claude's format: the openai client gets through and fails on the reply.
	if run, _ := mustRun(t, s, cases["aiBaseURL (openai)"]); !strings.Contains(run.Error, "openai response has no choices") {
		t.Errorf("aiBaseURL (openai), allowed: run = %s", runJSON(t, run))
	}
	// The mailbox is empty, so an allowed receive_mail connects and then times out.
	fastPolls(t)
	run, _ := mustRun(t, s, receive)
	if !strings.Contains(run.Error, "no matching unseen mail") || len(accepts) == 0 {
		t.Errorf("imapHost, allowed: run = %s, connections = %d", runJSON(t, run), len(accepts))
	}
}

// An upgrade keeps the internal mail and AI servers of the global settings reachable, once.
func TestSeedOutboundAllow(t *testing.T) {
	sys := captureSystemLog(t)
	dir := t.TempDir()
	s, err := NewStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	if m, err := s.LoadSettings(); err != nil || len(m) != 0 {
		t.Fatalf("a new installation: settings = %v (%v), want none", m, err)
	}
	// As an installation from before the filter: settings, but no seed yet.
	old := map[string]string{"smtpHost": "10.0.0.5", "imapHost": "93.184.216.34", "aiBaseURL": "http://localhost:11434/v1",
		"aiProvider": "openai", "aiModel": "m"}
	if _, err := s.SaveSettings(old, "root"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`DELETE FROM meta WHERE key = 'outbound_seed'`); err != nil {
		t.Fatal(err)
	}
	if s, err = NewStore(dir); err != nil {
		t.Fatal(err)
	}
	m, err := s.LoadSettings()
	if err != nil || m["outboundAllow"] != "10.0.0.5, localhost" || len(m) != len(old)+1 {
		t.Fatalf("after the upgrade: settings = %v (%v)", m, err)
	}
	wantLines(t, "upgrade", sys.String(), []string{`were added to the setting outboundAllow" hosts="10.0.0.5, localhost"`}, nil)
	// An admin who empties the list is not overruled by the next start.
	delete(m, "outboundAllow")
	if _, err := s.SaveSettings(m, "root"); err != nil {
		t.Fatal(err)
	}
	if s, err = NewStore(dir); err != nil {
		t.Fatal(err)
	}
	if m, err := s.LoadSettings(); err != nil || m["outboundAllow"] != "" {
		t.Errorf("second start: settings = %v (%v), want no outboundAllow", m, err)
	}
}

func TestAPISettingsOutboundAllow(t *testing.T) {
	e := newAPI(t)
	root, ed := e.login("root"), e.login("ed")
	for body, want := range map[string]string{
		`{"outboundAllow":"10.0.0.0/33"}`:                              `outboundAllow: entry \"10.0.0.0/33\" must be a host name, an IP address or a CIDR range`,
		`{"outboundAllow":"ok.example, 10.0.0"}`:                       `outboundAllow: entry \"10.0.0\" must be`,
		`{"outboundAllow":"http://localhost:80"}`:                      `outboundAllow: entry`,
		`{"outboundAllow":"a\u0000b"}`:                                 `outboundAllow: entry`,
		`{"outboundAllow":"::ffff:127.0.0.1"}`:                         `must be a plain IPv4 or IPv6 address or range`,
		`{"outboundAllow":"` + strings.Repeat("a.example,", 51) + `"}`: "outboundAllow must be at most 500 bytes",
	} {
		code, got := e.do(root, "PUT", "/api/settings", body)
		if code != 400 || !strings.Contains(got, want) {
			t.Errorf("%s: %d %s, want 400 with %q", body, code, got, want)
		}
	}
	const list = `{"outboundAllow":"mail.corp.lan\n10.0.0.0/8, ::1"}`
	code, body := e.do(ed, "PUT", "/api/settings", list)
	expect(t, "editor", code, 403, body)
	code, body = e.do(root, "PUT", "/api/settings", list)
	if code != 200 || !strings.Contains(body, `"outboundAllow":"mail.corp.lan\n10.0.0.0/8, ::1"`) {
		t.Errorf("valid list: %d %s", code, body)
	}
}
