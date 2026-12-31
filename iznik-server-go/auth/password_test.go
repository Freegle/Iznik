package auth

import (
	"strings"
	"testing"
)

// Made by PHP: password_hash("correct horse", PASSWORD_ARGON2ID, memory_cost 19456, time_cost 2, threads 1).
const phpArgon2id = "$argon2id$v=19$m=19456,t=2,p=1$Li9aekJVZ3NraFhick1jdQ$RJwf4g2y0lMfBvPOhZ3wnPy5eO/rfT3zdVtsM5GZjmI"

func TestArgon2idReadsWhatPHPWrites(t *testing.T) {
	if !verifyArgon2id("correct horse", phpArgon2id) {
		t.Fatal("a PHP argon2id hash must verify")
	}
	if verifyArgon2id("wrong horse", phpArgon2id) {
		t.Fatal("a wrong password must not verify")
	}
}

func TestArgon2idWritesTheStandardText(t *testing.T) {
	h := HashPasswordArgon2id("a password")
	if !strings.HasPrefix(h, "$argon2id$v=19$m=19456,t=2,p=1$") {
		t.Fatalf("unexpected format %q", h)
	}
	if !verifyArgon2id("a password", h) || verifyArgon2id("another", h) {
		t.Fatal("round trip failed")
	}
	if h == HashPasswordArgon2id("a password") {
		t.Fatal("each hash has its own salt")
	}
}

func TestArgon2idRefusesOutlandishParameters(t *testing.T) {
	if verifyArgon2id("x", "$argon2id$v=19$m=99999999,t=2,p=1$Li9aekJVZ3NraFhick1jdQ$RJwf4g2y0lMfBvPOhZ3wnPy5eO/rfT3zdVtsM5GZjmI") {
		t.Fatal("too much memory must be refused")
	}
}

func TestNewPasswordCredentialsFollowsTheSetting(t *testing.T) {
	t.Setenv("PASSWORD_HASH_FORMAT", "")
	t.Setenv("PASSWORD_SALT", "pepper")
	cred, salt := NewPasswordCredentials("pw")
	if salt != "pepper" || cred != HashPassword("pw", "pepper") {
		t.Fatalf("unset: want the SHA-1 format, got %q %q", cred, salt)
	}

	t.Setenv("PASSWORD_HASH_FORMAT", PasswordHashFormatArgon2id)
	cred, salt = NewPasswordCredentials("pw")
	if salt != "" || !verifyArgon2id("pw", cred) {
		t.Fatalf("argon2id: got %q %q", cred, salt)
	}
}
