package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"mime"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	maxBody          = 4 << 20
	maxNameLen       = 200
	maxSecretLen     = 8 << 10
	maxSecretHostLen = 500
	defaultLogLines  = 500
	maxLogLines      = 5000
)

var usernameRe = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

// cookieSecure reports whether the session cookie gets the Secure attribute (COOKIE_SECURE=true): the
// browser then sends it over HTTPS only, which is right behind a TLS proxy.
func cookieSecure() bool { return os.Getenv("COOKIE_SECURE") == "true" }

// exposed reports whether the listen address addr (ADDR) can be reached from other machines.
func exposed(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		return true // not a listen address: the server will not start with it either
	}
	ip, err := netip.ParseAddr(host)
	return host != "localhost" && (err != nil || !ip.IsLoopback()) // "" (all interfaces) and other names count as exposed
}

func fatal(msg string, err error) {
	slog.Error(msg, "err", err)
	os.Exit(1)
}

func main() {
	// Info until the settings are read: the level (serverLogLevel) is in the database.
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: serverLevel})))
	dataDir := env("DATA_DIR", "./data")
	store, err := NewStore(dataDir)
	if err != nil {
		fatal("open data dir", err)
	}
	settings, err := store.LoadSettings()
	if err != nil {
		fatal("load settings", err)
	}
	applyServerLogLevel(settings)
	auth, err := NewAuth(store)
	if err != nil {
		fatal("load users", err)
	}
	go sampleCPU(cpuSampleEvery)
	// SIGINT and SIGTERM (./stop.sh) cancel ctx: the scheduler stops and its runs and the webhook runs are cancelled.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	sched := newScheduler(store, auth)
	sched.ctx = ctx
	schedDone := make(chan struct{})
	go func() {
		sched.run(ctx)
		close(schedDone)
	}()
	addr := env("ADDR", "127.0.0.1:8080")
	if v := os.Getenv("COOKIE_SECURE"); v != "" && v != "true" && v != "false" {
		fatal("read COOKIE_SECURE", errors.New("it must be true or false, not "+strconv.Quote(v)))
	}
	if exposed(addr) && !cookieSecure() {
		slog.Warn("the server can be reached from other machines over plain HTTP: passwords and session cookies "+
			"are sent unencrypted. Put it behind a TLS reverse proxy and set COOKIE_SECURE=true", "addr", addr)
	}
	srv := &http.Server{
		Addr:              addr,
		Handler:           routes(store, auth, sched, env("STATIC_DIR", "../frontend/dist/frontend/browser")),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		// No WriteTimeout: a run finishes inside its request and may take minutes.
	}
	go func() {
		<-ctx.Done()
		// Short, as stop.sh kills the server after 5 s; runs inside requests end with the process.
		sctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		if err := srv.Shutdown(sctx); err != nil {
			slog.Warn("shutdown: requests were still open", "err", err)
		}
	}()
	slog.Info("listening", "addr", "http://"+addr, "dataDir", dataDir, "level", serverLevel.Level())
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		fatal("server stopped", err)
	}
	<-schedDone
	slog.Info("server stopped")
}

// statusWriter records the status and, set by Auth.require, the user of a request for the request log.
type statusWriter struct {
	http.ResponseWriter
	status int
	user   string
}

func (w *statusWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// logRequests logs every API request at info (403 at warn), and static files at debug only.
func logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t0 := time.Now()
		sw := &statusWriter{ResponseWriter: w}
		next.ServeHTTP(sw, r)
		status := cmp.Or(sw.status, http.StatusOK) // no WriteHeader call means 200
		level, path := slog.LevelInfo, r.URL.Path
		if !strings.HasPrefix(path, "/api/") {
			level = slog.LevelDebug
		} else if status == http.StatusForbidden {
			level = slog.LevelWarn
		}
		if strings.HasPrefix(path, hookPath) {
			path = hookPath + "[token]" // the token is a password: never in the log
		}
		slog.Log(r.Context(), level, "request", "method", r.Method, "path", path, "status", status,
			"duration", time.Since(t0), "user", sw.user)
	})
}

// route is an API route that needs a session with at least role.
type route struct {
	pattern, role string
	handler       http.HandlerFunc
}

// apiRoutes are the routes behind a login. TestRouteRoles holds its own list of the roles: change both.
func apiRoutes(h *api) []route {
	return []route{
		{"GET /api/me", "viewer", h.me},
		{"GET /api/processes", "viewer", h.listProcesses},
		{"POST /api/processes", "editor", h.createProcess},
		{"GET /api/processes/deleted", "admin", h.listDeleted},
		{"GET /api/processes/{id}", "viewer", h.getProcess},
		{"PUT /api/processes/{id}", "editor", h.updateProcess},
		{"DELETE /api/processes/{id}", "editor", h.deleteProcess},
		{"POST /api/processes/{id}/undelete", "admin", h.undeleteProcess},
		{"GET /api/processes/{id}/versions", "viewer", h.listVersions},
		{"GET /api/processes/{id}/versions/{v}", "viewer", h.getVersion},
		{"POST /api/processes/{id}/run", "editor", h.runProcess},
		{"GET /api/processes/{id}/data", "viewer", h.getData},
		{"PUT /api/processes/{id}/data", "editor", h.putData},
		{"GET /api/processes/{id}/log", "viewer", h.getLog},
		{"POST /api/processes/{id}/webhook", "editor", h.createWebhook},
		{"DELETE /api/processes/{id}/webhook", "editor", h.deleteWebhook},
		{"GET /api/runs", "viewer", h.listRuns},
		{"GET /api/runs/active", "viewer", h.activeRuns},
		{"GET /api/runs/{id}", "viewer", h.getRun},
		{"GET /api/stats", "viewer", h.stats},
		{"GET /api/users", "admin", h.listUsers},
		{"POST /api/users", "admin", h.createUser},
		{"PUT /api/users/{name}", "admin", h.updateUser},
		{"DELETE /api/users/{name}", "admin", h.deleteUser},
		{"GET /api/secrets", "editor", h.listSecrets},
		{"PUT /api/secrets/{name}", "admin", h.putSecret},
		{"DELETE /api/secrets/{name}", "admin", h.deleteSecret},
		{"GET /api/settings", "editor", h.getSettings},
		{"PUT /api/settings", "admin", h.putSettings},
		{"GET /api/settings/history", "admin", h.settingsHistory},
	}
}

func routes(s *Store, a *Auth, sched *scheduler, staticDir string) http.Handler {
	h := &api{s: s, a: a, sched: sched}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/login", h.login)
	mux.HandleFunc("POST /api/logout", h.logout)
	mux.HandleFunc("GET /healthz", h.healthz) // no session: for Docker HEALTHCHECK and load balancers
	// No session: the token is the credential. No method here, so another method gets 405, not the 404 below.
	mux.HandleFunc(hookPath+"{token}", h.hook)
	for _, rt := range apiRoutes(h) {
		mux.HandleFunc(rt.pattern, a.require(rt.role, rt.handler))
	}
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) { httpError(w, http.StatusNotFound, "no such API route") })
	mux.Handle("/", spa(staticDir))
	return logRequests(sameOrigin().Handler(mux))
}

// sameOrigin refuses state-changing requests that a browser sends from another origin (CSRF): the
// SameSite=Strict cookie is still sent from another port or a sibling subdomain of the same site. Webhooks
// are called from elsewhere by design and carry their token instead of the cookie.
// It reads Sec-Fetch-Site, or else compares Origin with Host. The dev server proxy (ng serve) keeps both,
// as the browser sees its requests as same-origin.
func sameOrigin() *http.CrossOriginProtection {
	cop := http.NewCrossOriginProtection()
	cop.AddInsecureBypassPattern(hookPath)
	cop.SetDenyHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		httpError(w, http.StatusForbidden, "cross-origin request refused")
	}))
	return cop
}

// spa serves the built frontend and answers unknown paths with index.html (client-side routes).
// http.Dir confines paths to dir.
func spa(dir string) http.Handler {
	root := http.Dir(dir)
	files := http.FileServer(root)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if f, err := root.Open(path.Clean(r.URL.Path)); err == nil {
			st, err := f.Stat()
			f.Close()
			if err == nil && !st.IsDir() {
				files.ServeHTTP(w, r)
				return
			}
		}
		http.ServeFile(w, r, filepath.Join(dir, "index.html"))
	})
}

type api struct {
	s     *Store
	a     *Auth
	sched *scheduler
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		slog.Error("write response", "err", err)
	}
}

func httpError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

// internalError logs the detail and returns a generic message, so paths and internals do not leak.
func internalError(w http.ResponseWriter, err error) {
	slog.Error("internal error", "err", err)
	httpError(w, http.StatusInternalServerError, "internal server error")
}

// storeError maps ErrNotFound to 404 and anything else to 500.
func storeError(w http.ResponseWriter, err error) {
	if errors.Is(err, ErrNotFound) {
		httpError(w, http.StatusNotFound, "not found")
		return
	}
	internalError(w, err)
}

// readJSON decodes the body into v. It must be sent as application/json: an HTML form cannot send that
// type to another origin without a CORS preflight, which this server never allows.
func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
	if mt, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mt != "application/json" {
		httpError(w, http.StatusUnsupportedMediaType, "Content-Type must be application/json")
		return false
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(v); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			httpError(w, http.StatusRequestEntityTooLarge, "request body too large")
		} else {
			httpError(w, http.StatusBadRequest, "invalid JSON body")
		}
		return false
	}
	return true
}

func (h *api) login(w http.ResponseWriter, r *http.Request) {
	var in struct{ Username, Password string }
	if !readJSON(w, r, &in) {
		return
	}
	// The name is untrusted: capped (valid ones have at most 64 bytes); TextHandler quotes it.
	name := in.Username[:min(len(in.Username), 64)]
	userKey, client := "user "+name, "client "+clientKey(r.RemoteAddr)
	if wait := h.a.logins.start(userKey, client); wait > 0 {
		slog.Warn("login throttled", "user", name, "remote", r.RemoteAddr)
		w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(wait.Seconds()))))
		httpError(w, http.StatusTooManyRequests, "too many failed logins: try again later")
		return
	}
	token, u, ok := h.a.Login(in.Username, in.Password)
	if !ok {
		slog.Warn("login failed", "user", name, "remote", r.RemoteAddr)
		httpError(w, http.StatusUnauthorized, "invalid username or password")
		return
	}
	h.a.logins.succeeded(userKey, client)
	slog.Info("login", "user", u.Username, "remote", r.RemoteAddr)
	// Secure only with COOKIE_SECURE=true: by default the server serves plain HTTP on localhost.
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: token, Path: "/", HttpOnly: true, Secure: cookieSecure(),
		SameSite: http.SameSiteStrictMode, MaxAge: int(sessionTTL.Seconds())})
	writeJSON(w, http.StatusOK, map[string]string{"username": u.Username, "role": u.Role})
}

func (h *api) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		h.a.Logout(c.Value)
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Path: "/", HttpOnly: true, Secure: cookieSecure(),
		SameSite: http.SameSiteStrictMode, MaxAge: -1})
	w.WriteHeader(http.StatusNoContent)
}

// healthz answers 200 {"status":"ok"} when the database answers within 2 s, else 503. It tells nothing
// else (no version, no error), as anyone can call it. Outside /api/, so the request log has it at debug only.
// With the one connection, a long query also makes it wait: that is a server that cannot answer either.
func (h *api) healthz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := h.s.db.PingContext(ctx); err != nil {
		slog.Warn("health check: database not reachable", "err", err)
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "unavailable"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (h *api) me(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	writeJSON(w, http.StatusOK, map[string]string{"username": u.Username, "role": u.Role})
}

func (h *api) listProcesses(w http.ResponseWriter, r *http.Request) {
	list, err := h.s.ListProcesses()
	if err != nil {
		internalError(w, err)
		return
	}
	last, err := h.s.LastRuns()
	if err != nil {
		internalError(w, err)
		return
	}
	type item struct {
		ID      string      `json:"id"`
		Name    string      `json:"name"`
		LastRun *RunSummary `json:"lastRun"`
		NextRun *time.Time  `json:"nextRun"` // the next scheduled run; null without an enabled timer
	}
	out := make([]item, len(list))
	for i, p := range list {
		out[i] = item{p.ID, p.Name, last[p.ID], h.sched.nextRun(p.ID)}
	}
	writeJSON(w, http.StatusOK, out)
}

// checkedProcess reads {name,xml,note}, validates them and applies the bash rule for the caller's role.
// It returns the process (name and xml only) and the note.
func (h *api) checkedProcess(w http.ResponseWriter, r *http.Request) (Process, string, bool) {
	var in struct{ Name, XML, Note string }
	if !readJSON(w, r, &in) {
		return Process{}, "", false
	}
	p := Process{Name: strings.TrimSpace(in.Name), XML: in.XML}
	if p.Name == "" || utf8.RuneCountInString(p.Name) > maxNameLen {
		httpError(w, http.StatusBadRequest, "name must be 1 to 200 characters")
		return p, "", false
	}
	if utf8.RuneCountInString(in.Note) > maxNameLen {
		httpError(w, http.StatusBadRequest, "note must be at most 200 characters")
		return p, "", false
	}
	g, err := parseBPMN(p.XML)
	if err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return p, "", false
	}
	for _, id := range g.Calls() {
		if _, err := h.s.GetProcess(id); errors.Is(err, ErrNotFound) {
			httpError(w, http.StatusBadRequest, "called process "+id+" does not exist")
			return p, "", false
		} else if err != nil {
			internalError(w, err)
			return p, "", false
		}
	}
	if !h.secretsExist(w, g.Secrets(), g.Settings["webhookSecret"]) {
		return p, "", false
	}
	// Only direct scripts count here; scripts reached through call_process or for_each are checked when the
	// process runs.
	if g.HasScript() && currentUser(r).Role != "admin" {
		httpError(w, http.StatusForbidden, "only admins may save processes with a run_bash_ps step")
		return p, "", false
	}
	return p, strings.TrimSpace(in.Note), true
}

// secretsExist answers 400 and returns false when one of the named secrets does not exist, or when the
// secret webhookSecret ("" for none) is not bound to webhookSecretHost: the webhook would answer every
// call with 401 (api.signed).
func (h *api) secretsExist(w http.ResponseWriter, names []string, webhookSecret string) bool {
	if len(names) == 0 {
		return true
	}
	secrets, err := h.s.LoadSecrets()
	if err != nil {
		internalError(w, err)
		return false
	}
	for _, name := range names {
		if _, ok := secrets[name]; !ok {
			httpError(w, http.StatusBadRequest, "secret "+name+" does not exist")
			return false
		}
	}
	if webhookSecret != "" && secrets[webhookSecret].Host != webhookSecretHost {
		httpError(w, http.StatusBadRequest, "webhookSecret: secret "+webhookSecret+" must be bound to the host "+webhookSecretHost)
		return false
	}
	return true
}

// reachesScript reports whether g, or a process it reaches through call_process or for_each, has a
// run_bash_ps step.
// Missing or invalid callees are skipped: the engine fails the run when it reaches them.
func reachesScript(s *Store, g *Graph) (bool, error) {
	seen := map[string]bool{} // cycle protection: each process is read once
	for todo := []*Graph{g}; len(todo) > 0; {
		g, todo = todo[len(todo)-1], todo[:len(todo)-1]
		if g.HasScript() {
			return true, nil
		}
		for _, id := range g.Calls() {
			if seen[id] {
				continue
			}
			seen[id] = true
			p, err := s.GetProcess(id)
			if errors.Is(err, ErrNotFound) {
				continue
			}
			if err != nil {
				return false, err
			}
			if cg, err := parseBPMN(p.XML); err == nil {
				todo = append(todo, cg)
			}
		}
	}
	return false, nil
}

// The reasons why canRun refuses a run. They say "the user" because the caller knows which one is meant
// (the one logged in, the one who saved the process, the one who created the webhook URL).
var (
	errNoUser     = errors.New("the user does not exist")
	errMayNotRun  = errors.New("the user's role may not run processes")
	errNeedsAdmin = errors.New("the process reaches a run_bash_ps step and the user is not an admin")
)

// canRun is the one rule for who may start a run, however it is started (by hand, timer, webhook): a user
// with role ("" when the user does not exist, see Auth.roleAt) may run a process if the role is editor or
// more, and admin when script (reachesScript of the process) is set. It returns whether the run starts
// with admin rights, or the reason why it must not start. Inside the run, the engine lowers the rights
// again for called processes (runner.callee).
func canRun(role string, script bool) (admin bool, reason error) {
	switch {
	case role == "":
		return false, errNoUser
	case roleRank[role] < roleRank["editor"]:
		return false, errMayNotRun
	case script && role != "admin":
		return false, errNeedsAdmin
	}
	return role == "admin", nil
}

func (h *api) createProcess(w http.ResponseWriter, r *http.Request) {
	p, _, ok := h.checkedProcess(w, r)
	if !ok {
		return
	}
	p, err := h.s.CreateProcess(p.Name, p.XML, currentUser(r).Username)
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, p)
}

func (h *api) getProcess(w http.ResponseWriter, r *http.Request) {
	p, err := h.s.GetProcess(r.PathValue("id"))
	if err != nil {
		storeError(w, err)
		return
	}
	has, err := h.s.HasWebhook(p.ID)
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Process
		HasWebhook bool `json:"hasWebhook"` // a webhook URL exists; its token is never returned
	}{p, has})
}

// updateProcess saves a new version. Restoring an old version is a save of its name and xml from the
// editor, so it passes the same checks as any other save.
func (h *api) updateProcess(w http.ResponseWriter, r *http.Request) {
	p, note, ok := h.checkedProcess(w, r)
	if !ok {
		return
	}
	p.ID, p.SavedBy = r.PathValue("id"), currentUser(r).Username
	p, err := h.s.UpdateProcess(p, note)
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (h *api) deleteProcess(w http.ResponseWriter, r *http.Request) {
	if err := h.s.DeleteProcess(r.PathValue("id")); err != nil {
		storeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *api) listDeleted(w http.ResponseWriter, r *http.Request) {
	list, err := h.s.ListDeletedProcesses()
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *api) undeleteProcess(w http.ResponseWriter, r *http.Request) {
	if err := h.s.UndeleteProcess(r.PathValue("id")); err != nil {
		storeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *api) listVersions(w http.ResponseWriter, r *http.Request) {
	list, err := h.s.ListVersions(r.PathValue("id"))
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *api) getVersion(w http.ResponseWriter, r *http.Request) {
	v, err := strconv.Atoi(r.PathValue("v"))
	if err != nil {
		httpError(w, http.StatusNotFound, "not found")
		return
	}
	pv, err := h.s.GetVersion(r.PathValue("id"), v)
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, pv)
}

func (h *api) runProcess(w http.ResponseWriter, r *http.Request) {
	p, err := h.s.GetProcess(r.PathValue("id"))
	if err != nil {
		storeError(w, err)
		return
	}
	g, err := parseBPMN(p.XML)
	if err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	script, err := reachesScript(h.s, g)
	if err != nil {
		internalError(w, err)
		return
	}
	admin, reason := canRun(currentUser(r).Role, script)
	if reason != nil { // the route lets editors and admins in, so the reason is errNeedsAdmin
		httpError(w, http.StatusForbidden, "only admins may run processes with a run_bash_ps step, also inside called processes")
		return
	}
	// The run stops if the client goes away (r.Context is cancelled), and is logged as failed.
	run := execute(r.Context(), h.s, g, p, currentUser(r).Username, admin, h.a.adminAt)
	if err := h.s.SaveRun(run); err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, run)
}

// listRuns lists the runs of ?process=, or without it the newest runs of all processes.
func (h *api) listRuns(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("process")
	if r.URL.Query().Has("process") && !idRe.MatchString(id) {
		httpError(w, http.StatusBadRequest, "query parameter process must be a process id")
		return
	}
	list, err := h.s.ListRuns(id)
	if err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, list)
}

func (h *api) getRun(w http.ResponseWriter, r *http.Request) {
	run, err := h.s.GetRun(r.PathValue("id"))
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, run)
}

func (h *api) activeRuns(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, h.s.active.list())
}

func (h *api) getData(w http.ResponseWriter, r *http.Request) {
	m, err := h.s.LoadData(r.PathValue("id"))
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, m)
}

func (h *api) putData(w http.ResponseWriter, r *http.Request) {
	var m map[string]string
	if !readJSON(w, r, &m) {
		return
	}
	if m == nil {
		m = map[string]string{}
	}
	for k, v := range m {
		if !keyRe.MatchString(k) {
			httpError(w, http.StatusBadRequest, "key "+k+" must be 1-64 characters of A-Z a-z 0-9 _ . -")
			return
		}
		if strings.ContainsRune(v, 0) {
			httpError(w, http.StatusBadRequest, "value of "+k+" contains a NUL byte")
			return
		}
	}
	if currentUser(r).Role != "admin" {
		// Data reaches scripts as RUNNER_* env vars, also through the inputs of a call, so the data of a
		// process that leads to a script is the admins'. One that no longer parses is closed too.
		p, err := h.s.GetProcess(r.PathValue("id"))
		if err != nil {
			storeError(w, err)
			return
		}
		script := true
		if g, err := parseBPMN(p.XML); err == nil {
			if script, err = reachesScript(h.s, g); err != nil {
				internalError(w, err)
				return
			}
		}
		if script {
			httpError(w, http.StatusForbidden, "only admins may change the data of a process with a run_bash_ps step, also inside called processes")
			return
		}
	}
	if err := h.s.ReplaceData(r.PathValue("id"), m); err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, m)
}

// getLog returns the last ?lines= (default 500, at most 5000) lines of the current process log.
func (h *api) getLog(w http.ResponseWriter, r *http.Request) {
	n := defaultLogLines
	if v := r.URL.Query().Get("lines"); v != "" {
		var err error
		if n, err = strconv.Atoi(v); err != nil || n < 1 {
			httpError(w, http.StatusBadRequest, "lines must be a whole number of at least 1")
			return
		}
		n = min(n, maxLogLines)
	}
	lines, err := h.s.LogTail(r.PathValue("id"), n)
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string][]string{"lines": lines})
}

func (h *api) listUsers(w http.ResponseWriter, r *http.Request) {
	out := []map[string]string{}
	for _, u := range h.a.Users() {
		out = append(out, map[string]string{"username": u.Username, "role": u.Role})
	}
	writeJSON(w, http.StatusOK, out)
}

const (
	badPassword = "password must be 8 to 72 bytes"
	badRole     = "role must be admin, editor or viewer"
)

func validPassword(pw string) bool { return len(pw) >= 8 && len(pw) <= 72 } // bcrypt uses at most 72 bytes

func (h *api) createUser(w http.ResponseWriter, r *http.Request) {
	var in struct{ Username, Password, Role string }
	if !readJSON(w, r, &in) {
		return
	}
	switch {
	case !usernameRe.MatchString(in.Username):
		httpError(w, http.StatusBadRequest, "username must be 1-64 characters of A-Z a-z 0-9 _ . -")
	case !validPassword(in.Password):
		httpError(w, http.StatusBadRequest, badPassword)
	case roleRank[in.Role] == 0:
		httpError(w, http.StatusBadRequest, badRole)
	default:
		err := h.a.AddUser(in.Username, in.Password, in.Role)
		if errors.Is(err, errUserExists) {
			httpError(w, http.StatusConflict, err.Error())
		} else if err != nil {
			internalError(w, err)
		} else {
			writeJSON(w, http.StatusCreated, map[string]string{"username": in.Username, "role": in.Role})
		}
	}
}

// updateUser changes the role, the password or both of a user ({"role"?, "password"?}; a field left out or
// "" stays as it is). The user is logged out everywhere: a session must not outlive the old password or keep
// showing the old role's pages.
func (h *api) updateUser(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	var in struct{ Role, Password string }
	if !readJSON(w, r, &in) {
		return
	}
	switch {
	case in.Role == "" && in.Password == "":
		httpError(w, http.StatusBadRequest, "role or password is required")
	case in.Password != "" && !validPassword(in.Password):
		httpError(w, http.StatusBadRequest, badPassword)
	case in.Role != "" && roleRank[in.Role] == 0:
		httpError(w, http.StatusBadRequest, badRole)
	default:
		if err := h.a.UpdateUser(name, in.Role, in.Password); err != nil {
			userError(w, err)
			return
		}
		slog.Info("user changed", "user", name, "role", in.Role, "password", in.Password != "", "by", currentUser(r).Username)
		w.WriteHeader(http.StatusNoContent)
	}
}

// userError is storeError that also answers errLastAdmin, with 409.
func userError(w http.ResponseWriter, err error) {
	if errors.Is(err, errLastAdmin) {
		httpError(w, http.StatusConflict, err.Error())
		return
	}
	storeError(w, err)
}

func (h *api) deleteUser(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if name == currentUser(r).Username {
		httpError(w, http.StatusBadRequest, "you cannot delete your own account")
		return
	}
	if err := h.a.DeleteUser(name); err != nil { // refuses the last admin
		userError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// listSecrets returns name and host only: values never leave the server.
func (h *api) listSecrets(w http.ResponseWriter, r *http.Request) {
	m, err := h.s.LoadSecrets()
	if err != nil {
		internalError(w, err)
		return
	}
	out := []map[string]string{}
	for name, sec := range m {
		out = append(out, map[string]string{"name": name, "host": sec.Host})
	}
	sort.Slice(out, func(i, j int) bool { return out[i]["name"] < out[j]["name"] })
	writeJSON(w, http.StatusOK, out)
}

func (h *api) putSecret(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	var in Secret
	if !readJSON(w, r, &in) {
		return
	}
	if err := checkSecret(name, in); err != nil {
		httpError(w, http.StatusBadRequest, err.Error())
		return
	}
	if err := h.s.PutSecret(name, in); err != nil {
		internalError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"name": name, "host": in.Host})
}

// checkSecret checks the name, value and host of a secret before it is stored.
func checkSecret(name string, in Secret) error {
	badChar := func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }
	switch {
	case !keyRe.MatchString(name):
		return errors.New("name must be 1-64 characters of A-Z a-z 0-9 _ . -")
	case in.Value == "" || len(in.Value) > maxSecretLen || strings.ContainsRune(in.Value, 0):
		return errors.New("value must be 1 to 8192 bytes without NUL")
	case in.Host == "" || len(in.Host) > maxSecretHostLen || strings.IndexFunc(in.Host, badChar) >= 0:
		return errors.New("host must be a host:port or base URL of 1 to 500 bytes without spaces")
	}
	return nil
}

func (h *api) deleteSecret(w http.ResponseWriter, r *http.Request) {
	if err := h.s.DeleteSecret(r.PathValue("name")); err != nil {
		storeError(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
