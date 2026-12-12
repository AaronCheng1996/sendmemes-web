package push

// Encrypting one message for one device (RFC 8291, Message Encryption for Web
// Push) and proving to the push service who sends it (RFC 8292, VAPID). Both
// are short enough to write against the standard library, which spares the
// site a dependency for the one thing it would be used for.

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/asn1"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"net/url"
	"slices"
	"strings"
	"time"
)

const (
	// recordSize is the one record a message travels in. Push services take
	// at most 4096 bytes of body, so the message must fit in one.
	recordSize = 4096
	// headerSize is salt (16) + record size (4) + key length (1) + key (65).
	headerSize = 86
	// MaxPlaintext is the longest message that fits, after the header, the
	// padding delimiter and the GCM tag.
	MaxPlaintext = recordSize - headerSize - 1 - 16
)

var b64 = base64.RawURLEncoding

// decodeKey reads base64url, padded or not, as browsers and RFCs both write it.
func decodeKey(s string) ([]byte, error) {
	return b64.DecodeString(strings.TrimRight(s, "="))
}

// encrypt seals plaintext for the device whose public key is uaPublic and whose
// shared secret is authSecret, as a single aes128gcm record. asKey and salt
// must be fresh for every message; only the tests pass fixed ones.
func encrypt(plaintext, uaPublic, authSecret []byte, asKey *ecdh.PrivateKey, salt []byte) ([]byte, error) {
	if len(plaintext) > MaxPlaintext {
		return nil, fmt.Errorf("message too long: %d bytes", len(plaintext))
	}
	if len(salt) != 16 || len(authSecret) != 16 {
		return nil, errors.New("salt and auth secret must be 16 bytes")
	}
	ua, err := ecdh.P256().NewPublicKey(uaPublic)
	if err != nil {
		return nil, fmt.Errorf("device key: %w", err)
	}
	shared, err := asKey.ECDH(ua)
	if err != nil {
		return nil, err
	}
	asPublic := asKey.PublicKey().Bytes()

	// Section 3.3: mix the device's secret in, then derive the key and nonce.
	prkKey, err := hkdf.Extract(sha256.New, shared, authSecret)
	if err != nil {
		return nil, err
	}
	ikm, err := hkdf.Expand(sha256.New, prkKey, "WebPush: info\x00"+string(uaPublic)+string(asPublic), 32)
	if err != nil {
		return nil, err
	}
	prk, err := hkdf.Extract(sha256.New, ikm, salt)
	if err != nil {
		return nil, err
	}
	cek, err := hkdf.Expand(sha256.New, prk, "Content-Encoding: aes128gcm\x00", 16)
	if err != nil {
		return nil, err
	}
	nonce, err := hkdf.Expand(sha256.New, prk, "Content-Encoding: nonce\x00", 12)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}

	// RFC 8188 header: the key id is the sender's public key.
	out := make([]byte, 0, headerSize+len(plaintext)+1+gcm.Overhead())
	out = append(out, salt...)
	out = binary.BigEndian.AppendUint32(out, recordSize)
	out = append(out, byte(len(asPublic)))
	out = append(out, asPublic...)
	padded := append(slices.Clip(plaintext), 2) // 2 marks the last record
	return gcm.Seal(out, nonce, padded, nil), nil
}

// seal encrypts with a fresh key and salt.
func seal(plaintext []byte, sub *Subscription) ([]byte, error) {
	uaPublic, err := decodeKey(sub.P256dh)
	if err != nil {
		return nil, err
	}
	auth, err := decodeKey(sub.Auth)
	if err != nil {
		return nil, err
	}
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	salt := make([]byte, 16)
	rand.Read(salt)
	return encrypt(plaintext, uaPublic, auth, key, salt)
}

// vapid is the site's identity towards push services: a P-256 key whose public
// half every subscription was made with.
type vapid struct {
	key    *ecdsa.PrivateKey
	public string // base64url, uncompressed point
}

func newVAPID(key *ecdsa.PrivateKey) (*vapid, error) {
	pub, err := key.PublicKey.Bytes()
	if err != nil {
		return nil, err
	}
	return &vapid{key: key, public: b64.EncodeToString(pub)}, nil
}

// authorization is the Authorization header for a message to endpoint. subject
// is how the push service may reach whoever runs the site.
func (v *vapid) authorization(endpoint, subject string, now time.Time) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return "", err
	}
	claims, err := json.Marshal(struct {
		Aud string `json:"aud"`
		Exp int64  `json:"exp"`
		Sub string `json:"sub,omitempty"`
	}{u.Scheme + "://" + u.Host, now.Add(12 * time.Hour).Unix(), subject})
	if err != nil {
		return "", err
	}
	unsigned := b64.EncodeToString([]byte(`{"typ":"JWT","alg":"ES256"}`)) + "." + b64.EncodeToString(claims)
	digest := sha256.Sum256([]byte(unsigned))
	der, err := ecdsa.SignASN1(rand.Reader, v.key, digest[:])
	if err != nil {
		return "", err
	}
	// A JWT carries the signature as r and s side by side, not as ASN.1.
	var sig struct{ R, S *big.Int }
	if _, err := asn1.Unmarshal(der, &sig); err != nil {
		return "", err
	}
	raw := make([]byte, 64)
	sig.R.FillBytes(raw[:32])
	sig.S.FillBytes(raw[32:])
	return "vapid t=" + unsigned + "." + b64.EncodeToString(raw) + ", k=" + v.public, nil
}

// pushHosts are the push services of the browsers people use. A subscription
// names the URL the site will POST to, so anything else is refused: the site
// must not be made to send requests into its own network.
var pushHosts = []string{
	".googleapis.com",     // Chrome, Edge on Android, Samsung Internet, Opera
	".mozilla.com",        // Firefox
	".mozaws.net",         // Firefox, older endpoints
	".push.apple.com",     // Safari
	".notify.windows.com", // Edge on Windows
}

// allowedEndpoint checks that a subscription's endpoint belongs to a known push
// service.
func allowedEndpoint(endpoint string) error {
	u, err := url.Parse(endpoint)
	if err != nil || u.Scheme != "https" || u.User != nil || (u.Port() != "" && u.Port() != "443") {
		return ErrEndpoint
	}
	host := "." + strings.ToLower(u.Hostname())
	for _, h := range pushHosts {
		if strings.HasSuffix(host, h) {
			return nil
		}
	}
	return ErrEndpoint
}
