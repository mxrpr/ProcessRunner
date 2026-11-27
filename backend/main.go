package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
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
	// SIGINT and SIGTERM (./stop.sh) cancel ctx: the scheduler stops and its runs are cancelled.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	sched := newScheduler(store, auth)
	schedDone := make(chan struct{})
	go func() {
		sched.run(ctx)
		close(schedDone)
	}()
	addr := env("ADDR", "127.0.0.1:8080")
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
		level := slog.LevelInfo
		if !strings.HasPrefix(r.URL.Path, "/api/") {
			level = slog.LevelDebug
		} else if status == http.StatusForbidden {
			level = slog.LevelWarn
		}
		slog.Log(r.Context(), level, "request", "method", r.Method, "path", r.URL.Path, "status", status,
			"duration", time.Since(t0), "user", sw.user)
	})
}

func routes(s *Store, a *Auth, sched *scheduler, staticDir string) http.Handler {
	h := &api{s: s, a: a, sched: sched}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/login", h.login)
	mux.HandleFunc("POST /api/logout", h.logout)
	mux.HandleFunc("GET /api/me", a.require("viewer", h.me))
	mux.HandleFunc("GET /api/processes", a.require("viewer", h.listProcesses))
	mux.HandleFunc("POST /api/processes", a.require("editor", h.createProcess))
	mux.HandleFunc("GET /api/processes/deleted", a.require("admin", h.listDeleted))
	mux.HandleFunc("GET /api/processes/{id}", a.require("viewer", h.getProcess))
	mux.HandleFunc("PUT /api/processes/{id}", a.require("editor", h.updateProcess))
	mux.HandleFunc("DELETE /api/processes/{id}", a.require("editor", h.deleteProcess))
	mux.HandleFunc("POST /api/processes/{id}/undelete", a.require("admin", h.undeleteProcess))
	mux.HandleFunc("GET /api/processes/{id}/versions", a.require("viewer", h.listVersions))
	mux.HandleFunc("GET /api/processes/{id}/versions/{v}", a.require("viewer", h.getVersion))
	mux.HandleFunc("POST /api/processes/{id}/run", a.require("editor", h.runProcess))
	mux.HandleFunc("GET /api/processes/{id}/data", a.require("viewer", h.getData))
	mux.HandleFunc("PUT /api/processes/{id}/data", a.require("editor", h.putData))
	mux.HandleFunc("GET /api/processes/{id}/log", a.require("viewer", h.getLog))
	mux.HandleFunc("GET /api/runs", a.require("viewer", h.listRuns))
	mux.HandleFunc("GET /api/runs/active", a.require("viewer", h.activeRuns))
	mux.HandleFunc("GET /api/runs/{id}", a.require("viewer", h.getRun))
	mux.HandleFunc("GET /api/stats", a.require("viewer", h.stats))
	mux.HandleFunc("GET /api/users", a.require("admin", h.listUsers))
	mux.HandleFunc("POST /api/users", a.require("admin", h.createUser))
	mux.HandleFunc("DELETE /api/users/{name}", a.require("admin", h.deleteUser))
	mux.HandleFunc("GET /api/secrets", a.require("editor", h.listSecrets))
	mux.HandleFunc("PUT /api/secrets/{name}", a.require("admin", h.putSecret))
	mux.HandleFunc("DELETE /api/secrets/{name}", a.require("admin", h.deleteSecret))
	mux.HandleFunc("GET /api/settings", a.require("editor", h.getSettings))
	mux.HandleFunc("PUT /api/settings", a.require("admin", h.putSettings))
	mux.HandleFunc("GET /api/settings/history", a.require("admin", h.settingsHistory))
	mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) { httpError(w, http.StatusNotFound, "no such API route") })
	mux.Handle("/", spa(staticDir))
	return logRequests(mux)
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

func readJSON(w http.ResponseWriter, r *http.Request, v any) bool {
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
	token, u, ok := h.a.Login(in.Username, in.Password)
	if !ok {
		// The name is untrusted: capped (valid ones have at most 64 bytes); TextHandler quotes it.
		slog.Warn("login failed", "user", in.Username[:min(len(in.Username), 64)], "remote", r.RemoteAddr)
		httpError(w, http.StatusUnauthorized, "invalid username or password")
		return
	}
	slog.Info("login", "user", u.Username, "remote", r.RemoteAddr)
	// Not Secure: the server serves plain HTTP on localhost by default.
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: token, Path: "/", HttpOnly: true,
		SameSite: http.SameSiteStrictMode, MaxAge: int(sessionTTL.Seconds())})
	writeJSON(w, http.StatusOK, map[string]string{"username": u.Username, "role": u.Role})
}

func (h *api) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		h.a.Logout(c.Value)
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: -1})
	w.WriteHeader(http.StatusNoContent)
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
	runs, err := h.s.RunIndex()
	if err != nil {
		internalError(w, err)
		return
	}
	last := map[string]*RunSummary{}
	for i, r := range runs {
		if l := last[r.ProcessID]; l == nil || r.ID > l.ID { // run ids sort by start time
			last[r.ProcessID] = &runs[i]
		}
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
	if !h.secretsExist(w, g.Secrets()) {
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

// secretsExist answers 400 and returns false when one of the named secrets does not exist.
func (h *api) secretsExist(w http.ResponseWriter, names []string) bool {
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
	writeJSON(w, http.StatusOK, p)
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
	admin := currentUser(r).Role == "admin"
	if !admin {
		script, err := reachesScript(h.s, g)
		if err != nil {
			internalError(w, err)
			return
		}
		if script {
			httpError(w, http.StatusForbidden, "only admins may run processes with a run_bash_ps step, also inside called processes")
			return
		}
	}
	// The run stops if the client goes away (r.Context is cancelled), and is logged as failed.
	run := execute(r.Context(), h.s, g, p, currentUser(r).Username, admin)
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

func (h *api) createUser(w http.ResponseWriter, r *http.Request) {
	var in struct{ Username, Password, Role string }
	if !readJSON(w, r, &in) {
		return
	}
	switch {
	case !usernameRe.MatchString(in.Username):
		httpError(w, http.StatusBadRequest, "username must be 1-64 characters of A-Z a-z 0-9 _ . -")
	case len(in.Password) < 8 || len(in.Password) > 72: // bcrypt uses at most 72 bytes
		httpError(w, http.StatusBadRequest, "password must be 8 to 72 bytes")
	case roleRank[in.Role] == 0:
		httpError(w, http.StatusBadRequest, "role must be admin, editor or viewer")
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

func (h *api) deleteUser(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	// Only admins get here, and they cannot delete themselves, so one admin always remains.
	if name == currentUser(r).Username {
		httpError(w, http.StatusBadRequest, "you cannot delete your own account")
		return
	}
	if err := h.a.DeleteUser(name); err != nil {
		storeError(w, err)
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
