package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
)

const (
	sessionTTL    = 12 * time.Hour
	sessionCookie = "session"
	// A user name and a client address may each fail maxLoginFailures logins per loginWindow.
	maxLoginFailures = 10
	loginWindow      = 15 * time.Minute
	maxLoginKeys     = 10000 // user names and client addresses counted at a time
)

var roleRank = map[string]int{"viewer": 1, "editor": 2, "admin": 3}

type User struct {
	Username string `json:"username"`
	Hash     string `json:"hash"`
	Role     string `json:"role"`
	// CreatedAt is when the account was created (RFC 3339, UTC); "" for accounts from before it was recorded.
	CreatedAt string `json:"-"`
}

type session struct {
	username string
	expires  time.Time
}

// Auth holds users (mirrored to the users table) and sessions.
// shortcut: sessions are lost when the server restarts; persist them if that becomes annoying.
type Auth struct {
	store    *Store
	mu       sync.Mutex
	users    map[string]User
	sessions map[string]session
	logins   loginLimiter
	now      func() time.Time // time.Now; read and set under mu (tests set it to expire sessions)
}

// bcryptSem caps the password checks of logins running at once at half the CPUs, so a flood of logins
// (each costs a bcrypt hash before anyone is authenticated) leaves the rest to the runs.
var bcryptSem = make(chan struct{}, max(1, runtime.NumCPU()/2))

type loginCount struct {
	n     int
	until time.Time // the end of the window: after it the count starts again
}

// loginLimiter counts the failed logins of each user name and client address (the keys) in a fixed window.
// shortcut: kept in memory, so a restart forgets the counts; and whoever knows a user name can lock that
// user out by failing logins on purpose. Store the counts and add a second factor if either matters.
type loginLimiter struct {
	mu  sync.Mutex
	m   map[string]loginCount
	now func() time.Time // time.Now; tests set it
}

// start counts a login attempt for keys as failed (succeeded takes that back), so that attempts running at
// the same time cannot pass the limit together. It returns 0, or without counting how long to wait: until
// the window of a key with maxLoginFailures ends, or loginWindow when maxLoginKeys keys are being counted
// (closed to all rather than open to an attacker with many addresses).
func (l *loginLimiter) start(keys ...string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	for _, k := range keys {
		if c := l.m[k]; c.n >= maxLoginFailures && now.Before(c.until) {
			return c.until.Sub(now)
		}
	}
	if len(l.m)+len(keys) > maxLoginKeys {
		for k, c := range l.m { // sweep the ended windows; only when full, so not on every login
			if !now.Before(c.until) {
				delete(l.m, k)
			}
		}
		if len(l.m)+len(keys) > maxLoginKeys {
			return loginWindow
		}
	}
	for _, k := range keys {
		c := l.m[k]
		if !now.Before(c.until) {
			c = loginCount{until: now.Add(loginWindow)}
		}
		c.n++
		l.m[k] = c
	}
	return 0
}

// succeeded resets the count of the user who logged in and takes the attempt back from the client address.
func (l *loginLimiter) succeeded(user, client string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.m, user)
	if c := l.m[client]; c.n > 0 {
		c.n--
		l.m[client] = c
	}
}

// clientKey is what the logins of a client are counted under: the IPv4 address or the IPv6 /64 (one
// subscriber line) of remoteAddr, the peer of the connection. X-Forwarded-For is not read, as any client
// can set it: behind a reverse proxy all clients share the proxy's address.
func clientKey(remoteAddr string) string {
	ap, err := netip.ParseAddrPort(remoteAddr)
	if err != nil {
		return remoteAddr
	}
	ip := ap.Addr().Unmap()
	if ip.Is6() {
		p, _ := ip.Prefix(64) // cannot fail: 64 is a valid length
		return p.String()
	}
	return ip.String()
}

// dummyHash makes a login for an unknown user cost as much as a wrong password (no user enumeration by timing).
var dummyHash, _ = bcrypt.GenerateFromPassword([]byte("dummy password"), bcrypt.DefaultCost)

// initialAdminFile (in DATA_DIR) holds the random password of the first admin until it is changed. Not the
// server log: that is kept, copied and shown to more people than this file (mode 0600).
const initialAdminFile = "initial-admin-password"

// NewAuth loads users; with none, it creates "admin" with a random password and writes that to
// initialAdminFile.
func NewAuth(s *Store) (*Auth, error) {
	list, err := s.LoadUsers()
	if err != nil {
		return nil, err
	}
	a := &Auth{store: s, users: map[string]User{}, sessions: map[string]session{},
		logins: loginLimiter{m: map[string]loginCount{}, now: time.Now}, now: time.Now}
	for _, u := range list {
		a.users[u.Username] = u
	}
	if len(a.users) == 0 {
		if err := a.addFirstAdmin(); err != nil {
			return nil, err
		}
	}
	return a, nil
}

// addFirstAdmin creates "admin" with a random password, written to initialAdminFile first, so the password
// is never lost: a file left from an earlier database (its admin is gone) is replaced.
func (a *Auth) addFirstAdmin() error {
	path := filepath.Join(a.store.dir, initialAdminFile)
	pw := rand.Text()
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("remove the old %s: %w", initialAdminFile, err)
	}
	// O_EXCL: never write the password through a file or link that is already there.
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("write %s: %w", initialAdminFile, err)
	}
	_, err = f.WriteString(pw + "\n")
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = a.AddUser("admin", pw, "admin")
	}
	if err != nil {
		os.Remove(path) // best effort: the password of an account that was not created is no use
		return fmt.Errorf("create the first admin: %w", err)
	}
	slog.Info(`created user "admin"; its password is in the file`, "file", path)
	return nil
}

// dropInitialPassword deletes initialAdminFile once the first admin's password has been changed: from then
// on it holds a password that no longer works.
func (a *Auth) dropInitialPassword() {
	path := filepath.Join(a.store.dir, initialAdminFile)
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		slog.Warn("could not delete the file of the first admin password", "file", path, "err", err)
	}
}

func (a *Auth) saveLocked() error {
	list := make([]User, 0, len(a.users))
	for _, u := range a.users {
		list = append(list, u)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Username < list[j].Username })
	return a.store.SaveUsers(list)
}

var (
	errUserExists = errors.New("user already exists")
	errLastAdmin  = errors.New("the last admin cannot be deleted or get another role")
)

// AddUser expects input already validated by the API layer.
func (a *Auth) AddUser(name, password, role string) error {
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, ok := a.users[name]; ok {
		return errUserExists
	}
	a.users[name] = User{Username: name, Hash: string(hash), Role: role, CreatedAt: nowNano()}
	if err := a.saveLocked(); err != nil {
		delete(a.users, name)
		return err
	}
	return nil
}

// lastAdminLocked reports whether name is the only admin.
func (a *Auth) lastAdminLocked(name string) bool {
	for _, u := range a.users {
		if u.Role == "admin" && u.Username != name {
			return false
		}
	}
	return a.users[name].Role == "admin"
}

// dropSessionsLocked logs user name out everywhere.
func (a *Auth) dropSessionsLocked(name string) {
	for t, s := range a.sessions {
		if s.username == name {
			delete(a.sessions, t)
		}
	}
}

// DeleteUser refuses the last admin (errLastAdmin); the check and the delete are one step under the lock.
func (a *Auth) DeleteUser(name string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	u, ok := a.users[name]
	if !ok {
		return ErrNotFound
	}
	if a.lastAdminLocked(name) {
		return errLastAdmin
	}
	delete(a.users, name)
	if err := a.saveLocked(); err != nil {
		a.users[name] = u
		return err
	}
	a.dropSessionsLocked(name)
	return nil
}

// UpdateUser sets the role and the password of user name ("" keeps the old one) and ends that user's
// sessions. It expects input already validated by the API layer, and refuses to take the admin role from
// the last admin (errLastAdmin). The account keeps its creation time: it is still the same user. A new
// password of "admin" deletes initialAdminFile.
func (a *Auth) UpdateUser(name, role, password string) error {
	var hash []byte
	if password != "" {
		var err error
		if hash, err = bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost); err != nil {
			return err
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	old, ok := a.users[name]
	if !ok {
		return ErrNotFound
	}
	u := old
	if role != "" {
		if role != "admin" && a.lastAdminLocked(name) {
			return errLastAdmin
		}
		u.Role = role
	}
	if hash != nil {
		u.Hash = string(hash)
	}
	a.users[name] = u
	if err := a.saveLocked(); err != nil {
		a.users[name] = old
		return err
	}
	a.dropSessionsLocked(name)
	if hash != nil && name == "admin" {
		a.dropInitialPassword()
	}
	return nil
}

// Users returns username and role only, sorted.
func (a *Auth) Users() []User {
	a.mu.Lock()
	defer a.mu.Unlock()
	list := make([]User, 0, len(a.users))
	for _, u := range a.users {
		list = append(list, User{Username: u.Username, Role: u.Role})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Username < list[j].Username })
	return list
}

// roleAt returns the current role of the user name who did something at time at (saved a process version,
// created a webhook URL; RFC 3339), or "" when that user does not exist now. An account created after at
// is another user with a name that was used before: it does not get what the old account left behind.
// shortcut: users are told apart by name and creation time, so a save still in flight while its user is
// deleted and created again counts for the new account; give users an immutable id if that matters.
func (a *Auth) roleAt(name, at string) string {
	a.mu.Lock()
	u := a.users[name]
	a.mu.Unlock()
	if u.CreatedAt == "" {
		return u.Role // no such user (role ""), or an account from before creation times were recorded
	}
	created, err1 := time.Parse(time.RFC3339, u.CreatedAt)
	then, err2 := time.Parse(time.RFC3339, at)
	if err1 != nil || err2 != nil || created.After(then) {
		return ""
	}
	return u.Role
}

// adminAt reports whether roleAt(name, at) is admin.
func (a *Auth) adminAt(name, at string) bool { return a.roleAt(name, at) == "admin" }

// Login checks the password and returns a new session token.
func (a *Auth) Login(name, password string) (string, User, bool) {
	a.mu.Lock()
	u, ok := a.users[name]
	a.mu.Unlock()
	hash := dummyHash
	if ok {
		hash = []byte(u.Hash)
	}
	bcryptSem <- struct{}{}
	err := bcrypt.CompareHashAndPassword(hash, []byte(password))
	<-bcryptSem
	if err != nil || !ok {
		return "", User{}, false
	}
	token := rand.Text() + rand.Text() // 2 x 128 bits from crypto/rand
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	for t, s := range a.sessions { // sweep expired sessions so the map stays bounded
		if now.After(s.expires) {
			delete(a.sessions, t)
		}
	}
	a.sessions[token] = session{username: name, expires: now.Add(sessionTTL)}
	return token, u, true
}

func (a *Auth) Logout(token string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.sessions, token)
}

// userFor returns the current user of a session; the role is read from the user list,
// so a deleted user loses access at once.
func (a *Auth) userFor(token string) (User, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	s, ok := a.sessions[token]
	if !ok || a.now().After(s.expires) {
		delete(a.sessions, token)
		return User{}, false
	}
	u, ok := a.users[s.username]
	return u, ok
}

type ctxKey struct{}

func currentUser(r *http.Request) User {
	u, _ := r.Context().Value(ctxKey{}).(User)
	return u
}

// require wraps h so it runs only for a logged-in user with at least role minRole.
func (a *Auth) require(minRole string, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(sessionCookie)
		if err != nil {
			httpError(w, http.StatusUnauthorized, "not logged in")
			return
		}
		u, ok := a.userFor(c.Value)
		if !ok {
			httpError(w, http.StatusUnauthorized, "not logged in")
			return
		}
		if sw, ok := w.(*statusWriter); ok { // the request log names the user
			sw.user = u.Username
		}
		if roleRank[u.Role] < roleRank[minRole] {
			httpError(w, http.StatusForbidden, "your role may not do this")
			return
		}
		h(w, r.WithContext(context.WithValue(r.Context(), ctxKey{}, u)))
	}
}
