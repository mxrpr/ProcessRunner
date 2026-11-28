package main

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// testClock makes l count time from a fixed start plus the returned offset.
func testClock(l *loginLimiter) *atomic.Int64 {
	var offset atomic.Int64
	start := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	l.mu.Lock()
	l.now = func() time.Time { return start.Add(time.Duration(offset.Load())) }
	l.mu.Unlock()
	return &offset
}

func TestLoginLimiter(t *testing.T) {
	l := &loginLimiter{m: map[string]loginCount{}}
	clock := testClock(l)
	for i := range maxLoginFailures {
		if wait := l.start("user a", "client 1"); wait != 0 {
			t.Fatalf("attempt %d: wait = %v, want 0", i+1, wait)
		}
	}
	for keys, want := range map[[2]string]time.Duration{
		{"user a", "client 2"}: loginWindow, // the user, from another address
		{"user b", "client 1"}: loginWindow, // the address, for another user
		{"user b", "client 2"}: 0,
	} {
		if wait := l.start(keys[0], keys[1]); wait != want {
			t.Errorf("%v: wait = %v, want %v", keys, wait, want)
		}
	}
	// A refused attempt is not counted: it did not move anyone's window or count.
	if c := l.m["client 2"]; c.n != 1 {
		t.Errorf("client 2 has %d attempts, want 1", c.n)
	}
	clock.Store(int64(loginWindow - time.Second))
	if wait := l.start("user a", "client 1"); wait != time.Second {
		t.Errorf("one second before the end of the window: wait = %v, want 1s", wait)
	}
	clock.Store(int64(loginWindow))
	if wait := l.start("user a", "client 1"); wait != 0 {
		t.Errorf("after the window: wait = %v, want 0", wait)
	}

	// A success resets the user and does not count for the address.
	for range maxLoginFailures - 1 {
		l.start("user c", "client 3")
	}
	if wait := l.start("user c", "client 3"); wait != 0 {
		t.Fatalf("tenth attempt: wait = %v, want 0", wait)
	}
	l.succeeded("user c", "client 3")
	if u, c := l.m["user c"], l.m["client 3"]; u.n != 0 || c.n != maxLoginFailures-1 {
		t.Errorf("after a success: user %d, client %d; want 0, %d", u.n, c.n, maxLoginFailures-1)
	}
	if wait := l.start("user c", "client 3"); wait != 0 {
		t.Errorf("after a success: wait = %v, want 0", wait)
	}
	if wait := l.start("user c", "client 3"); wait != loginWindow {
		t.Errorf("the address after ten failures and one success: wait = %v, want %v", wait, loginWindow)
	}
}

// The table of counts is bounded: full, it refuses new keys until windows end.
func TestLoginLimiterBounded(t *testing.T) {
	l := &loginLimiter{m: map[string]loginCount{}}
	clock := testClock(l)
	for i := range maxLoginKeys / 2 {
		if wait := l.start(fmt.Sprint("user ", i), fmt.Sprint("client ", i)); wait != 0 {
			t.Fatalf("attempt %d: wait = %v, want 0", i, wait)
		}
	}
	if wait := l.start("user x", "client x"); wait != loginWindow || len(l.m) != maxLoginKeys {
		t.Errorf("full: wait = %v, %d keys; want %v, %d", wait, len(l.m), loginWindow, maxLoginKeys)
	}
	clock.Store(int64(loginWindow))
	if wait := l.start("user x", "client x"); wait != 0 || len(l.m) != 2 {
		t.Errorf("after the windows: wait = %v, %d keys; want 0, 2", wait, len(l.m))
	}
}

func TestClientKey(t *testing.T) {
	for addr, want := range map[string]string{
		"192.0.2.7:51234":            "192.0.2.7",
		"192.0.2.8:51234":            "192.0.2.8",
		"[2001:db8:1:2:3:4:5:6]:443": "2001:db8:1:2::/64",
		"[2001:db8:1:2:ffff::1]:443": "2001:db8:1:2::/64", // the same line
		"[2001:db8:1:3::1]:443":      "2001:db8:1:3::/64",
		"[::ffff:192.0.2.7]:80":      "192.0.2.7",
		"[fe80::1%eth0]:80":          "fe80::/64",
		"not an address":             "not an address",
	} {
		if got := clientKey(addr); got != want {
			t.Errorf("clientKey(%s) = %s, want %s", addr, got, want)
		}
	}
}

// postLogin logs in with a password and returns the response, its body closed.
func (e *apiEnv) postLogin(user, password string, header ...string) *http.Response {
	e.t.Helper()
	req, err := http.NewRequest("POST", e.srv.URL+"/api/login", strings.NewReader(`{"username":"`+user+`","password":"`+password+`"}`))
	if err != nil {
		e.t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	resp.Body.Close()
	return resp
}

// The finding S-M4: failed logins are limited per user name and per client address.
func TestLoginThrottled(t *testing.T) {
	sys := captureSystemLog(t)
	e := newAPI(t)
	clock := testClock(&e.a.logins)
	if code := e.postLogin("vi", "password-vi").StatusCode; code != 200 {
		t.Fatalf("login: status %d, want 200", code)
	}
	for i := range maxLoginFailures {
		if code := e.postLogin("vi", "wrong").StatusCode; code != 401 {
			t.Fatalf("failed login %d: status %d, want 401", i+1, code)
		}
	}
	// Refused before the password is looked at, also for another user from this address, and whatever
	// address the client claims to come from.
	for _, user := range []string{"vi", "ed"} {
		resp := e.postLogin(user, "password-"+user, "X-Forwarded-For", "203.0.113.9")
		if resp.StatusCode != 429 || resp.Header.Get("Retry-After") != "900" || len(resp.Cookies()) != 0 {
			t.Errorf("%s after ten failures: status %d, Retry-After %q, %d cookies; want 429, 900, none",
				user, resp.StatusCode, resp.Header.Get("Retry-After"), len(resp.Cookies()))
		}
	}
	wantLines(t, "log", sys.String(), []string{`level=WARN msg="login throttled" user=ed remote=127.0.0.1:`}, nil)
	clock.Store(int64(loginWindow - 90*time.Second + 1))
	if resp := e.postLogin("vi", "password-vi"); resp.StatusCode != 429 || resp.Header.Get("Retry-After") != "90" {
		t.Errorf("late in the window: status %d, Retry-After %q; want 429, 90 (rounded up)", resp.StatusCode, resp.Header.Get("Retry-After"))
	}
	clock.Store(int64(loginWindow))
	if code := e.postLogin("vi", "password-vi").StatusCode; code != 200 {
		t.Errorf("after the window: status %d, want 200", code)
	}
}

// The finding S-M3: COOKIE_SECURE=true marks the session cookie Secure, at login and at logout.
func TestCookieSecure(t *testing.T) {
	e := newAPI(t)
	for env, want := range map[string]bool{"": false, "false": false, "true": true} {
		t.Setenv("COOKIE_SECURE", env)
		resp := e.postLogin("vi", "password-vi")
		req, _ := http.NewRequest("POST", e.srv.URL+"/api/logout", nil)
		out, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		out.Body.Close()
		for what, cookies := range map[string][]*http.Cookie{"login": resp.Cookies(), "logout": out.Cookies()} {
			if len(cookies) != 1 || cookies[0].Name != sessionCookie || cookies[0].Secure != want || !cookies[0].HttpOnly {
				t.Errorf("COOKIE_SECURE=%q, %s: cookies = %+v, want one session cookie with Secure=%v", env, what, cookies, want)
			}
		}
	}
}

func TestExposed(t *testing.T) {
	for addr, want := range map[string]bool{
		"127.0.0.1:8080": false, "localhost:8080": false, "[::1]:8080": false, "127.0.0.2:80": false,
		"0.0.0.0:8080": true, ":8080": true, "[::]:8080": true, "192.168.1.5:8080": true, "runner.example:8080": true,
		"8080": true,
	} {
		if got := exposed(addr); got != want {
			t.Errorf("exposed(%q) = %v, want %v", addr, got, want)
		}
	}
}

// O-M3, S-L4: the first admin password is in a file only its owner can read, not in the log, and the file
// goes once that admin's password is changed; another user's new password keeps it.
func TestInitialAdminPasswordFile(t *testing.T) {
	e := newAPI(t)
	path := filepath.Join(e.s.dir, initialAdminFile)
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("password file: %v (%v), want mode 0600", info, err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	pw := strings.TrimSuffix(string(b), "\n")
	code, body := e.do("", "POST", "/api/login", `{"username":"admin","password":"`+pw+`"}`)
	expect(t, "login with the file's password", code, 200, body)

	root := e.login("root")
	code, body = e.do(root, "PUT", "/api/users/ed", `{"password":"another-password"}`)
	expect(t, "new password of ed", code, 204, body)
	code, body = e.do(root, "PUT", "/api/users/admin", `{"role":"admin"}`)
	expect(t, "role of admin", code, 204, body)
	if _, err := os.Stat(path); err != nil {
		t.Errorf("file after other changes: %v, want it kept", err)
	}
	code, body = e.do(root, "PUT", "/api/users/admin", `{"password":"a-new-password"}`)
	expect(t, "new password of admin", code, 204, body)
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("file after the admin's new password: %v, want it deleted", err)
	}
}

// A file left from an earlier database is replaced by the password of the new admin.
func TestInitialAdminPasswordReplacesOldFile(t *testing.T) {
	s := newStore(t, nil)
	path := filepath.Join(s.dir, initialAdminFile)
	if err := os.WriteFile(path, []byte("old-password\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	a, err := NewAuth(s)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	info, serr := os.Stat(path)
	if err != nil || serr != nil || info.Mode().Perm() != 0o600 || string(b) == "old-password\n" {
		t.Fatalf("file = %q, %v (%v, %v)", b, info, err, serr)
	}
	if _, _, ok := a.Login("admin", strings.TrimSuffix(string(b), "\n")); !ok {
		t.Error("the password in the file does not log in")
	}
}

// T-M2: a session ends sessionTTL after the login (401 from then on), and the next login sweeps the expired
// sessions out of the map.
func TestSessionExpiry(t *testing.T) {
	e := newAPI(t)
	var offset atomic.Int64
	start := time.Now()
	e.a.mu.Lock()
	e.a.now = func() time.Time { return start.Add(time.Duration(offset.Load())) }
	e.a.mu.Unlock()
	vi, ed := e.login("vi"), e.login("ed")
	offset.Store(int64(sessionTTL)) // the last moment of both sessions
	code, body := e.do(vi, "GET", "/api/me", "")
	expect(t, "at the end of the session", code, 200, body)

	offset.Store(int64(sessionTTL + time.Second))
	code, body = e.do(vi, "GET", "/api/me", "")
	expect(t, "after the end of the session", code, 401, body)
	e.a.mu.Lock()
	n := len(e.a.sessions)
	e.a.mu.Unlock()
	if n != 1 { // vi's was dropped when it was used; ed's is still in the map
		t.Errorf("%d sessions before the next login, want 1", n)
	}
	root := e.login("root")
	e.a.mu.Lock()
	_, edKept := e.a.sessions[ed]
	n = len(e.a.sessions)
	e.a.mu.Unlock()
	if n != 1 || edKept {
		t.Errorf("after a login: %d sessions (ed's kept: %v), want only the new one", n, edKept)
	}
	code, body = e.do(root, "GET", "/api/me", "")
	expect(t, "new session", code, 200, body)
}
