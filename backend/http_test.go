package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// fakeHTTP records every request it gets and answers with handle.
type fakeHTTP struct {
	*httptest.Server
	mu   sync.Mutex
	reqs []*http.Request
	body []string
}

func newFakeHTTP(t *testing.T, handle http.HandlerFunc) *fakeHTTP {
	f := &fakeHTTP{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.reqs, f.body = append(f.reqs, r.Clone(r.Context())), append(f.body, string(b))
		f.mu.Unlock()
		handle(w, r)
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *fakeHTTP) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.reqs)
}

func httpTask(attrs string, io ...string) string {
	return oneStep(withIO("serviceTask", "t", `r:kind="http" `+attrs, io...))
}

func TestHTTPGetJSONAndHeaders(t *testing.T) {
	api := newFakeHTTP(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Rate", "5")
		w.Header().Add("X-Multi", "a")
		w.Header().Add("X-Multi", "b")
		io.WriteString(w, `{"full_name":"golang/go","n":12345678901234567890,"items":[{"id":7,"tags":["<a>"]},{"id":8}]}`)
	})
	s := newStore(t, map[string]string{"repo": "old"})
	run, data := mustRun(t, s, httpTask("", in("url", "text", api.URL+"/repos/x"),
		out("status", "code"), out("json:full_name", "name"), out("json:items.1.id", "id"),
		out("json:items.0", "item"), out("json:n", "n"), out("json:items.5.id", "repo"),
		out("header:X-Rate", "rate"), out("header:X-Multi", "multi"), out("header:X-Missing", "missing")))
	if run.Status != "ok" {
		t.Fatalf("run = %s", runJSON(t, run))
	}
	want := map[string]string{"code": "200", "name": "golang/go", "id": "8", "item": `{"id":7,"tags":["<a>"]}`,
		"n": "12345678901234567890", "rate": "5", "multi": "a, b", "repo": "old"} // a missing path or header is not written
	if !mapsEqual(data, want) {
		t.Errorf("data = %v, want %v", data, want)
	}
	if r := api.reqs[0]; r.Method != "GET" || r.URL.Path != "/repos/x" || r.Header.Get("Authorization") != "" {
		t.Errorf("request %s %s auth=%q", r.Method, r.URL.Path, r.Header.Get("Authorization"))
	}
}

func TestHTTPPostBodyAndHeaders(t *testing.T) {
	api := newFakeHTTP(t, func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(201) })
	s := newStore(t, map[string]string{"q": "hi"})
	run, data := mustRun(t, s, httpTask("", in("url", "text", api.URL+"/gen"), in("method", "text", "post"),
		in("headers", "text", "Content-Type: application/json&#10;&#10;X-Trace:  a:b "),
		in("body", "text", `{&quot;prompt&quot;:&quot;${q}&quot;}`), out("status", "code")))
	if run.Status != "ok" || data["code"] != "201" {
		t.Fatalf("data=%v run=%s", data, runJSON(t, run))
	}
	r := api.reqs[0]
	if r.Method != "POST" || api.body[0] != `{"prompt":"hi"}` || r.Header.Get("Content-Type") != "application/json" ||
		r.Header.Get("X-Trace") != "a:b" {
		t.Errorf("request %s body=%q headers=%v", r.Method, api.body[0], r.Header)
	}
}

func TestHTTPAuthSecret(t *testing.T) {
	api := newFakeHTTP(t, func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "echo "+r.Header.Get("Authorization")+r.Header.Get("X-Api-Key"))
	})
	other := newFakeHTTP(t, func(w http.ResponseWriter, r *http.Request) {})
	s := newStore(t, nil)
	putSecret(t, s, "tok", "sk-123", api.URL) // httptest URLs are http://127.0.0.1:<port>

	// Default: Authorization: Bearer <key>; an echoed key is scrubbed from data and the run log.
	run, data := mustRun(t, s, httpTask(`r:authSecret="tok"`, in("url", "text", api.URL+"/a"), out("body", "b")))
	if got := api.reqs[0].Header.Get("Authorization"); run.Status != "ok" || got != "Bearer sk-123" {
		t.Fatalf("auth=%q run=%s", got, runJSON(t, run))
	}
	if data["b"] != "echo Bearer [secret]" || strings.Contains(runJSON(t, run), "sk-123") {
		t.Errorf("secret leaked: data=%v run=%s", data, runJSON(t, run))
	}

	// Another header gets the bare key, unless a prefix is set.
	mustRun(t, s, httpTask(`r:authSecret="tok" r:authHeader="X-Api-Key"`, in("url", "text", api.URL)))
	mustRun(t, s, httpTask(`r:authSecret="tok" r:authPrefix="token "`, in("url", "text", api.URL)))
	if a, b := api.reqs[1].Header.Get("X-Api-Key"), api.reqs[2].Header.Get("Authorization"); a != "sk-123" || b != "token sk-123" {
		t.Errorf("X-Api-Key=%q Authorization=%q", a, b)
	}

	// A mismatched host gets no request at all.
	run, _ = mustRun(t, s, httpTask(`r:authSecret="tok"`, in("url", "text", other.URL+"/a")))
	if run.Status != "failed" || !strings.Contains(run.Error, "may only be sent to "+api.URL) || other.count() != 0 {
		t.Errorf("mismatch: requests=%d run=%s", other.count(), runJSON(t, run))
	}
}

func TestHTTPRedirectWithSecret(t *testing.T) {
	other := newFakeHTTP(t, func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "other") })
	api := newFakeHTTP(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/away" {
			http.Redirect(w, r, other.URL+"/x", http.StatusFound)
			return
		}
		if r.URL.Path == "/here" {
			http.Redirect(w, r, "/done", http.StatusFound)
			return
		}
		io.WriteString(w, "done")
	})
	s := newStore(t, nil)
	putSecret(t, s, "tok", "sk-123", api.URL)
	run, data := mustRun(t, s, httpTask(`r:authSecret="tok" r:authHeader="X-Api-Key"`, in("url", "text", api.URL+"/here"), out("body", "b")))
	if run.Status != "ok" || data["b"] != "done" || api.reqs[1].Header.Get("X-Api-Key") != "sk-123" {
		t.Fatalf("same-host redirect: data=%v run=%s", data, runJSON(t, run))
	}
	run, _ = mustRun(t, s, httpTask(`r:authSecret="tok" r:authHeader="X-Api-Key"`, in("url", "text", api.URL+"/away")))
	if run.Status != "failed" || !strings.Contains(run.Error, "not followed") || other.count() != 0 {
		t.Errorf("cross-host redirect: requests=%d run=%s", other.count(), runJSON(t, run))
	}
	// Without a secret a redirect to another host is followed.
	run, data = mustRun(t, s, httpTask("", in("url", "text", api.URL+"/away"), out("body", "b")))
	if run.Status != "ok" || data["b"] != "other" {
		t.Errorf("no secret: data=%v run=%s", data, runJSON(t, run))
	}
}

func TestHTTPNon2xxIsNotAnError(t *testing.T) {
	api := newFakeHTTP(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(404)
		io.WriteString(w, `{"message":"Not Found"}`)
	})
	s := newStore(t, nil)
	run, data := mustRun(t, s, httpTask("", in("url", "text", api.URL), out("status", "code"), out("json:message", "msg")))
	if run.Status != "ok" || data["code"] != "404" || data["msg"] != "Not Found" {
		t.Errorf("data=%v run=%s", data, runJSON(t, run))
	}
}

func TestHTTPHeaderValueWithLineBreak(t *testing.T) {
	api := newFakeHTTP(t, func(w http.ResponseWriter, r *http.Request) {})
	s := newStore(t, map[string]string{"t": "a\nX-Evil: 1", "ok": "b:c"})
	run, _ := mustRun(t, s, httpTask("", in("url", "text", api.URL), in("headers", "text", "X-Ok: ${ok}&#10;X-Trace: ${t}")))
	if run.Status != "failed" || !strings.Contains(run.Error, "line 2 contains a line break") || api.count() != 0 {
		t.Errorf("run = %s, requests = %d", runJSON(t, run), api.count())
	}
}

// The finding Q-M4: a headers value from data (say a webhook body) is exactly one header line.
func TestHTTPHeadersFromData(t *testing.T) {
	api := newFakeHTTP(t, func(w http.ResponseWriter, r *http.Request) {})
	s := newStore(t, map[string]string{"one": " X-Token: abc ", "two": "X-A: 1\nX-Evil: 1", "cr": "X-A: 1\rX-Evil: 1",
		"crlf": "X-A: 1\r\nX-Evil: 1", "blank": " ", "word": "abc", "ref": "${one}"})
	send := func(source, value string) *Run {
		run, _ := mustRun(t, s, httpTask("", in("url", "text", api.URL), in("headers", source, value)))
		return run
	}
	if run := send("data", "one"); run.Status != "ok" || api.count() != 1 || api.reqs[0].Header.Get("X-Token") != "abc" {
		t.Fatalf("one line: run = %s, requests = %d", runJSON(t, run), api.count())
	}
	for key, want := range map[string]string{
		"two": "must be exactly one Name: value line", "cr": "must be exactly one Name: value line",
		"crlf": "must be exactly one Name: value line", "blank": "must be exactly one Name: value line",
		"word": `header line "abc" must be Name: value`, "none": "has no data value none",
	} {
		if run := send("data", key); run.Status != "failed" || !strings.Contains(run.Error, want) {
			t.Errorf("%s: run = %s, want %q", key, runJSON(t, run), want)
		}
	}
	// A text is expanded once: a ${key} that comes out of a data value stays as it is.
	if run := send("text", "X-Ref: ${ref}&#10;X-Two: ${word}"); run.Status != "ok" {
		t.Fatalf("text: run = %s", runJSON(t, run))
	}
	if api.count() != 2 || api.reqs[1].Header.Get("X-Ref") != "${one}" || api.reqs[1].Header.Get("X-Two") != "abc" ||
		api.reqs[1].Header.Get("X-Evil") != "" {
		t.Errorf("requests = %d, headers = %v", api.count(), api.reqs[len(api.reqs)-1].Header)
	}
}

func TestHTTPTimeoutAndNetworkError(t *testing.T) {
	api := newFakeHTTP(t, func(w http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	s := newStore(t, nil)
	run, _ := mustRun(t, s, httpTask(`r:timeoutSec="1"`, in("url", "text", api.URL)))
	if run.Status != "failed" || !strings.Contains(run.Error, "timed out after 1s") {
		t.Errorf("timeout: run = %s", runJSON(t, run))
	}
	closed := httptest.NewServer(http.NotFoundHandler())
	closed.Close()
	run, _ = mustRun(t, s, httpTask("", in("url", "text", closed.URL)))
	if run.Status != "failed" || !strings.Contains(run.Error, "http request:") {
		t.Errorf("network error: run = %s", runJSON(t, run))
	}
}

func TestHTTPSizeCap(t *testing.T) {
	api := newFakeHTTP(t, func(w http.ResponseWriter, r *http.Request) {
		// Valid JSON, but longer than maxHTTPRead: cut, so it is no JSON any more.
		io.WriteString(w, `{"a":"`+strings.Repeat("x", 2<<20)+`"}`)
	})
	s := newStore(t, nil)
	run, data := mustRun(t, s, httpTask("", in("url", "text", api.URL), out("body", "b"), out("json:a", "a")))
	if run.Status != "ok" || len(data["b"]) != 64<<10 || !strings.HasPrefix(data["b"], `{"a":"xxx`) {
		t.Fatalf("len(body)=%d run=%s", len(data["b"]), run.Status)
	}
	if _, ok := data["a"]; ok {
		t.Errorf("json output from a cut body was written")
	}
}

func TestHTTPChecks(t *testing.T) {
	for attrs, want := range map[string]string{
		`r:timeoutSec="301"`: "timeoutSec must be a whole number from 1 to 300",
		`r:timeoutSec="300"`: "",
	} {
		_, err := parseBPMN(httpTask(attrs, in("url", "text", "https://x.y")))
		if (want == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), want)) {
			t.Errorf("%s: err = %v", attrs, err)
		}
	}
	for _, c := range []struct {
		io   []string
		want string
	}{
		{nil, "url is empty"},
		{[]string{in("url", "text", "ftp://x.y")}, "url must be an http or https URL"},
		{[]string{in("url", "text", "x.y/a")}, "url must be an http or https URL"},
		{[]string{in("url", "text", "${u}")}, ""}, // checked when it runs
		{[]string{in("url", "data", "u")}, ""},
		{[]string{in("url", "text", "http://x"), in("method", "text", "TRACE")}, "method must be one of"},
		{[]string{in("url", "text", "http://x"), in("method", "text", "delete")}, ""},
		{[]string{in("url", "text", "http://x"), out("json:a.0.b", "k"), out("header:Content-Type", "ct")}, ""},
		{[]string{in("url", "text", "http://x"), out("json:", "k")}, `has no output "json:"`},
		{[]string{in("url", "text", "http://x"), out("xml:a", "k")}, `has no output "xml:a"`},
	} {
		_, err := parseBPMN(httpTask("", c.io...))
		if (c.want == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), c.want)) {
			t.Errorf("%v: err = %v, want %q", c.io, err, c.want)
		}
	}
	// A method from data is checked when the step runs.
	s := newStore(t, map[string]string{"m": "TRACE"})
	run, _ := mustRun(t, s, httpTask("", in("url", "text", "http://127.0.0.1:1"), in("method", "data", "m")))
	if !strings.Contains(run.Error, "method must be one of") {
		t.Errorf("run = %s", runJSON(t, run))
	}
}

func TestHTTPAuthSecretMustExistOnSave(t *testing.T) {
	e := newAPI(t)
	ed := e.login("ed")
	xml := httpTask(`r:authSecret="nope"`, in("url", "text", "https://x.y"))
	code, body := e.do(ed, "POST", "/api/processes", processBody(t, "h", xml))
	expect(t, "unknown authSecret", code, 400, body)
	if !strings.Contains(body, "secret nope does not exist") {
		t.Errorf("body = %s", body)
	}
}

func TestOrigin(t *testing.T) {
	for raw, want := range map[string]string{
		"https://API.github.com/repos?x=1":    "https://api.github.com",
		"http://localhost:11434/api/generate": "http://localhost:11434",
		"https://api.github.com@evil.com/":    "https://evil.com",
		"http://[::1]:8080/":                  "http://[::1]:8080",
	} {
		u, err := parseHTTPURL(raw)
		if err != nil || origin(u) != want {
			t.Errorf("origin(%s) = %v, %v; want %s", raw, u, err, want)
		}
	}
}

func mapsEqual(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if bv, ok := b[k]; !ok || bv != v {
			return false
		}
	}
	return true
}
