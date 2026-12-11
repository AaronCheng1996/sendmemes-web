package account

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

// argon2id settings for new passwords. Each hash records its own, so raising
// these does not lock anyone out.
const (
	hashTime   = 2
	hashMemory = 19 << 10 // KiB
)

// hashing limits how many passwords are worked on at once: each takes
// hashMemory, and the sign-in page is open to the world.
var hashing = make(chan struct{}, 2)

func hashPassword(password string) string {
	salt := make([]byte, 16)
	rand.Read(salt)
	return fmt.Sprintf("argon2id$%d$%d$%s$%s", hashTime, hashMemory,
		base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(derive(password, salt, hashTime, hashMemory)))
}

func checkPassword(hash, password string) bool {
	var time, memory uint32
	parts := strings.Split(hash, "$")
	if len(parts) != 5 || parts[0] != "argon2id" {
		return false
	}
	if _, err := fmt.Sscan(parts[1]+" "+parts[2], &time, &memory); err != nil || time == 0 {
		return false
	}
	salt, err1 := base64.RawStdEncoding.DecodeString(parts[3])
	want, err2 := base64.RawStdEncoding.DecodeString(parts[4])
	if err1 != nil || err2 != nil || len(want) == 0 {
		return false
	}
	return subtle.ConstantTimeCompare(derive(password, salt, time, memory), want) == 1
}

func derive(password string, salt []byte, time, memory uint32) []byte {
	hashing <- struct{}{}
	defer func() { <-hashing }()
	return argon2.IDKey([]byte(password), salt, time, memory, 1, 32)
}

// decoy is checked when there is no such account, so that the answer takes as
// long either way and does not give away which names exist.
var decoy = hashPassword("decoy")

func validPassword(p string) bool {
	return utf8.RuneCountInString(p) >= 8 && len(p) <= 256
}

// validName allows what people call themselves, without the invisible
// characters and spaces that would let two names look alike.
func validName(name string) bool {
	if n := utf8.RuneCountInString(name); n < 1 || n > 24 {
		return false
	}
	for _, r := range name {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune("_-.", r) {
			return false
		}
	}
	return true
}
