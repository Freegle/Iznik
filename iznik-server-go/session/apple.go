package session

import (
	"fmt"
	"io"
	stdlog "log"
	"net/http"
	"os"
	"time"

	"github.com/freegle/iznik-server-go/auth"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/gofiber/fiber/v2"
	"github.com/golang-jwt/jwt/v4"
)

// getAppleJWKSURL returns Apple's public key endpoint.
// Overridable via env var for testing.
func getAppleJWKSURL() string {
	if u := os.Getenv("APPLE_JWKS_URL"); u != "" {
		return u
	}
	return "https://appleid.apple.com/auth/keys"
}

// handleAppleLogin verifies an Apple identity token (signed JWT) and logs the user in.
//
// Apple Sign In with Apple returns a JWT (identityToken) signed with Apple's RSA private key.
// We verify the signature using Apple's public JWKS, then extract sub (Apple user ID) and email.
// No secret is required — verification uses Apple's public keys only.
//
// The token has to be one Apple issued to our own apps, and everything that says who is signing in
// comes from the token. The name is only used to fill in a new account.
func handleAppleLogin(c *fiber.Ctx, identityToken, email, firstName, lastName string) error {
	if identityToken == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"ret":    2,
			"status": "Missing Apple identity token",
		})
	}

	// Fetch Apple's JWKS.
	client := &http.Client{Timeout: 5 * time.Second}
	resp, err := client.Get(getAppleJWKSURL())
	if err != nil {
		stdlog.Printf("Apple JWKS fetch failed: %v", err)
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"ret":    2,
			"status": "Failed to fetch Apple public keys",
		})
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"ret":    2,
			"status": "Failed to read Apple JWKS",
		})
	}

	keys, err := parseJWKS(body)
	if err != nil {
		stdlog.Printf("Apple JWKS parse failed: %v", err)
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"ret":    2,
			"status": "Failed to parse Apple public keys",
		})
	}

	// Verify the identity token JWT.
	token, err := jwt.Parse(identityToken, func(token *jwt.Token) (interface{}, error) {
		if _, ok := token.Method.(*jwt.SigningMethodRSA); !ok {
			return nil, fmt.Errorf("unexpected signing method: %v", token.Header["alg"])
		}

		kid, ok := token.Header["kid"].(string)
		if !ok {
			return nil, fmt.Errorf("missing kid in JWT header")
		}

		key, exists := keys[kid]
		if !exists {
			return nil, fmt.Errorf("unknown kid: %s", kid)
		}

		return key, nil
	})

	if err != nil {
		stdlog.Printf("Apple identity token verification failed: %v", err)
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"ret":    2,
			"status": "Invalid Apple identity token",
		})
	}

	claims, ok := token.Claims.(jwt.MapClaims)
	if !ok || !token.Valid {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"ret":    2,
			"status": "Invalid Apple identity token claims",
		})
	}

	// The token must have been issued to our app (bundle id or services id), not to another app
	// whose operator could replay a member's token here.
	if !audienceAllowed(claims, ourAppIDs("APPLE_CLIENT_IDS", OurAppleClientIDs)) {
		stdlog.Printf("Apple identity token is for another app: %v", claims["aud"])
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"ret":    2,
			"status": "Apple identity token was not issued to this app",
		})
	}

	// Who is signing in: the stable Apple user id in the signed token. Apple always sends it. The
	// user id beside the token in the request is not signed, so it is not used.
	sub, _ := claims["sub"].(string)
	if sub == "" {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{
			"ret":    2,
			"status": "Apple identity token missing subject",
		})
	}

	// SECURITY: trust ONLY the email inside the verified Apple identity token. Never fall back
	// to the client-supplied email. Apple omits the email claim after the first sign-in (and when
	// the email scope is not requested), so an attacker holding any validly-signed Apple token
	// with no email claim could otherwise put a victim's address in the request body and be
	// matched into — and logged in as — that existing account. Returning Apple users are matched
	// by the verified `sub` via users_logins, so dropping the client email does not break them.
	tokenEmail, _ := claims["email"].(string)
	email = tokenEmail
	if emailUnverified(claims["email_verified"]) {
		email = ""
	}

	fullName := firstName + " " + lastName
	if firstName == "" {
		fullName = lastName
	}
	if lastName == "" {
		fullName = firstName
	}

	userID, err := socialMatchOrCreate(
		utils.LOGIN_TYPE_APPLE,
		sub,
		email,
		firstName,
		lastName,
		fullName,
	)
	if err != nil {
		stdlog.Printf("Apple login socialMatchOrCreate failed: %v", err)
		return c.Status(fiber.StatusForbidden).JSON(fiber.Map{
			"ret":    3,
			"status": fmt.Sprintf("Login failed: %v", err),
		})
	}

	// Apple does not provide profile pictures — no saveProfileImage call needed.

	// Proving the address ends any session made by posting without signing in.
	auth.EndUnprovenSessions(userID)

	persistent, jwtString, err := auth.CreateSessionAndJWT(c, userID, auth.SocialLoginMethod("Apple", sub))
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to create session")
	}

	return c.JSON(fiber.Map{
		"ret":        0,
		"status":     "Success",
		"persistent": persistent,
		"jwt":        jwtString,
	})
}
