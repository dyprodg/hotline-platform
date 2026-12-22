package telco

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strings"

	"golang.org/x/crypto/argon2"
)

// Argon2id parameters for account passwords: the OWASP minimum (19 MiB, two
// passes), the same as wallboard-api uses for its users file
// (internal/app/wallboard/password.go), so a hash made by one verifies in
// the other.
const (
	argonMemory  = 19 * 1024
	argonTime    = 2
	argonThreads = 1
	argonKeyLen  = 32
	argonSaltLen = 16
)

// Upper bounds for hashes read back from the journal, so a damaged entry
// cannot exhaust the pod's memory.
const (
	maxArgonMemory  = 64 * 1024
	maxArgonTime    = 10
	maxArgonThreads = 4
)

// MaxPasswordLength bounds what is hashed.
const MaxPasswordLength = 128

var passwordB64 = base64.RawStdEncoding

// HashPassword returns an Argon2id hash in the PHC string format:
//
//	$argon2id$v=19$m=19456,t=2,p=1$<salt>$<hash>
func HashPassword(password string) (string, error) {
	if password == "" {
		return "", errors.New("empty password")
	}
	salt := make([]byte, argonSaltLen)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key := argon2.IDKey([]byte(password), salt, argonTime, argonMemory, argonThreads, argonKeyLen)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version, argonMemory, argonTime, argonThreads, passwordB64.EncodeToString(salt), passwordB64.EncodeToString(key)), nil
}

// VerifyPassword reports whether password matches an Argon2id PHC hash. The
// comparison takes constant time; a hash that does not parse or whose
// parameters are out of bounds never matches.
func VerifyPassword(phc, password string) bool {
	parts := strings.Split(phc, "$")
	if len(parts) != 6 || parts[0] != "" || parts[1] != "argon2id" {
		return false
	}
	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return false
	}
	var memory, passes, threads uint32
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &memory, &passes, &threads); err != nil {
		return false
	}
	if memory < 8*1024 || memory > maxArgonMemory || passes < 1 || passes > maxArgonTime || threads < 1 || threads > maxArgonThreads {
		return false
	}
	salt, err := passwordB64.DecodeString(parts[4])
	if err != nil || len(salt) < 8 {
		return false
	}
	want, err := passwordB64.DecodeString(parts[5])
	if err != nil || len(want) < 16 || len(want) > 64 {
		return false
	}
	got := argon2.IDKey([]byte(password), salt, passes, memory, uint8(threads), uint32(len(want))) // #nosec G115 -- both bounded above
	return subtle.ConstantTimeCompare(got, want) == 1
}

// PasswordTag is a short fingerprint of a password hash. A session carries
// it, so a changed password ends every session of the account. It is the
// same fingerprint wallboard-api takes of its users file.
func PasswordTag(phc string) string {
	if phc == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(phc))
	return base64.RawURLEncoding.EncodeToString(sum[:9])
}
