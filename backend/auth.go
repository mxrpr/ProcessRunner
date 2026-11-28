package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"net/http"
	"sort"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
)

const (
	sessionTTL    = 12 * time.Hour
	sessionCookie = "session"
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
}

// dummyHash makes a login for an unknown user cost as much as a wrong password (no user enumeration by timing).
var dummyHash, _ = bcrypt.GenerateFromPassword([]byte("dummy password"), bcrypt.DefaultCost)

// NewAuth loads users; with none, it creates "admin" and prints its random password once.
func NewAuth(s *Store) (*Auth, error) {
	list, err := s.LoadUsers()
	if err != nil {
		return nil, err
	}
	a := &Auth{store: s, users: map[string]User{}, sessions: map[string]session{}}
	for _, u := range list {
		a.users[u.Username] = u
	}
	if len(a.users) == 0 {
		pw := rand.Text()
		if err := a.AddUser("admin", pw, "admin"); err != nil {
			return nil, err
		}
		fmt.Printf("Created user \"admin\" with password %s (shown only once)\n", pw)
	}
	return a, nil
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
// the last admin (errLastAdmin). The account keeps its creation time: it is still the same user.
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
	if bcrypt.CompareHashAndPassword(hash, []byte(password)) != nil || !ok {
		return "", User{}, false
	}
	token := rand.Text() + rand.Text() // 2 x 128 bits from crypto/rand
	now := time.Now()
	a.mu.Lock()
	defer a.mu.Unlock()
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
	if !ok || time.Now().After(s.expires) {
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
