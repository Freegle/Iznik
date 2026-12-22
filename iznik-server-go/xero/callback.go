package xero

import (
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"html"
	"time"

	"github.com/freegle/iznik-server-go/database"
	"github.com/gofiber/fiber/v2"
	"gorm.io/plugin/dbresolver"
)

// Where Xero sends the treasurer's browser after they approve Freegle's Xero app.
//
// The Laravel batch owns the Xero connection and holds the app's secret; the batch
// host is not reachable from the internet, so this page only catches the approval.
// xero:connect saves a random state as plain JSON in the config table and builds the
// link; this checks the state Xero hands back and saves the code next to it;
// xero:finish-connect, every minute, swaps the code for tokens. A code is useless
// without the app's secret, which never reaches this API.

// StateKey and CallbackKey are the config rows shared with App\Services\Xero\XeroOAuth.
const (
	StateKey    = "xero.oauth_state"
	CallbackKey = "xero.oauth_callback"
)

// StateTTL matches XeroOAuth::STATE_TTL_HOURS.
const StateTTL = 24 * time.Hour

type pendingState struct {
	State     string `json:"state"`
	CreatedAt int64  `json:"created_at"`
}

type callbackRow struct {
	State      string `json:"state"`
	Code       string `json:"code,omitempty"`
	Error      string `json:"error,omitempty"`
	ReceivedAt int64  `json:"received_at"`
}

// Callback receives Xero's redirect after the consent page.
//
// @Summary Xero approval landing page
// @Description Where Xero sends the browser of whoever approved Freegle's Xero app. Checks the state against the link xero:connect made and saves the code for xero:finish-connect. Answers an HTML page for a person, not JSON.
// @Tags xero
// @Produce html
// @Param state query string true "The state xero:connect put in the link"
// @Param code query string false "Xero's authorisation code"
// @Param error query string false "Set by Xero when the person declined"
// @Success 200 {string} string "HTML page"
// @Failure 400 {string} string "HTML page: the link is stale or was not ours"
// @Router /xero/callback [get]
func Callback(c *fiber.Ctx) error {
	c.Set("Cache-Control", "no-store")
	// The address holds the state and the code. Without this the browser sends it on as the
	// referrer of its next request here (the site icon), and request headers are logged.
	c.Set("Referrer-Policy", "no-referrer")

	state := c.Query("state")
	code := c.Query("code")
	xeroError := c.Query("error")

	db := database.DBConn

	// Both reads ask the write node: a link just made, or just used up, may not have reached
	// the read node yet.
	var stored string
	if err := db.Clauses(dbresolver.Write).Table("config").Select("value").Where("`key` = ?", StateKey).Scan(&stored).Error; err != nil {
		// Not "expired": the link is still good, and Xero's code lasts five minutes.
		return page(c, fiber.StatusInternalServerError, "Something went wrong",
			"We could not check this link. Please reload this page in a minute.")
	}

	var pending pendingState
	if stored == "" || json.Unmarshal([]byte(stored), &pending) != nil || pending.State == "" ||
		subtle.ConstantTimeCompare([]byte(pending.State), []byte(state)) != 1 ||
		time.Since(time.Unix(pending.CreatedAt, 0)) > StateTTL {
		return page(c, fiber.StatusBadRequest, "This link has expired",
			"It may have been used already, or be more than a day old. Please ask for a new link.")
	}

	// The link works once. Until the batch has used the first approval, a second one
	// (someone else holding the link, choosing their own organisation) is refused
	// rather than replacing it.
	var already int64
	if err := db.Clauses(dbresolver.Write).Table("config").Where("`key` = ?", CallbackKey).Count(&already).Error; err != nil {
		return page(c, fiber.StatusInternalServerError, "Something went wrong",
			"We could not check this link. Please reload this page in a minute.")
	}
	if already > 0 {
		return page(c, fiber.StatusBadRequest, "This link has expired",
			"It has been used already. Please ask for a new link.")
	}

	if code == "" && xeroError == "" {
		return page(c, fiber.StatusBadRequest, "Something went wrong",
			"Xero did not say whether you approved. Please ask for a new link.")
	}

	row, _ := json.Marshal(callbackRow{State: state, Code: code, Error: xeroError, ReceivedAt: time.Now().Unix()})
	if err := db.Table("config").Create(map[string]interface{}{"key": CallbackKey, "value": string(row)}).Error; err != nil {
		return page(c, fiber.StatusInternalServerError, "Something went wrong",
			"Your approval could not be saved. Please reload this page in a minute.")
	}

	if xeroError != "" {
		return page(c, fiber.StatusOK, "Freegle has not been connected",
			"Nothing has changed in Xero. If you meant to allow it, please ask for a new link.")
	}

	return page(c, fiber.StatusOK, "Thank you",
		"Freegle can now read the bank transactions and contacts in your Xero. It cannot change anything there. "+
			"You can close this page. To stop it at any time, go to Settings, then Connected apps, in Xero.")
}

func page(c *fiber.Ctx, status int, title string, body string) error {
	c.Set("Content-Type", "text/html; charset=utf-8")
	return c.Status(status).SendString(fmt.Sprintf(`<!DOCTYPE html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1">
<title>%s - Freegle</title>
<style>body{font-family:sans-serif;max-width:36em;margin:3em auto;padding:0 1em;line-height:1.5;color:#222}h1{color:#338808}</style>
</head><body><h1>%s</h1><p>%s</p></body></html>`, html.EscapeString(title), html.EscapeString(title), html.EscapeString(body)))
}
