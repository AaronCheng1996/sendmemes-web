package account

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func open(t *testing.T) *Store {
	t.Helper()
	// Not t.TempDir: on Windows a virus scanner may still be reading the file
	// when the test ends, which is no reason to fail it.
	dir, err := os.MkdirTemp("", "sendmemes")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	s, err := Open(filepath.Join(dir, "accounts.json"))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// join makes an account and returns a session of its.
func join(t *testing.T, s *Store, name string, in Invite) string {
	t.Helper()
	_, invite, err := s.Invite(in)
	if err != nil {
		t.Fatal(err)
	}
	token, err := s.Join(invite, name, "password-"+name)
	if err != nil {
		t.Fatal(err)
	}
	return token
}

func whose(s *Store, token string) string {
	u, _, _ := s.Session(token)
	return u.Name
}

func TestInviteMakesOneAccount(t *testing.T) {
	s := open(t)
	_, invite, _ := s.Invite(Invite{NSFW: true})
	for _, bad := range []struct {
		name, password string
		want           error
	}{{"", "long enough", ErrBadName}, {"a b", "long enough", ErrBadName}, {"a\u200bb", "long enough", ErrBadName}, {"ok", "short", ErrBadPassword}} {
		if _, err := s.Join(invite, bad.name, bad.password); !errors.Is(err, bad.want) {
			t.Errorf("%q / %q: %v", bad.name, bad.password, err)
		}
	}
	token, err := s.Join(invite, " 小明 ", "long enough")
	if err != nil || whose(s, token) != "小明" {
		t.Fatalf("%v, signed in as %q", err, whose(s, token))
	}
	u, _, _ := s.Session(token)
	if !u.NSFW || u.Admin || u.SeesNSFW() {
		t.Errorf("%+v: the invitation allowed NSFW, but seeing it is still up to the owner", u)
	}
	if _, err := s.Join(invite, "second", "long enough"); !errors.Is(err, ErrBadInvite) {
		t.Errorf("used twice: %v", err)
	}
	if _, err := s.Join("made up", "second", "long enough"); !errors.Is(err, ErrBadInvite) {
		t.Errorf("made-up token: %v", err)
	}
	_, invite, _ = s.Invite(Invite{})
	join(t, s, "Ming", Invite{})
	if _, err := s.Join(invite, "MING", "long enough"); !errors.Is(err, ErrNameTaken) {
		t.Errorf("a name differing only in case: %v", err)
	}
}

func TestInviteUsedAtTheSameTimeMakesOneAccount(t *testing.T) {
	s := open(t)
	_, invite, _ := s.Invite(Invite{})
	var wg sync.WaitGroup
	for i := range 4 {
		wg.Go(func() { s.Join(invite, fmt.Sprint("friend", i), "long enough") })
	}
	wg.Wait()
	if users, _ := s.List(); len(users) != 1 {
		t.Fatalf("%d accounts", len(users))
	}
}

func TestInviteExpiresAndCanBeRevoked(t *testing.T) {
	s := open(t)
	in, invite, _ := s.Invite(Invite{})
	s.Revoke(in.ID)
	if _, err := s.CheckInvite(invite); !errors.Is(err, ErrBadInvite) {
		t.Errorf("revoked: %v", err)
	}
	_, invite, _ = s.Invite(Invite{})
	s.now = func() time.Time { return time.Now().Add(InviteFor + time.Minute) }
	if _, err := s.CheckInvite(invite); !errors.Is(err, ErrBadInvite) {
		t.Errorf("expired: %v", err)
	}
}

func TestLogin(t *testing.T) {
	s := open(t)
	join(t, s, "Ann", Invite{})
	token, err := s.Login("ann", "password-Ann") // names ignore case
	if err != nil || whose(s, token) != "Ann" {
		t.Fatalf("%v", err)
	}
	for _, c := range [][2]string{{"Ann", "nope"}, {"nobody", "decoy"}, {"", ""}} {
		if _, err := s.Login(c[0], c[1]); !errors.Is(err, ErrWrongLogin) {
			t.Errorf("%v: %v", c, err)
		}
	}
	s.Logout(token)
	if whose(s, token) != "" {
		t.Error("signed out, yet the session works")
	}
}

func TestGuessingIsLimited(t *testing.T) {
	s := open(t)
	join(t, s, "Ann", Invite{})
	join(t, s, "Bob", Invite{})
	var wg sync.WaitGroup
	for range maxTries + 5 { // all at once must not slip past the count
		wg.Go(func() { s.Login("Ann", "guess") })
	}
	wg.Wait()
	if _, err := s.Login("ANN", "password-Ann"); !errors.Is(err, ErrTooMany) {
		t.Errorf("after many guesses: %v", err)
	}
	if _, err := s.Login("Bob", "password-Bob"); err != nil {
		t.Errorf("someone else: %v", err)
	}
	s.now = func() time.Time { return time.Now().Add(triesFor + time.Minute) }
	if _, err := s.Login("Ann", "password-Ann"); err != nil {
		t.Errorf("later: %v", err)
	}
}

func TestPasswordChangeSignsOutOtherDevices(t *testing.T) {
	s := open(t)
	here := join(t, s, "Ann", Invite{})
	there, _ := s.Login("Ann", "password-Ann")
	u, _, _ := s.Session(here)
	if err := s.ChangePassword(u.ID, here, "wrong", "a new password"); !errors.Is(err, ErrWrongLogin) {
		t.Fatalf("with the wrong old password: %v", err)
	}
	if err := s.ChangePassword(u.ID, here, "password-Ann", "a new password"); err != nil {
		t.Fatal(err)
	}
	if whose(s, here) != "Ann" || whose(s, there) != "" {
		t.Errorf("here %q, there %q", whose(s, here), whose(s, there))
	}
	if _, err := s.Login("Ann", "password-Ann"); !errors.Is(err, ErrWrongLogin) {
		t.Errorf("the old password: %v", err)
	}
}

func TestPasswordReset(t *testing.T) {
	s := open(t)
	old := join(t, s, "Ann", Invite{})
	u, _, _ := s.Session(old)
	_, link, err := s.Invite(Invite{UserID: u.ID})
	if err != nil {
		t.Fatal(err)
	}
	if name, _ := s.CheckInvite(link); name != "Ann" {
		t.Errorf("the link is for %q", name)
	}
	token, err := s.Join(link, "ignored", "a new password")
	if err != nil || whose(s, token) != "Ann" || whose(s, old) != "" {
		t.Fatalf("%v; now %q, before %q", err, whose(s, token), whose(s, old))
	}
	if users, _ := s.List(); len(users) != 1 {
		t.Errorf("%d accounts", len(users))
	}
}

func TestDisabledAccountIsShutOut(t *testing.T) {
	s := open(t)
	token := join(t, s, "Ann", Invite{Admin: true})
	u, _, _ := s.Session(token)
	if !s.HasAdmin() {
		t.Error("no admin")
	}
	s.Edit(u.ID, func(u *User) { u.Disabled = true })
	if whose(s, token) != "" || s.HasAdmin() {
		t.Error("still in")
	}
	if _, err := s.Login("Ann", "password-Ann"); !errors.Is(err, ErrWrongLogin) {
		t.Errorf("login: %v", err)
	}
	s.Edit(u.ID, func(u *User) { u.Disabled = false })
	if whose(s, token) != "" {
		t.Error("the old session came back")
	}
	if _, err := s.Login("Ann", "password-Ann"); err != nil {
		t.Errorf("login once allowed again: %v", err)
	}
}

func TestSessionLastsAsLongAsItIsUsed(t *testing.T) {
	s := open(t)
	token := join(t, s, "Ann", Invite{})
	at := time.Now()
	s.now = func() time.Time { return at }
	for range 5 {
		at = at.Add(SessionFor - time.Hour)
		if _, renewed, ok := s.Session(token); !ok || !renewed {
			t.Fatalf("in use: ok %v, renewed %v", ok, renewed)
		}
		if _, renewed, _ := s.Session(token); renewed {
			t.Fatal("renewed twice in a row")
		}
	}
	at = at.Add(SessionFor + time.Hour)
	if _, _, ok := s.Session(token); ok {
		t.Error("still good after being left alone")
	}
}

func TestAccountsSurviveARestartAndHoldNoSecrets(t *testing.T) {
	s := open(t)
	token := join(t, s, "Ann", Invite{})
	_, invite, _ := s.Invite(Invite{Note: "for Bob"})
	again, err := Open(s.path)
	if err != nil || whose(again, token) != "Ann" {
		t.Fatalf("%v; signed in as %q", err, whose(again, token))
	}
	raw, _ := os.ReadFile(s.path)
	for _, secret := range []string{token, invite, "password-Ann"} {
		if strings.Contains(string(raw), secret) {
			t.Errorf("%s is in the file", secret)
		}
	}
	os.WriteFile(s.path, []byte(`{"users": [`), 0o600)
	if _, err := Open(s.path); err == nil {
		t.Error("a damaged file must not be mistaken for a new site")
	}
}

func TestFailedSaveChangesNothing(t *testing.T) {
	s := open(t)
	token := join(t, s, "Ann", Invite{})
	u, _, _ := s.Session(token)
	s.path = filepath.Join(s.path, "not-a-folder", "x")
	if _, err := s.Edit(u.ID, func(u *User) { u.NSFW = true }); err == nil {
		t.Fatal("should have failed")
	}
	if u, _, ok := s.Session(token); !ok || u.NSFW {
		t.Errorf("%+v %v", u, ok)
	}
}

func TestHearts(t *testing.T) {
	s := open(t)
	token := join(t, s, "Ann", Invite{})
	u, _, _ := s.Session(token)
	first, _ := s.Save(u.ID, "1", "cats")
	again, _ := s.Save(u.ID, "2", "cats")
	s.Save(u.ID, "1", "cats")
	if !first || again {
		t.Errorf("first like %v, second %v", first, again)
	}
	before, _, _ := s.Session(token)
	s.Unsave(u.ID, "2")
	after, _, _ := s.Session(token)
	if fmt.Sprint(before.Saved, after.Saved) != "[1 2] [1]" {
		t.Errorf("%v, then %v", before.Saved, after.Saved)
	}
}
