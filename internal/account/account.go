// Package account keeps the people who may use the site: their accounts, the
// invitations that create them, and the devices they are signed in on.
//
// There are a few dozen of them at most, so everything lives in memory and in
// one JSON file that is rewritten on every change.
package account

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/AaronCheng1996/sendmemes-web/internal/atomicfile"
)

const (
	// SessionFor is how long a device stays signed in without being used.
	SessionFor = 90 * 24 * time.Hour
	// InviteFor is how long an invitation stays good.
	InviteFor = 7 * 24 * time.Hour

	renewEvery  = 24 * time.Hour // how often use extends a session
	maxSessions = 20             // per account; the least recently used go first
	maxSaved    = 5000           // per account; the oldest go first

	// Wrong passwords allowed per name.
	maxTries = 10
	triesFor = 15 * time.Minute
)

// What can go wrong. The text is what the API reports; the app puts it into
// words.
var (
	ErrWrongLogin  = errors.New("wrong name or password")
	ErrTooMany     = errors.New("too many attempts")
	ErrBadInvite   = errors.New("invitation not valid")
	ErrBadName     = errors.New("name not allowed")
	ErrNameTaken   = errors.New("name taken")
	ErrBadPassword = errors.New("password too short")
	ErrNotFound    = errors.New("no such account")
)

// User is one account.
type User struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Password string `json:"password"` // hashed
	Admin    bool   `json:"admin"`
	// NSFW is whether an admin lets this account see NSFW albums; ShowNSFW is
	// whether its owner wants to. It takes both.
	NSFW      bool      `json:"nsfw"`
	ShowNSFW  bool      `json:"show_nsfw"`
	Disabled  bool      `json:"disabled"`
	CreatedAt time.Time `json:"created_at"`
	SeenAt    time.Time `json:"seen_at"`

	// Neither list is ever modified in place, so copies of a User are safe.
	Saved []string `json:"saved"` // hearted files, newest first
	Liked []string `json:"liked"` // albums whose like has been passed on
}

// SeesNSFW reports whether NSFW albums exist as far as this account goes.
func (u *User) SeesNSFW() bool { return u.NSFW && u.ShowNSFW }

// Invite lets whoever holds its link create an account, or, with UserID set,
// choose a new password for one.
type Invite struct {
	ID        string    `json:"id"`
	Token     string    `json:"token"` // hashed
	Note      string    `json:"note"`
	Admin     bool      `json:"admin"`
	NSFW      bool      `json:"nsfw"`
	UserID    string    `json:"user_id,omitempty"`
	ExpiresAt time.Time `json:"expires_at"`
}

type session struct {
	UserID string    `json:"user_id"`
	SeenAt time.Time `json:"seen_at"`
}

type state struct {
	Users    []*User             `json:"users"`
	Invites  []*Invite           `json:"invites"`
	Sessions map[string]*session `json:"sessions"` // by hashed token
}

func (d *state) user(id string) *User {
	for _, u := range d.Users {
		if u.ID == id {
			return u
		}
	}
	return nil
}

func (d *state) named(name string) *User {
	for _, u := range d.Users {
		if strings.EqualFold(u.Name, name) {
			return u
		}
	}
	return nil
}

func (d *state) signOut(userID, exceptSession string) {
	for id, s := range d.Sessions {
		if s.UserID == userID && id != exceptSession {
			delete(d.Sessions, id)
		}
	}
}

// Store is the accounts file.
type Store struct {
	path string
	now  func() time.Time

	mu    sync.Mutex
	data  state
	saved []byte // what is on disk

	// Recent wrong passwords, by hash of the name so that made-up names
	// cannot use up memory.
	tries [4096]struct {
		n     int
		since time.Time
	}
}

// Open reads the accounts at path. A file that exists but cannot be read is an
// error: starting afresh would hand the site to whoever signed up first.
func Open(path string) (*Store, error) {
	s := &Store{path: path, now: time.Now, saved: []byte("{}")}
	raw, err := os.ReadFile(path)
	if err == nil {
		s.saved = raw
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	if err := s.restore(); err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	return s, nil
}

func (s *Store) restore() error {
	s.data = state{}
	err := json.Unmarshal(s.saved, &s.data)
	if s.data.Sessions == nil {
		s.data.Sessions = map[string]*session{}
	}
	return err
}

// update changes the accounts and saves them. If either fails, nothing has
// changed.
func (s *Store) update(change func(d *state) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	err := change(&s.data)
	var raw []byte
	if err == nil {
		raw, err = json.MarshalIndent(&s.data, "", " ")
	}
	if err == nil {
		err = atomicfile.Write(s.path, raw)
	}
	if err != nil {
		s.restore() // it was valid JSON when it was saved
		return err
	}
	s.saved = raw
	return nil
}

// --- signing in -----------------------------------------------------------------

// Login checks a password and starts a session.
func (s *Store) Login(name, password string) (token string, err error) {
	name = strings.TrimSpace(name)
	if !s.mayTry(name) {
		return "", ErrTooMany
	}
	s.mu.Lock()
	var u User
	if found := s.data.named(name); found != nil {
		u = *found
	}
	s.mu.Unlock()

	hash := u.Password
	if hash == "" {
		hash = decoy
	}
	if right := checkPassword(hash, password); !right || u.Password == "" {
		return "", ErrWrongLogin
	}
	s.forgive(name)
	err = s.update(func(d *state) error {
		// Things may have changed while the password was being checked.
		now := d.user(u.ID)
		if now == nil || now.Disabled || now.Password != u.Password {
			return ErrWrongLogin
		}
		token = s.begin(d, now)
		return nil
	})
	return token, err
}

// mayTry counts an attempt to sign in as name, unless there have been too many.
// Counting before checking means attempts made at the same time all count.
func (s *Store) mayTry(name string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	t := &s.tries[bucket(name)]
	if now := s.now(); now.Sub(t.since) > triesFor {
		t.n, t.since = 0, now
	}
	if t.n >= maxTries {
		return false
	}
	t.n++
	return true
}

func (s *Store) forgive(name string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.tries[bucket(name)].n = 0
}

func bucket(name string) int {
	sum := sha256.Sum256([]byte(strings.ToLower(name)))
	return (int(sum[0])<<8 | int(sum[1])) % 4096
}

// begin starts a session, dropping expired ones while it is at it.
func (s *Store) begin(d *state, u *User) (token string) {
	now := s.now()
	var mine []string
	for id, ss := range d.Sessions {
		if now.Sub(ss.SeenAt) > SessionFor {
			delete(d.Sessions, id)
		} else if ss.UserID == u.ID {
			mine = append(mine, id)
		}
	}
	slices.SortFunc(mine, func(a, b string) int { return d.Sessions[b].SeenAt.Compare(d.Sessions[a].SeenAt) })
	for _, id := range mine[min(len(mine), maxSessions-1):] {
		delete(d.Sessions, id)
	}
	token = randomToken()
	d.Sessions[hashToken(token)] = &session{UserID: u.ID, SeenAt: now}
	u.SeenAt = now
	return token
}

// Session finds whose session a token is. renewed means its life was just
// extended, so the cookie holding it should be as well.
func (s *Store) Session(token string) (u User, renewed, ok bool) {
	id := hashToken(token)
	s.mu.Lock()
	ss := s.data.Sessions[id]
	var found *User
	if ss != nil {
		found = s.data.user(ss.UserID)
	}
	age := time.Duration(0)
	if found != nil {
		u, age = *found, s.now().Sub(ss.SeenAt)
	}
	s.mu.Unlock()

	if found == nil || u.Disabled || age > SessionFor {
		return User{}, false, false
	}
	if age > renewEvery {
		s.update(func(d *state) error { // failing only means trying again on the next request
			if ss, u := d.Sessions[id], d.user(u.ID); ss != nil && u != nil {
				ss.SeenAt, u.SeenAt = s.now(), s.now()
			}
			return nil
		})
		renewed = true
	}
	return u, renewed, true
}

// SessionKey is how a session is known without its token: what the accounts
// file stores in the token's place.
func SessionKey(token string) string { return hashToken(token) }

// SessionUser is whose session key is, if it is still good. Unlike Session it
// does not extend it: something sent to the device is not the device in use.
func (s *Store) SessionUser(key string) (User, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ss := s.data.Sessions[key]
	if ss == nil || s.now().Sub(ss.SeenAt) > SessionFor {
		return User{}, false
	}
	u := s.data.user(ss.UserID)
	if u == nil || u.Disabled {
		return User{}, false
	}
	return *u, true
}

// Logout ends one session.
func (s *Store) Logout(token string) error {
	id := hashToken(token)
	s.mu.Lock()
	_, ok := s.data.Sessions[id]
	s.mu.Unlock()
	if !ok {
		return nil
	}
	return s.update(func(d *state) error {
		delete(d.Sessions, id)
		return nil
	})
}

// ChangePassword sets a new password and signs out every other device.
func (s *Store) ChangePassword(userID, token, old, password string) error {
	if !validPassword(password) {
		return ErrBadPassword
	}
	s.mu.Lock()
	var u User
	if found := s.data.user(userID); found != nil {
		u = *found
	}
	s.mu.Unlock()
	if !s.mayTry(u.Name) {
		return ErrTooMany
	}
	if !checkPassword(u.Password, old) {
		return ErrWrongLogin
	}
	s.forgive(u.Name)
	hash := hashPassword(password)
	return s.update(func(d *state) error {
		now := d.user(userID)
		if now == nil || now.Password != u.Password {
			return ErrWrongLogin
		}
		now.Password = hash
		d.signOut(userID, hashToken(token))
		return nil
	})
}

// --- invitations ------------------------------------------------------------------

// Invite creates an invitation. The returned token goes into the link, and
// cannot be had again.
func (s *Store) Invite(in Invite) (Invite, string, error) {
	token := randomToken()
	in.ID, in.Token, in.ExpiresAt = randomID(), hashToken(token), s.now().Add(InviteFor)
	err := s.update(func(d *state) error {
		if in.UserID != "" && d.user(in.UserID) == nil {
			return ErrNotFound
		}
		d.Invites = slices.DeleteFunc(d.Invites, func(x *Invite) bool {
			return s.now().After(x.ExpiresAt) || (in.UserID != "" && x.UserID == in.UserID)
		})
		d.Invites = append(d.Invites, &in)
		return nil
	})
	return in, token, err
}

// Revoke withdraws an invitation.
func (s *Store) Revoke(id string) error {
	return s.update(func(d *state) error {
		d.Invites = slices.DeleteFunc(d.Invites, func(x *Invite) bool { return x.ID == id })
		return nil
	})
}

// CheckInvite looks an invitation up without using it. name is whose password
// it resets, or empty when it is for a new account.
func (s *Store) CheckInvite(token string) (name string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, u, err := s.invite(&s.data, token)
	if u != nil {
		name = u.Name
	}
	return name, err
}

func (s *Store) invite(d *state, token string) (*Invite, *User, error) {
	hash := hashToken(token)
	for _, in := range d.Invites {
		if in.Token != hash || s.now().After(in.ExpiresAt) {
			continue
		}
		if in.UserID == "" {
			return in, nil, nil
		}
		if u := d.user(in.UserID); u != nil {
			return in, u, nil
		}
	}
	return nil, nil, ErrBadInvite
}

// Join uses an invitation up and signs in. name is ignored when the
// invitation is to reset a password.
func (s *Store) Join(inviteToken, name, password string) (token string, err error) {
	name = strings.TrimSpace(name)
	owner, err := s.CheckInvite(inviteToken)
	switch {
	case err != nil:
		return "", err
	case owner == "" && !validName(name):
		return "", ErrBadName
	case !validPassword(password):
		return "", ErrBadPassword
	}
	hash := hashPassword(password)
	err = s.update(func(d *state) error {
		in, u, err := s.invite(d, inviteToken)
		if err != nil {
			return err
		}
		if u == nil {
			if d.named(name) != nil {
				return ErrNameTaken
			}
			u = &User{ID: randomID(), Name: name, Admin: in.Admin, NSFW: in.NSFW, CreatedAt: s.now()}
			d.Users = append(d.Users, u)
		}
		if u.Disabled {
			return ErrBadInvite
		}
		u.Password = hash
		d.signOut(u.ID, "")
		d.Invites = slices.DeleteFunc(d.Invites, func(x *Invite) bool { return x.ID == in.ID })
		token = s.begin(d, u)
		return nil
	})
	if err == nil && owner != "" {
		s.forgive(owner) // whoever was locked out is the one who needed this
	}
	return token, err
}

// --- managing -----------------------------------------------------------------

// HasAdmin reports whether anyone can manage the site.
func (s *Store) HasAdmin() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.ContainsFunc(s.data.Users, func(u *User) bool { return u.Admin && !u.Disabled })
}

// List returns every account, and the invitations not yet used.
func (s *Store) List() (users []User, invites []Invite) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, u := range s.data.Users {
		users = append(users, *u)
	}
	for _, in := range s.data.Invites {
		if in.UserID == "" && s.now().Before(in.ExpiresAt) {
			invites = append(invites, *in)
		}
	}
	return users, invites
}

// Edit changes an account. Disabling one signs it out everywhere.
func (s *Store) Edit(id string, change func(u *User)) (User, error) {
	var out User
	err := s.update(func(d *state) error {
		u := d.user(id)
		if u == nil {
			return ErrNotFound
		}
		change(u)
		if u.Disabled {
			d.signOut(id, "")
		}
		out = *u
		return nil
	})
	return out, err
}

// Delete removes an account and everything of its.
func (s *Store) Delete(id string) error {
	return s.update(func(d *state) error {
		d.Users = slices.DeleteFunc(d.Users, func(u *User) bool { return u.ID == id })
		d.Invites = slices.DeleteFunc(d.Invites, func(x *Invite) bool { return x.UserID == id })
		d.signOut(id, "")
		return nil
	})
}

// --- hearts -------------------------------------------------------------------

// Save hearts a file. firstLike reports that it is the account's first from
// that album, which counts as liking the album.
func (s *Store) Save(userID, mediaID, albumID string) (firstLike bool, err error) {
	_, err = s.Edit(userID, func(u *User) {
		saved := append([]string{mediaID}, without(u.Saved, mediaID)...)
		u.Saved = saved[:min(len(saved), maxSaved)]
		if firstLike = !slices.Contains(u.Liked, albumID); firstLike {
			u.Liked = append(slices.Clone(u.Liked), albumID)
		}
	})
	return firstLike, err
}

// Unsave takes a heart back. The album stays liked.
func (s *Store) Unsave(userID, mediaID string) error {
	_, err := s.Edit(userID, func(u *User) { u.Saved = without(u.Saved, mediaID) })
	return err
}

// Unlike forgets a like that could not be passed on, so the next heart tries
// again.
func (s *Store) Unlike(userID, albumID string) error {
	_, err := s.Edit(userID, func(u *User) { u.Liked = without(u.Liked, albumID) })
	return err
}

func without(list []string, id string) []string {
	out := make([]string, 0, len(list))
	for _, x := range list {
		if x != id {
			out = append(out, x)
		}
	}
	return out
}

// --- tokens -------------------------------------------------------------------

func randomToken() string {
	b := make([]byte, 32)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

func randomID() string {
	b := make([]byte, 8)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// hashToken is what is stored of a token, so that the file does not let anyone
// who reads it sign in. Tokens are random enough not to need a slow hash.
func hashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}
