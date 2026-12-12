package httpapi

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"testing"
)

func subscription(t *testing.T, endpoint string) string {
	t.Helper()
	key, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	b64 := base64.RawURLEncoding.EncodeToString
	return fmt.Sprintf(`{"endpoint":%q,"keys":{"p256dh":%q,"auth":%q},"nsfw":true,"lang":"zh"}`,
		endpoint, b64(key.PublicKey().Bytes()), b64(make([]byte, 16)))
}

func devices(t *testing.T, s *testSite) int {
	t.Helper()
	var st struct{ Push struct{ Devices int } }
	json.Unmarshal(do(s.as("admin"), "GET", "/api/admin/status", "").Body.Bytes(), &st)
	return st.Push.Devices
}

func TestDevicesBelongToTheSessionTheySubscribedWith(t *testing.T) {
	s := site(t)
	var key struct{ Key string }
	json.Unmarshal(do(s.as("friend"), "GET", "/api/push", "").Body.Bytes(), &key)
	if len(key.Key) != 87 {
		t.Fatalf("public key %q", key.Key)
	}
	if w := do(s.as("friend"), "POST", "/api/push", subscription(t, "https://10.0.0.1/hook")); w.Code != 400 {
		t.Errorf("an address that is not a push service: %d", w.Code)
	}
	if w := do(s.as("friend"), "POST", "/api/push", `{"endpoint":"https://fcm.googleapis.com/fcm/send/x","keys":{"p256dh":"AAAA","auth":"AAAA"}}`); w.Code != 400 {
		t.Errorf("keys that are not keys: %d", w.Code)
	}
	endpoint := "https://fcm.googleapis.com/fcm/send/friend"
	if w := do(s.as("friend"), "POST", "/api/push", subscription(t, endpoint)); w.Code != 204 {
		t.Fatalf("subscribe: %d %s", w.Code, w.Body)
	}
	do(s.as("bold"), "POST", "/api/push", subscription(t, "https://fcm.googleapis.com/fcm/send/bold"))
	if n := devices(t, s); n != 2 {
		t.Fatalf("%d devices", n)
	}
	// Someone else's device cannot be removed or tested.
	body := fmt.Sprintf(`{"endpoint":%q}`, endpoint)
	if w := do(s.as("bold"), "POST", "/api/push/test", body); w.Code != 404 {
		t.Errorf("testing someone else's device: %d", w.Code)
	}
	do(s.as("bold"), "DELETE", "/api/push", body)
	if n := devices(t, s); n != 2 {
		t.Error("someone else's device was removed")
	}
	do(s.as("friend"), "POST", "/api/logout", "")
	if n := devices(t, s); n != 1 {
		t.Errorf("%d devices after signing out, want 1", n)
	}
	do(s.as("bold"), "DELETE", "/api/push", `{"endpoint":"https://fcm.googleapis.com/fcm/send/bold"}`)
	if n := devices(t, s); n != 0 {
		t.Errorf("%d devices after unsubscribing", n)
	}
}
