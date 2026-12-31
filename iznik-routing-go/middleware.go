package main

import (
	"database/sql"
	"errors"
	"log"
	"os"
	"strconv"

	"github.com/gofiber/fiber/v2"
	"github.com/golang-jwt/jwt/v4"
)

// Role values as stored in users.systemrole and memberships.role, and the
// memberships.collection of a current member.
const (
	systemRoleModerator = "Moderator"
	systemRoleSupport   = "Support"
	systemRoleAdmin     = "Admin"
	membershipModerator = "Moderator"
	membershipOwner     = "Owner"
	collectionApproved  = "Approved"
)

type accessResult int

const (
	accessNoSession accessResult = iota
	accessNotModerator
	accessModerator
)

var errNoAccessDB = errors.New("no database connection")

// spatialAccess decides who may use the external listener: someone with a live
// session on an account that is not deleted, who is a moderator either by
// system role or by an approved membership moderating or owning a community. A variable so tests can replace it.
var spatialAccess = func(sessionID, userID uint64) (accessResult, error) {
	db := ensureGroupsDB()
	if db == nil {
		return accessNoSession, errNoAccessDB
	}
	var moderator bool
	err := db.QueryRow(
		"SELECT users.systemrole IN (?, ?, ?) OR EXISTS ("+
			"SELECT 1 FROM memberships WHERE memberships.userid = users.id AND memberships.role IN (?, ?) AND memberships.collection = ?) "+
			"FROM sessions INNER JOIN users ON users.id = sessions.userid "+
			"WHERE sessions.id = ? AND users.id = ? AND users.deleted IS NULL LIMIT 1",
		systemRoleModerator, systemRoleSupport, systemRoleAdmin,
		membershipModerator, membershipOwner, collectionApproved,
		sessionID, userID,
	).Scan(&moderator)
	if err == sql.ErrNoRows {
		return accessNoSession, nil
	}
	if err != nil {
		return accessNoSession, err
	}
	if !moderator {
		return accessNotModerator, nil
	}
	return accessModerator, nil
}

// externalRoutes are the /v1 routes the external listener serves: the ones the
// ModTools map pages call. Everything else is for the API and batch, which use
// the internal listener.
var externalRoutes = map[string]bool{
	"/v1/catchment":        true,
	"/v1/fairness":         true,
	"/v1/group-extent":     true,
	"/v1/groups/list":      true,
	"/v1/groups/nearby":    true,
	"/v1/nearby-freeglers": true,
	"/v1/reachable-groups": true,
	"/v1/ripple-schedule":  true,
}

// externalRoutesOnly answers 404 for any /v1 route the external listener does
// not serve.
func externalRoutesOnly() fiber.Handler {
	return func(c *fiber.Ctx) error {
		if !externalRoutes[c.Path()] {
			return fiber.ErrNotFound
		}
		return c.Next()
	}
}

// jwtAuthMiddleware validates the JWT from ?jwt= or Authorization header,
// then checks that the session exists and belongs to a moderator. Returns 401
// without a valid session, 403 for someone who is not a moderator, and 503
// when the database cannot be asked.
func jwtAuthMiddleware() fiber.Handler {
	return func(c *fiber.Ctx) error {
		tokenString := c.Query("jwt")
		if tokenString == "" {
			tokenString = c.Get("Authorization")
		}
		if tokenString == "" {
			return fiber.NewError(fiber.StatusUnauthorized, "authentication required")
		}
		// Strip surrounding quotes if present.
		if len(tokenString) > 1 && tokenString[0] == '"' {
			tokenString = tokenString[1:]
		}
		if len(tokenString) > 0 && tokenString[len(tokenString)-1] == '"' {
			tokenString = tokenString[:len(tokenString)-1]
		}

		secret := os.Getenv("JWT_SECRET")
		if secret == "" {
			secret = "secret"
		}
		token, err := jwt.Parse(tokenString, func(t *jwt.Token) (interface{}, error) {
			if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
				return nil, errors.New("unexpected signing method")
			}
			return []byte(secret), nil
		})
		if err != nil || !token.Valid {
			return fiber.NewError(fiber.StatusUnauthorized, "invalid token")
		}

		claims, ok := token.Claims.(jwt.MapClaims)
		if !ok {
			return fiber.NewError(fiber.StatusUnauthorized, "invalid claims")
		}

		idStr, _ := claims["id"].(string)
		sessionIDStr, _ := claims["sessionid"].(string)
		userID, _ := strconv.ParseUint(idStr, 10, 64)
		sessionID, _ := strconv.ParseUint(sessionIDStr, 10, 64)
		if userID == 0 || sessionID == 0 {
			return fiber.NewError(fiber.StatusUnauthorized, "invalid claims")
		}

		allowed, err := spatialAccess(sessionID, userID)
		if err != nil {
			log.Printf("spatial access check failed: %v", err)
			return fiber.NewError(fiber.StatusServiceUnavailable, "cannot check access")
		}
		switch allowed {
		case accessNoSession:
			return fiber.NewError(fiber.StatusUnauthorized, "session not found")
		case accessNotModerator:
			return fiber.NewError(fiber.StatusForbidden, "moderators only")
		}

		c.Locals("userID", userID)
		return c.Next()
	}
}
