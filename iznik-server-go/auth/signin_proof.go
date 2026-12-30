package auth

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"strconv"
)

// SignInProof says that a browser has been signed in as this member. GET /session gives it to the
// member's own browser, which keeps it after they sign out and sends it back when another account
// signs in there (POST /session, action Related). It lets nobody sign in.
func SignInProof(userID uint64) string {
	secret := os.Getenv("JWT_SECRET")
	if secret == "" || userID == 0 {
		return ""
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("signedin:" + strconv.FormatUint(userID, 10)))
	return hex.EncodeToString(mac.Sum(nil))
}

// ValidSignInProof reports whether proof is the one this member's browser was given.
func ValidSignInProof(userID uint64, proof string) bool {
	want := SignInProof(userID)
	return want != "" && hmac.Equal([]byte(want), []byte(proof))
}
