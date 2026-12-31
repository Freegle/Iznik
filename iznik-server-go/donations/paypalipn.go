package donations

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/freegle/iznik-server-go/database"
	"github.com/getsentry/sentry-go"
	"github.com/gofiber/fiber/v2"
)

// PayPalIPN handles PayPal Instant Payment Notification callbacks.
// This is the Go equivalent of the legacy V1 PHP donate-IPN handler.
//
// PayPal sends a POST with form-encoded data when a donation is received.
// Each notification is sent back to PayPal to confirm it came from them before anything is stored.
// We record the donation and handle gift aid notifications.
//
// @Summary Handle PayPal IPN
// @Tags donations
// @Accept application/x-www-form-urlencoded
// @Produce json
// @Router /donateipn [post]
func PayPalIPN(c *fiber.Ctx) error {
	mcGross := c.FormValue("mc_gross")
	payerEmail := c.FormValue("payer_email")
	firstName := c.FormValue("first_name")
	lastName := c.FormValue("last_name")
	txnID := c.FormValue("txn_id")
	txnType := c.FormValue("txn_type")
	paymentDate := c.FormValue("payment_date")
	custom := c.FormValue("custom")

	log.Printf("[PayPalIPN] Received IPN: txn_id=%s, txn_type=%s, mc_gross=%s, payer_email=%s, payment_status=%s, "+
		"payment_type=%s, pending_reason=%s, receiver_email=%s",
		txnID, txnType, mcGross, payerEmail, c.FormValue("payment_status"), c.FormValue("payment_type"),
		c.FormValue("pending_reason"), c.FormValue("receiver_email"))

	if mcGross == "" {
		log.Printf("[PayPalIPN] No mc_gross, ignoring")
		return c.SendStatus(fiber.StatusOK)
	}

	// Every payment has a transaction id. A notification with an amount and no id is about a
	// payment that was not made (subscr_failed), so it is not a donation. PayPal resends
	// anything that does not get a 200, for days.
	if strings.TrimSpace(txnID) == "" {
		log.Printf("[PayPalIPN] No txn_id for txn_type=%s, not a payment, ignoring", txnType)
		return c.SendStatus(fiber.StatusOK)
	}

	// Only a notification PayPal confirms is acted on. PayPal resends one that gets no 200 for
	// four days, so when PayPal cannot be reached we answer 500 and wait for the resend.
	if len(c.Body()) > maxPayPalIPN {
		log.Printf("[PayPalIPN] %d bytes is too big to be from PayPal, ignoring", len(c.Body()))
		return c.SendStatus(fiber.StatusBadRequest)
	}
	answer, err := verifyWithPayPal(c.Body())
	if err != nil {
		log.Printf("[PayPalIPN] Could not check txn_id=%s with PayPal: %v", txnID, err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Could not check with PayPal"})
	}
	if answer != "VERIFIED" {
		log.Printf("[PayPalIPN] PayPal answered %.20q", answer)
		payPalNotRecorded("PayPal IPN not confirmed by PayPal, not recorded", txnID)
		return c.SendStatus(fiber.StatusOK)
	}

	// With our PayPal address configured, a payment to any other account is not ours.
	if receiver := strings.TrimSpace(os.Getenv("PAYPAL_RECEIVER_EMAIL")); receiver != "" &&
		!strings.EqualFold(strings.TrimSpace(c.FormValue("receiver_email")), receiver) &&
		!strings.EqualFold(strings.TrimSpace(c.FormValue("business")), receiver) {
		payPalNotRecorded("PayPal IPN for a payment to another account, not recorded", txnID)
		return c.SendStatus(fiber.StatusOK)
	}

	// Refunds and reversals are stored as they always have been, as a negative amount under their
	// own transaction id.
	if status := c.FormValue("payment_status"); !payPalStatusRecorded(status, c.FormValue("payment_type")) {
		log.Printf("[PayPalIPN] txn_id=%s has payment_status=%s, not recording", txnID, status)
		return c.SendStatus(fiber.StatusOK)
	}

	gdb := database.DBConn

	// PayPal resends an IPN until it gets a 200. A transaction already recorded is
	// acknowledged, not inserted again: TransactionID is unique, so the insert would
	// fail and the 500 would keep PayPal retrying for days.
	var existing int64
	gdb.Table("users_donations").Where("TransactionID = ?", txnID).Count(&existing)
	if existing > 0 {
		log.Printf("[PayPalIPN] txn_id=%s already recorded, acknowledging", txnID)
		return c.SendStatus(fiber.StatusOK)
	}

	// Try to identify the user.
	var userID uint64
	displayName := firstName + " " + lastName

	// Check if this is a PayPal-through-Stripe payment. The custom field contains the
	// Stripe PaymentIntent ID in format: acct_xxx:pi_xxx:hash.
	if custom != "" {
		re := regexp.MustCompile(`pi_[A-Za-z0-9_]+`)
		if match := re.FindString(custom); match != "" {
			log.Printf("[PayPalIPN] Found Stripe PaymentIntent ID: %s", match)

			key := getStripeKey(false)
			if key != "" {
				pi, err := webhookPaymentIntent(key, match)
				if err == nil && pi != nil && pi.Metadata != nil {
					if uidStr, ok := pi.Metadata["uid"]; ok && uidStr != "" {
						var uid uint64
						gdb.Table("users").Select("id").Where("id = ?", uidStr).Scan(&uid)
						if uid > 0 {
							userID = uid
							log.Printf("[PayPalIPN] Matched user %d from Stripe metadata", userID)
						}
					}
				} else if err != nil {
					log.Printf("[PayPalIPN] Failed to retrieve Stripe PaymentIntent: %v", err)
				}
			}
		}
	}

	// Fallback: registered address (exact or canonical) or a prior donation from
	// the same Payer that's linked to a still-valid user. Mirrors V1 findByEmail
	// and recovers recurring donors whose Freegle email later changed while
	// PayPal keeps billing the original address.
	if userID == 0 && payerEmail != "" {
		userID = MatchUserByEmailOrPriorDonation(payerEmail)
		if userID > 0 {
			log.Printf("[PayPalIPN] Matched user %d for payer email %s (email/canon/prior donation)", userID, payerEmail)
		}
	}

	// Parse payment_date — PayPal uses format like "12:34:56 Jan 01, 2026 PST".
	var timestamp string
	if paymentDate != "" {
		parsed, err := parsePayPalDate(paymentDate)
		if err != nil {
			log.Printf("[PayPalIPN] Failed to parse payment_date '%s': %v, using now", paymentDate, err)
			timestamp = time.Now().Format("2006-01-02 15:04:05")
		} else {
			timestamp = parsed.Format("2006-01-02 15:04:05")
		}
	} else {
		timestamp = time.Now().Format("2006-01-02 15:04:05")
	}

	// Record the donation.
	var userIDPtr *uint64
	if userID > 0 {
		userIDPtr = &userID
	}

	result := gdb.Table("users_donations").Create(map[string]interface{}{
		"userid":           userIDPtr,
		"Payer":            payerEmail,
		"PayerDisplayName": displayName,
		"timestamp":        timestamp,
		"TransactionID":    txnID,
		"GrossAmount":      mcGross,
		"source":           SOURCE_DONATE_WITH_PAYPAL,
		"TransactionType":  txnType,
		"type":             TYPE_PAYPAL,
	})

	if result.Error != nil {
		log.Printf("[PayPalIPN] Failed to record donation: %v", result.Error)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to record donation"})
	}

	log.Printf("[PayPalIPN] Recorded donation txn_id=%s for user=%d amount=%s", txnID, userID, mcGross)

	// Handle gift aid notification.
	if userID > 0 {
		handleGiftAidNotification(userID)
	}

	// Thank-you requests are no longer sent per donation: the daily
	// mail:donations:thank-prep digest now coordinates all thanking (first
	// recurring / one-off >= threshold / external), so a per-donation email
	// here would just duplicate it. See DonationThankPrepService.

	return c.SendStatus(fiber.StatusOK)
}

// payPalNotRecorded reports a notification that is answered 200 but not stored, so that a genuine one can
// be added by hand. The message is the same for each, which keeps them in one Sentry issue.
func payPalNotRecorded(why, txnID string) {
	log.Printf("[PayPalIPN] ERROR %s: txn_id=%.60q", why, txnID)
	sentry.WithScope(func(scope *sentry.Scope) {
		scope.SetExtra("txn_id", fmt.Sprintf("%.60s", txnID))
		sentry.CaptureMessage(why)
	})
}

// payPalVerifyURL is where a notification is sent back to be confirmed. PAYPAL_IPN_VERIFY_URL
// changes it, for PayPal's sandbox or a test.
func payPalVerifyURL() string {
	if u := os.Getenv("PAYPAL_IPN_VERIFY_URL"); u != "" {
		return u
	}
	return "https://ipnpb.paypal.com/cgi-bin/webscr"
}

var payPalClient = &http.Client{Timeout: 30 * time.Second}

// maxPayPalIPN is far more than PayPal sends: a notification is a few kilobytes.
const maxPayPalIPN = 64 * 1024

// verifyWithPayPal sends the notification back to PayPal exactly as it arrived, after
// cmd=_notify-validate, and returns PayPal's answer: VERIFIED or INVALID. Re-encoding the
// form would change it, and PayPal would answer INVALID. An error means PayPal could not be asked.
func verifyWithPayPal(body []byte) (string, error) {
	payload := append([]byte("cmd=_notify-validate&"), body...)

	req, err := http.NewRequest(http.MethodPost, payPalVerifyURL(), bytes.NewReader(payload))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", "Freegle-IPN")

	var answer []byte
	if !withProviderCheck(func() {
		var resp *http.Response
		if resp, err = payPalClient.Do(req); err != nil {
			return
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			err = fmt.Errorf("PayPal answered %d", resp.StatusCode)
			return
		}
		answer, err = io.ReadAll(io.LimitReader(resp.Body, 64))
	}) {
		err = errors.New("too many notifications are being checked")
	}

	return strings.TrimSpace(string(answer)), err
}

// payPalStatusRecorded says whether a notification with this payment_status is stored. Completed
// payments and refunds or reversals are; a notification with no status is stored as before.
//
// So is an instant payment that is Pending. Every PayPal gift made on the website arrives like that:
// PayPal completes it within moments, under the same transaction id, and sends no second
// notification. An eCheque is different: it takes days to clear, and PayPal does send another
// notification when it has.
func payPalStatusRecorded(status string, paymentType string) bool {
	switch status {
	case "", "Completed", "Refunded", "Reversed", "Canceled_Reversal":
		return true
	case "Pending":
		return !strings.EqualFold(paymentType, "echeck")
	}
	return false
}

// IsExcludedPayer checks if a payer email is in the exclusion list (e.g. PayPal Giving Fund).
func IsExcludedPayer(email string) bool {
	for _, excluded := range getExcludedPayers() {
		if strings.EqualFold(email, excluded) {
			return true
		}
	}
	return false
}

// parsePayPalDate tries to parse a PayPal date string.
// PayPal uses formats like "12:34:56 Jan 01, 2026 PST" or PHP strtotime compatible strings.
func parsePayPalDate(dateStr string) (time.Time, error) {
	// Try common PayPal formats.
	formats := []string{
		"15:04:05 Jan 02, 2006 MST",
		"15:04:05 Jan 02, 2006",
		"2006-01-02 15:04:05",
		"2006-01-02T15:04:05Z",
		time.RFC1123,
		time.RFC1123Z,
	}

	for _, format := range formats {
		if t, err := time.Parse(format, dateStr); err == nil {
			return t, nil
		}
	}

	return time.Time{}, &time.ParseError{Value: dateStr, Message: "no matching format"}
}
