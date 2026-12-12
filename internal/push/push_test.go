package push

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/AaronCheng1996/sendmemes-web/internal/account"
	"github.com/AaronCheng1996/sendmemes-web/internal/library"
)

func mustDecode(t *testing.T, s string) []byte {
	t.Helper()
	b, err := decodeKey(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// The example in RFC 8291, section 5 and appendix A.
func TestEncryptMatchesRFC8291(t *testing.T) {
	asKey, err := ecdh.P256().NewPrivateKey(mustDecode(t, "yfWPiYE-n46HLnH0KqZOF1fJJU3MYrct3AELtAQ-oRw"))
	if err != nil {
		t.Fatal(err)
	}
	if got := b64.EncodeToString(asKey.PublicKey().Bytes()); got != "BP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A8" {
		t.Fatalf("sender public key = %s", got)
	}
	body, err := encrypt(
		[]byte("When I grow up, I want to be a watermelon"),
		mustDecode(t, "BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4"),
		mustDecode(t, "BTBZMqHH6r4Tts7J_aSIgg"),
		asKey,
		mustDecode(t, "DGv6ra1nlYgDCS1FRnbzlw"),
	)
	if err != nil {
		t.Fatal(err)
	}
	header := mustDecode(t, "DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A8")
	ciphertext := mustDecode(t, "8pfeW0KbunFT06SuDKoJH9Ql87S1QUrdirN6GcG7sFz1y1sqLgVi1VhjVkHsUoEsbI_0LpXMuGvnzQ")
	if !bytes.Equal(body[:headerSize], header) {
		t.Errorf("header\n got %s\nwant %s", b64.EncodeToString(body[:headerSize]), b64.EncodeToString(header))
	}
	if !bytes.Equal(body[headerSize:], ciphertext) {
		t.Errorf("ciphertext\n got %s\nwant %s", b64.EncodeToString(body[headerSize:]), b64.EncodeToString(ciphertext))
	}
	if len(body) != 144 {
		t.Errorf("body is %d bytes, the RFC's 144", len(body))
	}
}

// device is a browser's side of a subscription.
type device struct {
	key  *ecdh.PrivateKey
	auth []byte
}

func newDevice(t *testing.T) device {
	t.Helper()
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	auth := make([]byte, 16)
	rand.Read(auth)
	return device{key, auth}
}

func (d device) subscription(endpoint, user, session string) Subscription {
	return Subscription{
		Endpoint: endpoint, UserID: user, Session: session,
		P256dh: b64.EncodeToString(d.key.PublicKey().Bytes()), Auth: b64.EncodeToString(d.auth),
	}
}

// open decrypts a message the way a browser does.
func (d device) open(t *testing.T, body []byte) []byte {
	t.Helper()
	salt, rs, n := body[:16], binary.BigEndian.Uint32(body[16:20]), int(body[20])
	asPublic, ct := body[21:21+n], body[21+n:]
	if rs != recordSize {
		t.Fatalf("record size %d", rs)
	}
	as, err := ecdh.P256().NewPublicKey(asPublic)
	if err != nil {
		t.Fatal(err)
	}
	shared, _ := d.key.ECDH(as)
	prkKey, _ := hkdf.Extract(sha256.New, shared, d.auth)
	ikm, _ := hkdf.Expand(sha256.New, prkKey, "WebPush: info\x00"+string(d.key.PublicKey().Bytes())+string(asPublic), 32)
	prk, _ := hkdf.Extract(sha256.New, ikm, salt)
	cek, _ := hkdf.Expand(sha256.New, prk, "Content-Encoding: aes128gcm\x00", 16)
	nonce, _ := hkdf.Expand(sha256.New, prk, "Content-Encoding: nonce\x00", 12)
	block, _ := aes.NewCipher(cek)
	gcm, _ := cipher.NewGCM(block)
	plain, err := gcm.Open(nil, nonce, ct, nil)
	if err != nil {
		t.Fatal("cannot decrypt:", err)
	}
	if plain[len(plain)-1] != 2 {
		t.Fatal("no last-record delimiter")
	}
	return plain[:len(plain)-1]
}

func TestSealedMessagesOpenOnTheDevice(t *testing.T) {
	d := newDevice(t)
	sub := d.subscription("https://fcm.googleapis.com/fcm/send/x", "u", "s")
	body, err := seal([]byte(`{"title":"hi"}`), &sub)
	if err != nil {
		t.Fatal(err)
	}
	if got := string(d.open(t, body)); got != `{"title":"hi"}` {
		t.Fatalf("opened %q", got)
	}
	if _, err := seal(bytes.Repeat([]byte("x"), MaxPlaintext+1), &sub); err == nil {
		t.Error("a message longer than one record was sealed")
	}
	if len(mustSeal(t, bytes.Repeat([]byte("x"), MaxPlaintext), &sub)) != recordSize {
		t.Error("the longest message does not fill the record exactly")
	}
}

func mustSeal(t *testing.T, plain []byte, sub *Subscription) []byte {
	t.Helper()
	body, err := seal(plain, sub)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

func TestVAPIDHeaderIsASignedJWT(t *testing.T) {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	v, err := newVAPID(key)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_700_000_000, 0)
	h, err := v.authorization("https://web.push.apple.com/abc?x=1", "mailto:admin@example.com", now)
	if err != nil {
		t.Fatal(err)
	}
	token, k, ok := strings.Cut(strings.TrimPrefix(h, "vapid t="), ", k=")
	if !ok || !strings.HasPrefix(h, "vapid t=") {
		t.Fatalf("header %q", h)
	}
	pub, _ := key.PublicKey.Bytes()
	if k != b64.EncodeToString(pub) {
		t.Error("k is not the public key")
	}
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		t.Fatalf("token %q", token)
	}
	var head map[string]string
	var claims struct {
		Aud string
		Exp int64
		Sub string
	}
	json.Unmarshal(mustDecode(t, parts[0]), &head)
	json.Unmarshal(mustDecode(t, parts[1]), &claims)
	if head["alg"] != "ES256" || head["typ"] != "JWT" {
		t.Errorf("header %v", head)
	}
	if claims.Aud != "https://web.push.apple.com" || claims.Sub != "mailto:admin@example.com" || claims.Exp != now.Add(12*time.Hour).Unix() {
		t.Errorf("claims %+v", claims)
	}
	sig := mustDecode(t, parts[2])
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	r, s := new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])
	if len(sig) != 64 || !ecdsa.Verify(&key.PublicKey, digest[:], r, s) {
		t.Error("signature does not verify")
	}
}

func TestOnlyPushServicesAreSentTo(t *testing.T) {
	for endpoint, ok := range map[string]bool{
		"https://fcm.googleapis.com/fcm/send/abc":                true,
		"https://updates.push.services.mozilla.com/wpush/v2/abc": true,
		"https://web.push.apple.com/QGx":                         true,
		"https://wns2-par02p.notify.windows.com/w/?token=abc":    true,
		"https://FCM.googleapis.com:443/fcm/send/abc":            true,
		"http://fcm.googleapis.com/fcm/send/abc":                 false,
		"https://fcm.googleapis.com:8443/x":                      false,
		"https://googleapis.com.evil.example/x":                  false,
		"https://evilgoogleapis.com/x":                           false,
		"https://127.0.0.1/x":                                    false,
		"https://user@fcm.googleapis.com/x":                      false,
		"https://localhost/x":                                    false,
		"not a url":                                              false,
	} {
		if got := allowedEndpoint(endpoint) == nil; got != ok {
			t.Errorf("%s: allowed %v, want %v", endpoint, got, ok)
		}
	}
}

// --- what is said ---------------------------------------------------------------

func change(id, name string, isNew, nsfw bool, files int) library.Change {
	c := library.Change{Album: &library.Album{ID: id, Name: name, NSFW: nsfw}, New: isNew}
	for i := range files {
		c.Media = append(c.Media, &library.Media{ID: id + "-" + string(rune('a'+i))})
	}
	return c
}

func TestComposeSaysWhatIsNewInTheDevicesLanguage(t *testing.T) {
	cats := change("a1", "Cats", true, false, 3)
	dogs := change("a2", "Dogs", false, false, 1)
	secret := change("n1", "Secret stuff", false, true, 4)
	more := []library.Change{change("b1", "One", false, false, 1), change("b2", "Two", false, false, 5), change("b3", "Three", true, false, 2), change("b4", "Four", false, false, 1)}
	cases := []struct {
		name    string
		changes []library.Change
		lang    string
		nsfw    bool
		want    Message
	}{
		{"new album", []library.Change{cats}, "en", false, Message{"New album: Cats", "3 files", "/album/a1"}},
		{"new files", []library.Change{dogs}, "en", false, Message{"Dogs", "1 new file", "/album/a2"}},
		{"chinese", []library.Change{cats}, "zh", false, Message{"新相簿：Cats", "3 個檔案", "/album/a1"}},
		{"two albums", []library.Change{dogs, cats}, "en", false, Message{"4 new files in 2 albums", "Cats and Dogs", "/albums?sort=recent"}},
		{"many albums, busiest first", more, "en", false, Message{"9 new files in 4 albums", "Two, Three, One and 1 more", "/albums?sort=recent"}},
		{"many albums in chinese", more, "zh", false, Message{"4 本相簿新增了 9 個檔案", "Two、Three、One 等 4 本", "/albums?sort=recent"}},
		{"nsfw not wanted", []library.Change{dogs, secret}, "en", false, Message{"Dogs", "1 new file", "/album/a2"}},
		{"nsfw counted, never named", []library.Change{dogs, secret}, "en", true, Message{"Dogs", "1 new file, plus 4 NSFW files", "/album/a2"}},
		{"only nsfw", []library.Change{secret}, "zh", true, Message{"4 個新的 NSFW 檔案", "在 1 本相簿中", "/album/n1"}},
		{"only nsfw, several", []library.Change{secret, change("n2", "x", true, true, 1)}, "en", true, Message{"5 new NSFW files", "In 2 albums", "/albums?room=nsfw&sort=recent"}},
	}
	for _, c := range cases {
		got, ok := compose(c.changes, c.lang, c.nsfw)
		if !ok || got != c.want {
			t.Errorf("%s:\n got %+v (%v)\nwant %+v", c.name, got, ok, c.want)
		}
		if strings.Contains(got.Title+got.Body, "Secret") {
			t.Errorf("%s: names an NSFW album", c.name)
		}
	}
	for _, quiet := range [][]library.Change{{secret}, {change("e", "Empty", true, false, 0)}, nil} {
		if m, ok := compose(quiet, "en", false); ok {
			t.Errorf("%v: said %+v", quiet, m)
		}
	}
	long := change("l", strings.Repeat("長", 60), false, false, 1)
	if m, _ := compose([]library.Change{long}, "zh", false); len([]rune(m.Title)) != 40 {
		t.Errorf("long name not shortened: %q", m.Title)
	}
}

// --- the service ------------------------------------------------------------------

type accounts map[string]account.User // by session key

func (a accounts) SessionUser(key string) (account.User, bool) {
	u, ok := a[key]
	return u, ok
}

// pushServer stands in for a push service. It records what each device got.
type pushServer struct {
	*httptest.Server
	mu      sync.Mutex
	got     map[string][][]byte // path -> bodies
	headers http.Header
	status  map[string][]int // path -> statuses to answer with, in turn
}

func newPushServer(t *testing.T) *pushServer {
	p := &pushServer{got: map[string][][]byte{}, status: map[string][]int{}}
	p.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		p.mu.Lock()
		defer p.mu.Unlock()
		p.headers = r.Header.Clone()
		code := http.StatusCreated
		if list := p.status[r.URL.Path]; len(list) > 0 {
			code, p.status[r.URL.Path] = list[0], list[1:]
		}
		if code < 300 {
			p.got[r.URL.Path] = append(p.got[r.URL.Path], body)
		}
		w.WriteHeader(code)
	}))
	t.Cleanup(p.Close)
	return p
}

func tempDir(t *testing.T) string {
	t.Helper()
	dir, err := os.MkdirTemp("", "push-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	return dir
}

func testService(t *testing.T, acc Accounts) *Service {
	t.Helper()
	s := Open(filepath.Join(tempDir(t), "push.json"), acc, "mailto:admin@example.com")
	if s.off != nil {
		t.Fatal(s.off)
	}
	s.allowed = func(string) error { return nil }
	s.wait = 0
	return s
}

func TestAnnounceSendsEachDeviceWhatItMayHear(t *testing.T) {
	ps := newPushServer(t)
	acc := accounts{
		"s-ann": {ID: "ann", NSFW: true, ShowNSFW: true},
		"s-bob": {ID: "bob", NSFW: true, ShowNSFW: false}, // allowed, but has it off
	}
	s := testService(t, acc)
	ann, annNoNSFW, bob, gone, expired := newDevice(t), newDevice(t), newDevice(t), newDevice(t), newDevice(t)
	subs := []Subscription{
		ann.subscription(ps.URL+"/ann", "ann", "s-ann"),
		annNoNSFW.subscription(ps.URL+"/ann2", "ann", "s-ann"),
		bob.subscription(ps.URL+"/bob", "bob", "s-bob"),
		gone.subscription(ps.URL+"/gone", "cid", "s-signed-out"),
		expired.subscription(ps.URL+"/expired", "bob", "s-bob"),
	}
	subs[0].NSFW, subs[2].NSFW, subs[2].Lang = true, true, "zh"
	for _, sub := range subs {
		if err := s.Subscribe(sub); err != nil {
			t.Fatal(err)
		}
	}
	ps.status["/expired"] = []int{http.StatusGone}

	s.announce(context.Background(), []library.Change{change("a", "Cats", false, false, 2), change("n", "Secret", false, true, 3)})

	read := func(d device, path string) Message {
		t.Helper()
		if len(ps.got[path]) != 1 {
			t.Fatalf("%s got %d messages", path, len(ps.got[path]))
		}
		var m Message
		if err := json.Unmarshal(d.open(t, ps.got[path][0]), &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	if m := read(ann, "/ann"); m.Body != "2 new files, plus 3 NSFW files" {
		t.Errorf("ann: %+v", m)
	}
	if m := read(annNoNSFW, "/ann2"); m.Body != "2 new files" {
		t.Errorf("ann's other device, without NSFW: %+v", m)
	}
	if m := read(bob, "/bob"); m.Body != "新增 2 個檔案" {
		t.Errorf("bob, who has NSFW off: %+v", m)
	}
	if len(ps.got["/gone"]) != 0 {
		t.Error("sent to a device whose session has ended")
	}
	if st := s.Status(); st.Devices != 3 || st.Sent != 3 || st.Removed != 2 || st.Failed != 0 {
		t.Errorf("status %+v", st)
	}
	h := ps.headers
	if h.Get("Content-Encoding") != "aes128gcm" || h.Get("TTL") != "86400" || !strings.HasPrefix(h.Get("Authorization"), "vapid t=") {
		t.Errorf("headers %v", h)
	}
}

func TestAPushServiceThatFailsIsTriedOnceMore(t *testing.T) {
	ps := newPushServer(t)
	s := testService(t, accounts{"s": {ID: "u"}})
	d := newDevice(t)
	s.Subscribe(d.subscription(ps.URL+"/d", "u", "s"))
	s.Subscribe(newDevice(t).subscription(ps.URL+"/bad", "u", "s"))
	ps.status["/d"] = []int{http.StatusServiceUnavailable}
	ps.status["/bad"] = []int{http.StatusBadRequest}

	s.announce(context.Background(), []library.Change{change("a", "Cats", false, false, 1)})
	if len(ps.got["/d"]) != 1 {
		t.Error("not tried again after a 503")
	}
	if st := s.Status(); st.Sent != 1 || st.Failed != 1 || st.Devices != 2 || !strings.Contains(st.LastErr, "400") {
		t.Errorf("status %+v", st)
	}
}

func TestSubscriptionsAreCheckedKeptAndCapped(t *testing.T) {
	path := filepath.Join(tempDir(t), "push.json")
	s := Open(path, accounts{}, "")
	d := newDevice(t)
	good := d.subscription("https://fcm.googleapis.com/fcm/send/1", "u", "s")

	bad := good
	bad.Endpoint = "https://192.168.1.1/x"
	if err := s.Subscribe(bad); err != ErrEndpoint {
		t.Errorf("private address: %v", err)
	}
	bad = good
	bad.Auth = "short"
	if err := s.Subscribe(bad); err != ErrKeys {
		t.Errorf("bad auth: %v", err)
	}
	bad = good
	bad.P256dh = b64.EncodeToString(make([]byte, 65))
	if err := s.Subscribe(bad); err != ErrKeys {
		t.Errorf("bad key: %v", err)
	}

	for i := range perAccount + 2 {
		sub := newDevice(t).subscription("https://fcm.googleapis.com/fcm/send/"+string(rune('a'+i)), "u", "s")
		s.now = func() time.Time { return time.Unix(int64(1000+i), 0) }
		if err := s.Subscribe(sub); err != nil {
			t.Fatal(err)
		}
	}
	if st := s.Status(); st.Devices != perAccount {
		t.Errorf("%d devices kept, want %d", st.Devices, perAccount)
	}
	if _, ok := s.Settings("u", "https://fcm.googleapis.com/fcm/send/a"); ok {
		t.Error("the oldest device was kept")
	}
	// The same device again, now someone else's: it moves.
	moved := newDevice(t).subscription("https://fcm.googleapis.com/fcm/send/c", "v", "s2")
	moved.NSFW = true
	s.Subscribe(moved)
	if _, ok := s.Settings("u", moved.Endpoint); ok {
		t.Error("the device still belongs to its old account")
	}

	again := Open(path, accounts{}, "")
	if again.PublicKey() != s.PublicKey() || again.PublicKey() == "" {
		t.Error("the key changed on reopening")
	}
	if got, ok := again.Settings("v", moved.Endpoint); !ok || !got.NSFW || got.Lang != "en" {
		t.Errorf("reopened: %+v %v", got, ok)
	}
	again.ForgetSession("s")
	if st := again.Status(); st.Devices != 1 {
		t.Errorf("%d devices after the session ended", st.Devices)
	}
	again.ForgetUser("v")
	if st := again.Status(); st.Devices != 0 {
		t.Errorf("%d devices after the account went", st.Devices)
	}
}

func TestAnUnreadableFileTurnsNotificationsOffAndIsKept(t *testing.T) {
	path := filepath.Join(tempDir(t), "push.json")
	os.WriteFile(path, []byte("{not json"), 0o600)
	s := Open(path, accounts{}, "")
	if s.PublicKey() != "" || s.Status().Enabled || s.Status().Error == "" {
		t.Errorf("status %+v", s.Status())
	}
	if err := s.Subscribe(newDevice(t).subscription("https://fcm.googleapis.com/x", "u", "s")); err != ErrOff {
		t.Errorf("subscribe: %v", err)
	}
	if raw, _ := os.ReadFile(path); string(raw) != "{not json" {
		t.Error("the file was overwritten")
	}
}

// --- after a sync -------------------------------------------------------------------

type fixed struct{ albums []library.Album }

func (f *fixed) Name() string { return "fixed" }
func (f *fixed) Load(context.Context, *library.Snapshot) ([]library.Album, error) {
	return f.albums, nil
}

func (f *fixed) Open(context.Context, library.Media, library.Variant, string) (*library.Stream, error) {
	return nil, library.ErrNotFound
}

func library2(t *testing.T, sizes ...int) *library.Snapshot {
	t.Helper()
	src := &fixed{}
	for i, n := range sizes {
		a := library.Album{ID: string(rune('A' + i)), Name: string(rune('A' + i))}
		for j := range n {
			a.Media = append(a.Media, library.Media{ID: a.ID + "-" + string(rune('0'+j%10)) + string(rune('a'+j/10)), AlbumID: a.ID, Kind: library.Image})
		}
		src.albums = append(src.albums, a)
	}
	store := library.NewStore(src, filepath.Join(tempDir(t), "library.json"), nil)
	if err := store.Sync(context.Background()); err != nil {
		t.Fatal(err)
	}
	return store.Snapshot()
}

func TestAfterSyncQueuesOnlyRealNews(t *testing.T) {
	s := testService(t, accounts{})
	empty, small, grown, huge := library2(t), library2(t, 10, 10), library2(t, 10, 12, 3), library2(t, 10, 12, 3, 100)
	queued := func() int {
		n := 0
		for {
			select {
			case <-s.news:
				n++
			default:
				return n
			}
		}
	}
	s.AfterSync(empty, small)
	if queued() != 0 {
		t.Error("news on the first sync")
	}
	s.AfterSync(small, small)
	if queued() != 0 {
		t.Error("news when nothing changed")
	}
	s.AfterSync(small, grown)
	if queued() != 1 {
		t.Error("no news of new files")
	}
	s.AfterSync(grown, huge)
	if queued() != 0 {
		t.Error("news when most of the library looks new")
	}
}
