// Package push tells people's devices when a sync has brought new albums or
// files, through the browsers' own push services (Web Push).
//
// Each device opts in from Settings. A device belongs to the session it opted
// in with: signing out, being signed out or losing the account stops it. One
// sync makes at most one notification per device, and what it says follows the
// account's NSFW visibility at the moment it is sent.
//
// The site's key and the devices are kept in push.json. Losing that file only
// means devices have to opt in again, which the app does by itself the next
// time it is opened.
package push

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/AaronCheng1996/sendmemes-web/internal/account"
	"github.com/AaronCheng1996/sendmemes-web/internal/atomicfile"
	"github.com/AaronCheng1996/sendmemes-web/internal/library"
)

const (
	perAccount = 10 // devices; the oldest go first
	workers    = 4  // messages being sent at once
	// ttl is how long a push service holds a message for a device that is
	// off. News a day old is still news; older is noise.
	ttl = 24 * time.Hour
	// retryAfter is the wait before the one second attempt at a message the
	// push service could not take.
	retryAfter = time.Minute
)

var (
	ErrEndpoint = errors.New("push service not allowed")
	ErrKeys     = errors.New("invalid subscription keys")
	ErrOff      = errors.New("notifications are turned off")
	ErrNoDevice = errors.New("this device is not subscribed")
	ErrRefused  = errors.New("the push service refused the notification")
)

// Subscription is one device that wants to hear of new things.
type Subscription struct {
	Endpoint string `json:"endpoint"`
	P256dh   string `json:"p256dh"`
	Auth     string `json:"auth"`
	UserID   string `json:"user_id"`
	// Session is the session's key (account.SessionKey), never its token.
	Session string `json:"session"`
	// NSFW is whether the device also wants NSFW albums counted. It takes the
	// account being allowed to see them as well.
	NSFW bool   `json:"nsfw"`
	Lang string `json:"lang"` // "en" or "zh"
	// Site is the site's address as the device saw it, the fallback contact
	// for push services.
	Site      string    `json:"site"`
	CreatedAt time.Time `json:"created_at"`
}

// Accounts is what the service needs to know about sessions.
type Accounts interface {
	SessionUser(key string) (account.User, bool)
}

// Status is what the admin page shows.
type Status struct {
	Enabled bool   `json:"enabled"`
	Error   string `json:"error,omitempty"` // why it is not enabled
	Devices int    `json:"devices"`
	// The last time news went out.
	SentAt  time.Time `json:"sent_at"`
	Sent    int       `json:"sent"`
	Failed  int       `json:"failed"`
	Removed int       `json:"removed"`
	LastErr string    `json:"last_error,omitempty"`
}

type saved struct {
	Format        int            `json:"format"`
	Key           string         `json:"key"` // the VAPID private key, base64url
	Subscriptions []Subscription `json:"subscriptions"`
}

// Service keeps the devices and sends to them.
type Service struct {
	path     string
	accounts Accounts
	contact  string // PUSH_CONTACT, if set
	off      error  // set when push.json could not be read or made

	// For tests.
	now     func() time.Time
	client  *http.Client
	allowed func(endpoint string) error
	wait    time.Duration

	vapid *vapid

	mu     sync.Mutex
	subs   []Subscription
	status Status

	news chan []library.Change
}

// Open reads push.json, making it with a new key if it does not exist. A file
// that cannot be read is left alone and notifications stay off, so that the
// key every device subscribed with is not replaced by accident.
func Open(path string, accounts Accounts, contact string) *Service {
	s := &Service{
		path: path, accounts: accounts, contact: contact,
		now: time.Now, allowed: allowedEndpoint, wait: retryAfter,
		client: &http.Client{
			Timeout:       20 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		news: make(chan []library.Change, 4),
	}
	if err := s.load(); err != nil {
		s.off = err
		slog.Error("notifications are off", "err", err)
	}
	return s
}

func (s *Service) load() error {
	raw, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if err != nil {
			return err
		}
		if s.vapid, err = newVAPID(key); err != nil {
			return err
		}
		return s.save()
	}
	if err != nil {
		return err
	}
	var in saved
	if err := json.Unmarshal(raw, &in); err != nil {
		return fmt.Errorf("read %s: %w", s.path, err)
	}
	der, err := decodeKey(in.Key)
	if err != nil {
		return fmt.Errorf("read %s: %w", s.path, err)
	}
	key, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), der)
	if err != nil {
		return fmt.Errorf("read %s: %w", s.path, err)
	}
	if s.vapid, err = newVAPID(key); err != nil {
		return err
	}
	s.subs = in.Subscriptions
	return nil
}

// save writes push.json. The caller holds mu, or is Open.
func (s *Service) save() error {
	key, err := s.vapid.key.Bytes()
	if err != nil {
		return err
	}
	out := saved{Format: 1, Key: b64.EncodeToString(key), Subscriptions: s.subs}
	if out.Subscriptions == nil {
		out.Subscriptions = []Subscription{}
	}
	raw, err := json.MarshalIndent(out, "", " ")
	if err != nil {
		return err
	}
	return atomicfile.Write(s.path, raw)
}

// change edits the devices and saves them. If saving fails, nothing changed.
func (s *Service) change(edit func(subs []Subscription) []Subscription) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	before := s.subs
	s.subs = edit(slices.Clone(s.subs))
	if slices.Equal(before, s.subs) {
		return nil
	}
	if err := s.save(); err != nil {
		s.subs = before
		return err
	}
	return nil
}

// PublicKey is what a device subscribes with, or "" when notifications are off.
func (s *Service) PublicKey() string {
	if s.off != nil {
		return ""
	}
	return s.vapid.public
}

// Subscribe adds a device, or updates it if it is already known (whoever it
// belonged to before).
func (s *Service) Subscribe(sub Subscription) error {
	if s.off != nil {
		return ErrOff
	}
	if len(sub.Endpoint) > 2048 || s.allowed(sub.Endpoint) != nil {
		return ErrEndpoint
	}
	if err := checkKeys(sub.P256dh, sub.Auth); err != nil {
		return err
	}
	if sub.Lang != "zh" {
		sub.Lang = "en"
	}
	sub.CreatedAt = s.now()
	return s.change(func(subs []Subscription) []Subscription {
		if i := slices.IndexFunc(subs, func(o Subscription) bool { return o.Endpoint == sub.Endpoint }); i >= 0 {
			if subs[i].UserID == sub.UserID {
				sub.CreatedAt = subs[i].CreatedAt
			}
			subs = slices.Delete(subs, i, i+1)
		}
		subs = append(subs, sub)
		// Too many for one account: the oldest go.
		var mine []int
		for i, o := range subs {
			if o.UserID == sub.UserID {
				mine = append(mine, i)
			}
		}
		if extra := len(mine) - perAccount; extra > 0 {
			slices.SortFunc(mine, func(a, b int) int { return subs[a].CreatedAt.Compare(subs[b].CreatedAt) })
			drop := map[string]bool{}
			for _, i := range mine[:extra] {
				drop[subs[i].Endpoint] = true
			}
			subs = slices.DeleteFunc(subs, func(o Subscription) bool { return drop[o.Endpoint] })
		}
		return subs
	})
}

// Settings is what a device already subscribed asked for last time.
func (s *Service) Settings(userID, endpoint string) (Subscription, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, o := range s.subs {
		if o.Endpoint == endpoint && o.UserID == userID {
			return o, true
		}
	}
	return Subscription{}, false
}

func checkKeys(p256dh, auth string) error {
	pub, err := decodeKey(p256dh)
	if err != nil {
		return ErrKeys
	}
	if _, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), pub); err != nil {
		return ErrKeys
	}
	if a, err := decodeKey(auth); err != nil || len(a) != 16 {
		return ErrKeys
	}
	return nil
}

// Unsubscribe removes one of userID's devices.
func (s *Service) Unsubscribe(userID, endpoint string) error {
	return s.remove(func(o Subscription) bool { return o.UserID == userID && o.Endpoint == endpoint })
}

// ForgetSession removes the devices subscribed with a session that has ended.
func (s *Service) ForgetSession(key string) error {
	return s.remove(func(o Subscription) bool { return o.Session == key })
}

// ForgetUser removes every device of an account.
func (s *Service) ForgetUser(id string) error {
	return s.remove(func(o Subscription) bool { return o.UserID == id })
}

func (s *Service) remove(match func(Subscription) bool) error {
	if s.off != nil {
		return nil
	}
	return s.change(func(subs []Subscription) []Subscription { return slices.DeleteFunc(subs, match) })
}

// Status is how notifications are doing.
func (s *Service) Status() Status {
	if s.off != nil {
		return Status{Error: s.off.Error()}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.status
	st.Enabled, st.Devices = true, len(s.subs)
	return st
}

// --- news -----------------------------------------------------------------------

// AfterSync is for library.Store.AfterSync: it queues news of what the sync
// brought. Nothing is announced on a first sync, nor when most of the library
// looks new, which is the library being indexed again rather than news.
func (s *Service) AfterSync(prev, next *library.Snapshot) {
	if s.off != nil || prev.MediaCount() == 0 {
		return
	}
	changes := library.Diff(prev, next)
	n := 0
	for _, c := range changes {
		n += len(c.Media)
	}
	switch {
	case n == 0:
		return
	case n > 50 && n > next.MediaCount()/2:
		slog.Info("not announcing new files: most of the library looks new", "new", n, "media", next.MediaCount())
		return
	}
	select {
	case s.news <- changes:
	default:
		slog.Warn("notifications are falling behind; dropping news", "new", n)
	}
}

// Run sends the news AfterSync queues until ctx ends.
func (s *Service) Run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case changes := <-s.news:
			s.announce(ctx, changes)
		}
	}
}

// announce sends each device its own account of changes.
func (s *Service) announce(ctx context.Context, changes []library.Change) {
	s.mu.Lock()
	subs := slices.Clone(s.subs)
	s.mu.Unlock()

	var (
		mu           sync.Mutex
		sent, failed int
		lastErr      string
		gone         = map[string]bool{}
		wg           sync.WaitGroup
		slots        = make(chan struct{}, workers)
	)
	for _, sub := range subs {
		u, ok := s.accounts.SessionUser(sub.Session)
		if !ok || u.ID != sub.UserID {
			gone[sub.Endpoint] = true // signed out, disabled or deleted
			continue
		}
		msg, ok := compose(changes, sub.Lang, sub.NSFW && u.SeesNSFW())
		if !ok {
			continue
		}
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			expired, err := s.deliver(ctx, &sub, msg, true)
			mu.Lock()
			defer mu.Unlock()
			switch {
			case expired:
				gone[sub.Endpoint] = true
			case err != nil:
				failed++
				lastErr = err.Error()
				slog.Warn("notification not sent", "user", sub.UserID, "endpoint", endpointName(sub.Endpoint), "err", err)
			default:
				sent++
			}
		})
	}
	wg.Wait()
	if len(gone) > 0 {
		s.remove(func(o Subscription) bool { return gone[o.Endpoint] })
	}
	s.mu.Lock()
	s.status.SentAt, s.status.Sent, s.status.Failed, s.status.Removed, s.status.LastErr = s.now(), sent, failed, len(gone), lastErr
	s.mu.Unlock()
	slog.Info("notifications sent", "sent", sent, "failed", failed, "removed", len(gone))
}

// Test sends the test notification to one of userID's devices.
func (s *Service) Test(ctx context.Context, userID, endpoint string) error {
	if s.off != nil {
		return ErrOff
	}
	sub, ok := s.Settings(userID, endpoint)
	if !ok {
		return ErrNoDevice
	}
	expired, err := s.deliver(ctx, &sub, testMessage(sub.Lang), false)
	if expired {
		s.Unsubscribe(userID, endpoint)
		return ErrNoDevice
	}
	if err != nil {
		return fmt.Errorf("%w: %w", ErrRefused, err)
	}
	return nil
}

// deliver sends one message, trying once more after a while if the push
// service could not take it. expired means the device has unsubscribed.
func (s *Service) deliver(ctx context.Context, sub *Subscription, msg Message, retry bool) (expired bool, err error) {
	plain, err := json.Marshal(msg)
	if err != nil {
		return false, err
	}
	for attempt := 0; ; attempt++ {
		var again bool
		expired, again, err = s.post(ctx, sub, plain)
		if !again || !retry || attempt > 0 {
			return expired, err
		}
		select {
		case <-ctx.Done():
			return false, err
		case <-time.After(s.wait):
		}
	}
}

// post makes one attempt. again means it is worth trying later.
func (s *Service) post(ctx context.Context, sub *Subscription, plain []byte) (expired, again bool, err error) {
	if err := s.allowed(sub.Endpoint); err != nil {
		return true, false, err // only possible if push.json was edited by hand
	}
	body, err := seal(plain, sub)
	if err != nil {
		return true, false, err // keys that cannot be used will not get better
	}
	contact := s.contact
	if contact == "" {
		contact = sub.Site
	}
	auth, err := s.vapid.authorization(sub.Endpoint, contact, s.now())
	if err != nil {
		return false, false, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, sub.Endpoint, bytes.NewReader(body))
	if err != nil {
		return true, false, err
	}
	req.Header.Set("Authorization", auth)
	req.Header.Set("Content-Encoding", "aes128gcm")
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("TTL", fmt.Sprint(int(ttl.Seconds())))
	req.Header.Set("Urgency", "normal")
	resp, err := s.client.Do(req)
	if err != nil {
		return false, true, err
	}
	defer resp.Body.Close()
	detail, _ := io.ReadAll(io.LimitReader(resp.Body, 300))
	switch code := resp.StatusCode; {
	case code >= 200 && code < 300:
		return false, false, nil
	case code == http.StatusNotFound || code == http.StatusGone:
		return true, false, nil
	case code == http.StatusTooManyRequests || code >= 500:
		return false, true, fmt.Errorf("push service answered %s", resp.Status)
	default:
		return false, false, fmt.Errorf("push service answered %s: %s", resp.Status, strings.TrimSpace(string(detail)))
	}
}

// endpointName is enough of an endpoint to tell devices apart in the log
// without writing the address that delivers to them.
func endpointName(endpoint string) string {
	sum := sha256.Sum256([]byte(endpoint))
	host := endpoint
	if i := strings.Index(host, "://"); i >= 0 {
		host = host[i+3:]
	}
	if i := strings.IndexByte(host, '/'); i >= 0 {
		host = host[:i]
	}
	return host + "#" + hex.EncodeToString(sum[:4])
}
