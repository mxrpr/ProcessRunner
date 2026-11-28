package main

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
)

const (
	hookPath    = "/api/hooks/"
	maxHookBody = 1 << 20 // bytes of a webhook request body; json: outputs see all of it, body keeps maxOutput
	// shortcut: at most 4 webhook runs of one process at a time, and maxBackgroundRuns in all, and no queue
	// (the caller gets 429 and retries, docs/configuration.md "Webhooks"); add a queue when callers cannot retry.
	maxHookRuns = 4
	// webhookSecretHost is the host a secret must be bound to before webhookSecret may name it. The secret
	// is not sent anywhere, but a process that could name any secret would let an editor test guesses of,
	// say, the SMTP password against the signature check.
	webhookSecretHost = "webhook"
)

func tokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// SetWebhook gives the live process id a new webhook token, which replaces the one it had, and returns it.
// Only the hash is stored, so the token cannot be read again.
func (s *Store) SetWebhook(id, by string) (string, error) {
	b := make([]byte, 32)
	rand.Read(b) // crypto/rand.Read never returns an error since Go 1.24
	token := base64.RawURLEncoding.EncodeToString(b)
	return token, inTx(s.db, func(tx *sql.Tx) error {
		if err := processExists(tx, id); err != nil {
			return err
		}
		_, err := tx.Exec(`INSERT INTO webhooks(process_id, token_hash, created_at, created_by) VALUES(?, ?, ?, ?)
			ON CONFLICT(process_id) DO UPDATE SET token_hash = excluded.token_hash, created_at = excluded.created_at,
			created_by = excluded.created_by`, id, tokenHash(token), nowNano(), by)
		return err
	})
}

// DeleteWebhook removes the webhook token of the live process id; ErrNotFound when it has none.
func (s *Store) DeleteWebhook(id string) error {
	return changed(s.db.Exec(`DELETE FROM webhooks WHERE process_id =
		(SELECT id FROM processes WHERE id = ? AND deleted_at IS NULL)`, id))
}

func (s *Store) HasWebhook(id string) (bool, error) {
	var has bool
	err := s.db.QueryRow(`SELECT EXISTS(SELECT 1 FROM webhooks WHERE process_id = ?)`, id).Scan(&has)
	return has, err
}

// WebhookProcess returns the live process that token starts, found by the token's hash (one lookup in the
// index of the UNIQUE column). A deleted process keeps its token and is found again once it is undeleted.
// createdBy is the user who created the URL, at createdAt.
func (s *Store) WebhookProcess(token string) (p Process, createdBy, createdAt string, err error) {
	err = s.db.QueryRow(`SELECT p.id, p.name, p.xml, p.saved_by, p.current_version, `+savedAtCol+`, w.created_by,
		w.created_at FROM webhooks w JOIN processes p ON p.id = w.process_id
		WHERE w.token_hash = ? AND p.deleted_at IS NULL`, tokenHash(token)).
		Scan(&p.ID, &p.Name, &p.XML, &p.SavedBy, &p.CurrentVersion, &p.SavedAt, &createdBy, &createdAt)
	return p, createdBy, createdAt, notFound(err)
}

// createWebhook creates the webhook URL of a process, or replaces it (the old one stops working), and
// returns its path: the only time the token leaves the server. The URL starts runs with the rights of the
// user who saved the process, so only an admin gets one for a process that reaches a run_bash_ps step,
// as with running it.
func (h *api) createWebhook(w http.ResponseWriter, r *http.Request) {
	p, err := h.s.GetProcess(r.PathValue("id"))
	if err != nil {
		storeError(w, err)
		return
	}
	// A stored process that no longer parses cannot run, so its URL starts nothing.
	if g, err := parseBPMN(p.XML); err == nil {
		script, err := reachesScript(h.s, g)
		if err != nil {
			internalError(w, err)
			return
		}
		if _, reason := canRun(currentUser(r).Role, script); reason != nil { // errNeedsAdmin: the route lets editors in
			httpError(w, http.StatusForbidden, "only admins may create the webhook URL of a process with a run_bash_ps step, also inside called processes")
			return
		}
	}
	token, err := h.s.SetWebhook(p.ID, currentUser(r).Username)
	if err != nil {
		storeError(w, err)
		return
	}
	slog.Info("webhook URL created", "process", p.ID, "user", currentUser(r).Username)
	writeJSON(w, http.StatusOK, map[string]string{"path": hookPath + token})
}

func (h *api) deleteWebhook(w http.ResponseWriter, r *http.Request) {
	if err := h.s.DeleteWebhook(r.PathValue("id")); err != nil {
		storeError(w, err)
		return
	}
	slog.Info("webhook URL removed", "process", r.PathValue("id"), "user", currentUser(r).Username)
	w.WriteHeader(http.StatusNoContent)
}

// hook starts a run of the process the token in the path belongs to and answers 202 {runId} at once; the
// run goes on in the background. The answer is the same 404 for an unknown token, a deleted process, one
// without webhookEnabled="true" and one without a webhook start, so a token cannot be probed for state.
// Every call is logged with the process and the status, never with the token or the body.
func (h *api) hook(w http.ResponseWriter, r *http.Request) {
	pid := ""
	fail := func(status int, msg string) {
		slog.Warn("webhook", "process", pid, "status", status, "reason", msg)
		httpError(w, status, msg)
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		fail(http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	p, createdBy, createdAt, err := h.s.WebhookProcess(r.PathValue("token"))
	if err != nil && !errors.Is(err, ErrNotFound) {
		internalError(w, err)
		return
	}
	pid = p.ID
	g, perr := parseBPMN(p.XML) // fails without a process, and for a stored process that no longer parses
	if perr != nil || g.Settings["webhookEnabled"] != "true" || g.Nodes[g.Start].Type != "webhook_start" {
		fail(http.StatusNotFound, "not found")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxHookBody))
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		fail(http.StatusRequestEntityTooLarge, "request body too large")
		return
	}
	if err != nil {
		fail(http.StatusBadRequest, "could not read the request body")
		return
	}
	if name := g.Settings["webhookSecret"]; name != "" {
		ok, err := h.signed(name, body, r.Header.Get("X-Hub-Signature-256"))
		if err != nil {
			internalError(w, err)
			return
		}
		if !ok {
			fail(http.StatusUnauthorized, "missing or wrong X-Hub-Signature-256")
			return
		}
	}
	script, err := reachesScript(h.s, g)
	if err != nil {
		internalError(w, err)
		return
	}
	// The run has the rights of the user who saved the process, with that user's role now.
	admin, reason := canRun(h.a.roleAt(p.SavedBy, p.SavedAt), script)
	if reason != nil { // the caller does not learn who saved it or what it reaches
		slog.Warn("webhook", "process", p.ID, "status", http.StatusForbidden, "savedBy", p.SavedBy, "reason", reason)
		httpError(w, http.StatusForbidden, "the user who saved the process may not run it")
		return
	}
	// The URL's creator must also be allowed to start it now: an editor's URL stops working once the
	// process, or one it calls, gets a run_bash_ps step, even one an admin added.
	if _, reason = canRun(h.a.roleAt(createdBy, createdAt), script); reason != nil {
		slog.Warn("webhook", "process", p.ID, "status", http.StatusForbidden, "createdBy", createdBy, "reason", reason)
		httpError(w, http.StatusForbidden, "the user who created the webhook URL may not run this process")
		return
	}
	id, status, msg := h.sched.startHook(p, g, admin, hookValues(g.Nodes[g.Start], r, body))
	switch status {
	case http.StatusTooManyRequests:
		fail(status, msg)
	case http.StatusServiceUnavailable:
		fail(status, "the server is shutting down")
	default:
		slog.Info("webhook", "process", p.ID, "status", status, "run", id)
		writeJSON(w, status, map[string]string{"runId": id})
	}
}

// signed reports whether sig is "sha256=<hex HMAC-SHA256 of body>" with the value of secret name as the
// key (the X-Hub-Signature-256 header of GitHub), compared in constant time. A secret that does not exist
// or is not bound to webhookSecretHost signs nothing: the call fails closed, with the cause in the log.
func (h *api) signed(name string, body []byte, sig string) (bool, error) {
	secrets, err := h.s.LoadSecrets()
	if err != nil {
		return false, err
	}
	sec, ok := secrets[name]
	if !ok || sec.Host != webhookSecretHost {
		slog.Warn("webhook: webhookSecret must name a secret with the host "+webhookSecretHost, "secret", name)
		return false, nil
	}
	mac := hmac.New(sha256.New, []byte(sec.Value))
	mac.Write(body)
	want := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	return hmac.Equal([]byte(sig), []byte(want)), nil
}

// hookValues returns the results of webhook start n for request r with body: body, method, and its mapped
// json:<path>, header:<Name> and query:<name> outputs that the request has. The request is untrusted: each
// value is cut at maxOutput and made valid UTF-8 without NUL, as data values end up in the run log (JSON)
// and in the env vars of scripts.
func hookValues(n *Node, r *http.Request, body []byte) map[string]string {
	res := map[string]string{"body": string(body), "method": r.Method}
	pickOutputs(n, res, r.Header, body)
	q := r.URL.Query()
	for _, o := range n.Outputs {
		if name, ok := strings.CutPrefix(o.Name, "query:"); ok && q.Has(name) {
			res[o.Name] = q.Get(name)
		}
	}
	for k, v := range res {
		v = strings.ToValidUTF8(v[:min(len(v), maxOutput)], "�")
		res[k] = strings.ReplaceAll(v, "\x00", "")
	}
	return res
}

// startHook starts a webhook run of p (version g) in the background, as the user who last saved it (admin
// is that user's role now), with the results start of its webhook start, and returns the run id and 202.
// At maxHookRuns runs of p or maxBackgroundRuns runs in all in progress it starts nothing and returns 429
// with the reason, during shutdown 503.
func (sc *scheduler) startHook(p Process, g *Graph, admin bool, start map[string]string) (string, int, string) {
	sc.mu.Lock()
	defer sc.mu.Unlock()
	if sc.closed {
		return "", http.StatusServiceUnavailable, ""
	}
	if sc.hooks[p.ID] >= maxHookRuns {
		return "", http.StatusTooManyRequests, "too many webhook runs of this process are in progress; try again later"
	}
	if sc.bg >= maxBackgroundRuns {
		return "", http.StatusTooManyRequests, "too many timer and webhook runs are in progress; try again later"
	}
	sc.hooks[p.ID]++
	sc.bg++
	sc.wg.Add(1)
	id := NewRunID()
	go func() {
		defer sc.wg.Done()
		ctx, cancel := context.WithTimeout(sc.ctx, maxScheduledRun)
		defer cancel()
		run := executeStart(ctx, sc.s, g, p, id, "webhook:"+p.SavedBy, admin, sc.a.adminAt, start)
		if err := sc.s.SaveRun(run); err != nil {
			slog.Error("save webhook run", "run", run.ID, "process", p.ID, "err", err)
		}
		sc.mu.Lock()
		if sc.hooks[p.ID]--; sc.hooks[p.ID] == 0 {
			delete(sc.hooks, p.ID)
		}
		sc.bg--
		sc.mu.Unlock()
	}()
	return id, http.StatusAccepted, ""
}
