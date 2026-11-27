package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// fakeAPI is an httptest server that answers every request with status and body,
// and keeps the last request's path, headers and JSON body.
type fakeAPI struct {
	*httptest.Server
	mu     sync.Mutex
	status int
	reply  string
	path   string
	header http.Header
	body   map[string]any
}

func newFakeAPI(t *testing.T, status int, reply string) *fakeAPI {
	f := &fakeAPI{status: status, reply: reply}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		f.mu.Lock()
		f.path, f.header, f.body = r.URL.Path, r.Header.Clone(), nil
		json.Unmarshal(b, &f.body)
		f.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(f.status)
		io.WriteString(w, strings.ReplaceAll(f.reply, "$AUTH", r.Header.Get("Authorization")))
	}))
	t.Cleanup(f.Close)
	return f
}

func aiXML(task string, settings ...string) string {
	return withSettings(doc(start, task, stop, flow("start", "a"), flow("a", "stop")), settings...)
}

const (
	aiTask      = `<bpmn:serviceTask id="a" r:kind="ai" r:system="Be ${tone}" r:prompt="Count ${what}" r:outputVar="answer"/>`
	claudeReply = `{"id":"msg_1","type":"message","role":"assistant","model":"claude-opus-5-5","stop_reason":"end_turn",
		"content":[{"type":"text","text":"Hello\ncount=7\n"},{"type":"text","text":"bad key=1\nbye"}],
		"usage":{"input_tokens":1,"output_tokens":2}}`
)

func TestAIClaude(t *testing.T) {
	for _, fallback := range []string{"", "false"} {
		api := newFakeAPI(t, 200, claudeReply)
		s := newStore(t, map[string]string{"tone": "brief", "what": "apples"})
		putSecret(t, s, "claude", "sk-claude-123", api.URL)
		settings := []string{`r:aiBaseURL="` + api.URL + `"`, `r:aiSecret="claude"`}
		if fallback != "" {
			settings = append(settings, `r:aiFallback="`+fallback+`"`)
		}
		run, data := mustRun(t, s, aiXML(aiTask, settings...))
		if run.Status != "ok" {
			t.Fatalf("fallback=%q: run = %s", fallback, runJSON(t, run))
		}
		if data["answer"] != "Hello\ncount=7\nbad key=1\nbye" || data["count"] != "7" || data["bad key"] != "" {
			t.Errorf("fallback=%q: data = %v", fallback, data)
		}
		// This SDK version sends the API key as a bearer token.
		if api.path != "/v1/messages" || api.header.Get("Authorization") != "Bearer sk-claude-123" {
			t.Errorf("path=%s auth=%q", api.path, api.header.Get("Authorization"))
		}
		if api.body["model"] != "claude-opus-5-5" || api.body["max_tokens"] != 16000.0 {
			t.Errorf("model=%v max_tokens=%v", api.body["model"], api.body["max_tokens"])
		}
		if sys, _ := json.Marshal(api.body["system"]); !strings.Contains(string(sys), `"Be brief"`) {
			t.Errorf("system = %s", sys)
		}
		if msgs, _ := json.Marshal(api.body["messages"]); !strings.Contains(string(msgs), `"Count apples"`) {
			t.Errorf("messages = %s", msgs)
		}
		beta := api.header.Get("Anthropic-Beta")
		fb, hasFallbacks := api.body["fallbacks"]
		if fallback == "" && (!strings.Contains(beta, "server-side-fallback-2026-07-01") || fb != "default") {
			t.Errorf("fallback on: anthropic-beta=%q fallbacks=%v", beta, fb)
		}
		if fallback == "false" && (strings.Contains(beta, "server-side-fallback") || hasFallbacks) {
			t.Errorf("fallback off: anthropic-beta=%q fallbacks=%v", beta, fb)
		}
		if strings.Contains(runJSON(t, run), "sk-claude-123") {
			t.Errorf("run log holds the key")
		}
	}
}

func TestAIClaudeErrors(t *testing.T) {
	cases := map[string]struct {
		status      int
		reply, want string
	}{
		"refusal": {200, `{"id":"m","type":"message","role":"assistant","model":"x","content":[],"stop_reason":"refusal",
			"stop_details":{"type":"refusal","category":"cyber","explanation":"not this"},"usage":{"input_tokens":1,"output_tokens":0}}`,
			`claude refused the request (category "cyber"): not this`},
		"401": {401, `{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`,
			"claude API error 401: invalid x-api-key"},
	}
	for name, c := range cases {
		api := newFakeAPI(t, c.status, c.reply)
		s := newStore(t, map[string]string{"tone": "", "what": ""})
		putSecret(t, s, "claude", "sk-claude-123", api.URL)
		run, data := mustRun(t, s, aiXML(aiTask, `r:aiBaseURL="`+api.URL+`"`, `r:aiSecret="claude"`))
		if run.Status != "failed" || !strings.Contains(run.Error, c.want) || data["answer"] != "" {
			t.Errorf("%s: run = %s", name, runJSON(t, run))
		}
		if strings.Contains(runJSON(t, run), "sk-claude-123") {
			t.Errorf("%s: run log holds the key", name)
		}
	}
	run, _ := mustRun(t, newStore(t, nil), aiXML(`<bpmn:serviceTask id="a" r:kind="ai" r:prompt="hi" r:outputVar="o"/>`))
	if run.Status != "failed" || !strings.Contains(run.Error, "needs the process setting aiSecret") {
		t.Errorf("no key: %+v", run)
	}
}

func TestAIOpenAI(t *testing.T) {
	reply := `{"choices":[{"message":{"role":"assistant","content":"Result\nscore=9\nnot a kv line"}}]}`
	for _, secret := range []string{"", "local"} {
		api := newFakeAPI(t, 200, reply)
		s := newStore(t, map[string]string{"tone": "kind", "what": "pears"})
		putSecret(t, s, "local", "sk-openai-456", api.URL+"/v1")
		settings := []string{`r:aiProvider="openai"`, `r:aiModel="llama3"`, `r:aiBaseURL="` + api.URL + `/v1"`}
		if secret != "" {
			settings = append(settings, `r:aiSecret="`+secret+`"`)
		}
		run, data := mustRun(t, s, aiXML(aiTask, settings...))
		if run.Status != "ok" || data["answer"] != "Result\nscore=9\nnot a kv line" || data["score"] != "9" {
			t.Errorf("secret=%q: run = %s data=%v", secret, runJSON(t, run), data)
		}
		wantAuth := map[string]string{"": "", "local": "Bearer sk-openai-456"}[secret]
		if api.path != "/v1/chat/completions" || api.header.Get("Authorization") != wantAuth {
			t.Errorf("secret=%q: path=%s auth=%q", secret, api.path, api.header.Get("Authorization"))
		}
		msgs, _ := json.Marshal(api.body["messages"])
		if api.body["model"] != "llama3" || string(msgs) != `[{"content":"Be kind","role":"system"},{"content":"Count pears","role":"user"}]` {
			t.Errorf("model=%v messages=%s", api.body["model"], msgs)
		}
	}
}

func TestAIOpenAIErrorIsScrubbed(t *testing.T) {
	// The server echoes the Authorization header: the key must not reach the run log.
	api := newFakeAPI(t, 500, `{"error":"bad request with $AUTH"}`)
	s := newStore(t, map[string]string{"tone": "", "what": ""})
	putSecret(t, s, "local", "sk-openai-456", api.URL)
	run, _ := mustRun(t, s, aiXML(aiTask, `r:aiProvider="openai"`, `r:aiModel="m"`, `r:aiBaseURL="`+api.URL+`"`, `r:aiSecret="local"`))
	j := runJSON(t, run)
	if run.Status != "failed" || !strings.Contains(run.Error, `openai API error 500: {"error":"bad request with Bearer [secret]"}`) {
		t.Errorf("run = %s", j)
	}
	if strings.Contains(j, "sk-openai-456") {
		t.Errorf("run log holds the key: %s", j)
	}
	run, _ = mustRun(t, s, aiXML(aiTask, `r:aiProvider="openai"`, `r:aiBaseURL="`+api.URL+`"`))
	if run.Status != "failed" || !strings.Contains(run.Error, "needs the process settings aiBaseURL and aiModel") {
		t.Errorf("no model: %+v", run)
	}
}

func TestParseAIPrompt(t *testing.T) {
	for want, task := range map[string]string{
		`runner:kind ai, http, set, transform, wait or foreach`: `<bpmn:serviceTask id="a" r:prompt="p" r:outputVar="o"/>`,
		"prompt is empty": `<bpmn:serviceTask id="a" r:kind="ai" r:prompt=" " r:outputVar="o"/>`,
		"outputVar":       `<bpmn:serviceTask id="a" r:kind="ai" r:prompt="p"/>`,
		"timeoutSec":      `<bpmn:serviceTask id="a" r:kind="ai" r:prompt="p" r:outputVar="o" r:timeoutSec="0"/>`,
	} {
		if _, err := parseBPMN(aiXML(task)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: err = %v, want %q", task, err, want)
		}
	}
}
