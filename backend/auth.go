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

var errUserExists = errors.New("user already exists")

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
	a.users[name] = User{Username: name, Hash: string(hash), Role: role}
	if err := a.saveLocked(); err != nil {
		delete(a.users, name)
		return err
	}
	return nil
}

func (a *Auth) DeleteUser(name string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	u, ok := a.users[name]
	if !ok {
		return ErrNotFound
	}
	delete(a.users, name)
	if err := a.saveLocked(); err != nil {
		a.users[name] = u
		return err
	}
	for t, s := range a.sessions {
		if s.username == name {
			delete(a.sessions, t)
		}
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

// role returns the current role of user name; false when there is no such user.
func (a *Auth) role(name string) (string, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	u, ok := a.users[name]
	return u.Role, ok
}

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
