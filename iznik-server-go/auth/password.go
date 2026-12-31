package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"os"
	"strings"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/utils"
	"golang.org/x/crypto/argon2"
)

// Passwords are stored in users_logins.credentials in one of two formats:
//
//   - the old one, a SHA-1 of the password and a salt, in hex, with the salt in its own column;
//   - argon2id, in the standard text form "$argon2id$v=19$m=19456,t=2,p=1$<salt>$<hash>", which
//     PHP's password_verify reads too.
//
// Both are always accepted. New passwords, and old ones upgraded at a successful login, are written
// as argon2id only when PASSWORD_HASH_FORMAT=argon2id. Unset, everything is written as before, so
// the API can be rolled back to a version that reads SHA-1 only.
const (
	PasswordHashFormatArgon2id = "argon2id"

	argon2Prefix  = "$argon2id$"
	argon2Memory  = 19456 // KiB
	argon2Time    = 2
	argon2Threads = 1
	argon2KeyLen  = 32
	argon2SaltLen = 16

	// maxPasswordHashes is how many argon2id hashes run at once. Each takes about 19 MB of memory
	// and some tens of milliseconds, so a burst of logins waits its turn instead of using it all.
	maxPasswordHashes = 4
)

var passwordHashSlots = make(chan struct{}, maxPasswordHashes)

func writeArgon2id() bool {
	return os.Getenv("PASSWORD_HASH_FORMAT") == PasswordHashFormatArgon2id
}

func argon2Key(password string, salt []byte, time uint32, memory uint32, threads uint8, keyLen uint32) []byte {
	passwordHashSlots <- struct{}{}
	defer func() { <-passwordHashSlots }()
	return argon2.IDKey([]byte(password), salt, time, memory, threads, keyLen)
}

// HashPasswordArgon2id returns the standard argon2id text for password, with a new random salt.
func HashPasswordArgon2id(password string) string {
	salt := make([]byte, argon2SaltLen)
	if _, err := rand.Read(salt); err != nil {
		panic(err)
	}
	key := argon2Key(password, salt, argon2Time, argon2Memory, argon2Threads, argon2KeyLen)
	return fmt.Sprintf("%sv=%d$m=%d,t=%d,p=%d$%s$%s", argon2Prefix, argon2.Version, argon2Memory, argon2Time, argon2Threads,
		base64.RawStdEncoding.EncodeToString(salt), base64.RawStdEncoding.EncodeToString(key))
}

// verifyArgon2id checks password against the standard argon2id text, using the parameters it holds.
func verifyArgon2id(password string, encoded string) bool {
	parts := strings.Split(encoded, "$")
	// "", "argon2id", "v=19", "m=...,t=...,p=...", salt, hash
	if len(parts) != 6 || parts[1] != "argon2id" {
		return false
	}
	var version int
	if _, err := fmt.Sscanf(parts[2], "v=%d", &version); err != nil || version != argon2.Version {
		return false
	}
	var memory, time uint32
	var threads uint8
	if _, err := fmt.Sscanf(parts[3], "m=%d,t=%d,p=%d", &memory, &time, &threads); err != nil {
		return false
	}
	// Bounds, so that a stored row cannot make one check take the server's memory.
	if memory == 0 || memory > 256*1024 || time == 0 || time > 10 || threads == 0 {
		return false
	}
	salt, err := base64.RawStdEncoding.DecodeString(parts[4])
	if err != nil {
		return false
	}
	want, err := base64.RawStdEncoding.DecodeString(parts[5])
	if err != nil || len(want) == 0 || len(want) > 128 {
		return false
	}
	got := argon2Key(password, salt, time, memory, threads, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1
}

// NewPasswordCredentials returns what to store in users_logins.credentials and .salt for a new
// password, in the format PASSWORD_HASH_FORMAT asks for.
func NewPasswordCredentials(password string) (credentials string, salt string) {
	if writeArgon2id() {
		return HashPasswordArgon2id(password), ""
	}
	salt = GetPasswordSalt()
	return HashPassword(password, salt), salt
}

// VerifyPassword checks a plaintext password against a user's stored Native login.
// We filter by userid only (not uid) because some legacy Native logins have NULL uid.
// A SHA-1 row that matches is rewritten as argon2id when PASSWORD_HASH_FORMAT asks for that.
func VerifyPassword(userID uint64, password string) bool {
	db := database.DBConn

	var logins []struct {
		ID          uint64
		Credentials string
		Salt        string
	}
	db.Table("users_logins").Select("id, credentials, COALESCE(salt, '') AS salt").Where("userid = ? AND type = ?", userID, utils.LOGIN_TYPE_NATIVE).Order("lastaccess DESC").Scan(&logins)

	for _, login := range logins {
		if login.Credentials == "" {
			continue
		}
		if strings.HasPrefix(login.Credentials, argon2Prefix) {
			if verifyArgon2id(password, login.Credentials) {
				return true
			}
			continue
		}
		salt := login.Salt
		if salt == "" {
			salt = GetPasswordSalt()
		}
		hashed := HashPassword(password, salt)
		if strings.EqualFold(hashed, login.Credentials) {
			if writeArgon2id() {
				// Only the row that was checked, and only if it has not changed since.
				db.Table("users_logins").Where("id = ? AND credentials = ?", login.ID, login.Credentials).
					Updates(map[string]interface{}{"credentials": HashPasswordArgon2id(password), "salt": ""})
			}
			return true
		}
	}
	return false
}
