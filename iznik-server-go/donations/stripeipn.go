package donations

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"time"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/gofiber/fiber/v2"
	stripe "github.com/stripe/stripe-go/v82"
	stripecustomer "github.com/stripe/stripe-go/v82/customer"
	stripeevent "github.com/stripe/stripe-go/v82/event"
	"github.com/stripe/stripe-go/v82/webhook"
)

// stripeChargeSucceeded is the one event type that records a donation.
const stripeChargeSucceeded = "charge.succeeded"

// stripeEventID is what Stripe's event ids look like.
var stripeEventID = regexp.MustCompile(`^evt_[A-Za-z0-9_-]+$`)

// stripeWebhookSecrets returns the signing secrets of the Stripe webhook endpoints, keyed by the
// setting's name. Each endpoint in the Stripe dashboard has its own secret.
func stripeWebhookSecrets() map[string]string {
	secrets := map[string]string{}

	for _, name := range []string{"STRIPE_WEBHOOK_SECRET", "STRIPE_WEBHOOK_SECRET_TEST"} {
		if v := os.Getenv(name); v != "" {
			secrets[name] = v
		}
	}

	return secrets
}

// trustedStripeEvent works out which event to act on. With a signing secret configured, only an event
// with a valid Stripe-Signature is accepted, and testMode says it was signed with the test endpoint's
// secret. With none configured, the posted body is not trusted: the event is fetched from Stripe by its
// id with our own key, and that copy is used. It returns the HTTP status to answer when there is no event
// to act on.
func trustedStripeEvent(body []byte, header string) (event *stripe.Event, testMode bool, status int) {
	if secrets := stripeWebhookSecrets(); len(secrets) > 0 {
		for name, secret := range secrets {
			ev, err := webhook.ConstructEventWithOptions(body, header, secret,
				webhook.ConstructEventOptions{IgnoreAPIVersionMismatch: true})
			if err == nil {
				return &ev, name == "STRIPE_WEBHOOK_SECRET_TEST", 0
			}
		}

		log.Printf("[StripeIPN] Refused: missing or invalid signature")
		return nil, false, fiber.StatusBadRequest
	}

	var posted struct {
		ID   string `json:"id"`
		Type string `json:"type"`
	}
	if err := json.Unmarshal(body, &posted); err != nil || !stripeEventID.MatchString(posted.ID) {
		log.Printf("[StripeIPN] Invalid payload: %v", err)
		return nil, false, fiber.StatusBadRequest
	}

	// Nothing is done with any other type, so Stripe is not asked about it.
	if posted.Type != stripeChargeSucceeded {
		log.Printf("[StripeIPN] Ignoring event type: %.60q", posted.Type)
		return nil, false, fiber.StatusOK
	}

	key := getStripeKey(false)
	if key == "" {
		log.Printf("[StripeIPN] No signing secret and no Stripe key, so event %s cannot be checked", posted.ID)
		return nil, false, fiber.StatusInternalServerError
	}

	// A client with its own key, not stripe.Key under stripeMu: donors' payments wait for that lock.
	var ev *stripe.Event
	var err error
	if !withProviderCheck(func() {
		ev, err = stripeevent.Client{B: stripe.GetBackend(stripe.APIBackend), Key: key}.Get(posted.ID, nil)
	}) {
		err = errors.New("too many notifications are being checked")
	}

	if err != nil {
		var se *stripe.Error
		if errors.As(err, &se) && se.HTTPStatusCode == http.StatusNotFound {
			log.Printf("[StripeIPN] Refused: Stripe does not know event %s", posted.ID)
			return nil, false, fiber.StatusBadRequest
		}

		// Stripe retries anything that is not a 2xx, so the event comes back once Stripe answers.
		log.Printf("[StripeIPN] Could not fetch event %s from Stripe: %v", posted.ID, err)
		return nil, false, fiber.StatusInternalServerError
	}

	return ev, false, 0
}

// MANUAL_THANKS is the minimum one-off donation amount (GBP) that triggers a thank-you request.
// Must match Donations::MANUAL_THANKS in the legacy V1 PHP implementation.
const MANUAL_THANKS = 20.0

// StripeIPN handles Stripe webhook notifications (charge.succeeded).
// This is the Go equivalent of the legacy V1 PHP Stripe webhook handler.
//
// Stripe sends a POST with a JSON event body. We parse the event, record the
// donation, handle gift aid notifications, and queue thank-you emails.
//
// @Summary Handle Stripe webhook
// @Tags donations
// @Accept json
// @Produce json
// @Router /stripeipn [post]
func StripeIPN(c *fiber.Ctx) error {
	body := c.Body()
	log.Printf("[StripeIPN] Received webhook, body length %d", len(body))

	event, testMode, status := trustedStripeEvent(body, c.Get("Stripe-Signature"))
	if status == fiber.StatusOK {
		return c.SendStatus(status)
	}
	if status != 0 {
		return c.Status(status).JSON(fiber.Map{"error": "Event not accepted"})
	}

	log.Printf("[StripeIPN] Event type: %s, ID: %s, livemode: %v", event.Type, event.ID, event.Livemode)

	// A test-mode charge is not money. Only a set-up holding the test endpoint's secret records one.
	if !event.Livemode && !testMode {
		log.Printf("[StripeIPN] Ignoring test-mode event %s", event.ID)
		return c.SendStatus(fiber.StatusOK)
	}

	switch event.Type {
	case stripeChargeSucceeded:
		return handleChargeSucceeded(c, event)
	default:
		log.Printf("[StripeIPN] Ignoring event type: %s", event.Type)
		return c.SendStatus(fiber.StatusOK)
	}
}

// handleChargeSucceeded processes a successful Stripe charge.
func handleChargeSucceeded(c *fiber.Ctx, event *stripe.Event) error {
	gdb := database.DBConn

	// Parse the charge object from the event data.
	var charge stripe.Charge
	if err := json.Unmarshal(event.Data.Raw, &charge); err != nil {
		log.Printf("[StripeIPN] Failed to parse charge data: %v", err)
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Failed to parse charge"})
	}

	// Amount is in pence — convert to pounds.
	amount := float64(charge.Amount) / 100.0

	// Exclude PayPal charges (we get a separate IPN for those).
	var paymentMethod string
	if charge.PaymentMethodDetails != nil {
		paymentMethod = string(charge.PaymentMethodDetails.Type)
	}

	log.Printf("[StripeIPN] Charge succeeded: £%.2f, method=%s, charge_id=%s",
		amount, paymentMethod, charge.ID)

	if amount == 0 {
		log.Printf("[StripeIPN] Zero amount, ignoring")
		return c.SendStatus(fiber.StatusOK)
	}

	if paymentMethod == "paypal" {
		log.Printf("[StripeIPN] PayPal payment, ignoring (handled by PayPal IPN)")
		return c.SendStatus(fiber.StatusOK)
	}

	// Stripe delivers an event at least once and retries any non-200 answer. A charge already
	// recorded is acknowledged, not inserted again: TransactionID is unique, so the insert would
	// fail and the 500 would keep Stripe retrying for days.
	var existing int64
	gdb.Table("users_donations").Where("TransactionID = ?", charge.ID).Count(&existing)
	if existing > 0 {
		log.Printf("[StripeIPN] charge_id=%s already recorded, acknowledging", charge.ID)
		return c.SendStatus(fiber.StatusOK)
	}

	// Try to identify the user.
	userID, userName, userEmail := matchDonorUser(&charge)

	// Determine if this is a recurring payment.
	recurring := charge.Description == "Subscription creation"

	// Record the donation.
	var transactionType *string
	if recurring {
		tt := "subscr_payment"
		transactionType = &tt
	}

	var userIDPtr *uint64
	if userID > 0 {
		userIDPtr = &userID
	}

	// Read the new donation id from the write result, not a read-split-routable SELECT
	// (9832 class). Here it only feeds the log line below, but keep it correct anyway.
	// Table()+map Create reads it back from the same sql.Result the INSERT
	// returned, under the map key "@id" - see
	// test/insertid_gorm_writeback_test.go.
	row := map[string]interface{}{
		"userid":           userIDPtr,
		"Payer":            userEmail,
		"PayerDisplayName": userName,
		"timestamp":        time.Now().Format("2006-01-02 15:04:05"),
		"TransactionID":    charge.ID,
		"GrossAmount":      amount,
		"source":           TYPE_STRIPE,
		"TransactionType":  transactionType,
		"type":             TYPE_STRIPE,
	}
	if err := gdb.Table("users_donations").Create(row).Error; err != nil {
		log.Printf("[StripeIPN] Failed to record donation: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to record donation"})
	}
	donationIDInt, _ := row["@id"].(int64)
	donationID := uint64(donationIDInt)
	log.Printf("[StripeIPN] Recorded donation id=%d for user=%d amount=£%.2f", donationID, userID, amount)

	// Handle gift aid notification.
	if userID > 0 {
		handleGiftAidNotification(userID)
	}

	// Thank-you requests are no longer sent per donation: the daily
	// mail:donations:thank-prep digest coordinates all thanking. See
	// DonationThankPrepService.

	return c.SendStatus(fiber.StatusOK)
}

// matchDonorUser tries to identify the Freegle user who made the donation.
// Returns (userID, userName, userEmail). userID may be 0 if not matched.
func matchDonorUser(charge *stripe.Charge) (uint64, string, string) {
	gdb := database.DBConn
	var userID uint64
	var userName, userEmail string

	// 1. Try metadata UID from the charge.
	if charge.Metadata != nil {
		if uidStr, ok := charge.Metadata["uid"]; ok && uidStr != "" {
			uid, err := strconv.ParseUint(uidStr, 10, 64)
			if err == nil && uid > 0 {
				var exists uint64
				gdb.Table("users").Select("id").Where("id = ?", uid).Scan(&exists)
				if exists > 0 {
					userID = uid
					log.Printf("[StripeIPN] Matched user %d from charge metadata", userID)
				}
			}
		}
	}

	// 2. Try the Stripe customer if no metadata match.
	if userID == 0 && charge.Customer != nil && charge.Customer.ID != "" {
		log.Printf("[StripeIPN] Looking up customer %s", charge.Customer.ID)

		key := getStripeKey(false)
		if key != "" {
			stripeMu.Lock()
			stripe.Key = key
			cust, err := stripecustomer.Get(charge.Customer.ID, nil)
			stripeMu.Unlock()

			if err == nil && cust != nil {
				// Try customer metadata UID.
				if uidStr, ok := cust.Metadata["uid"]; ok && uidStr != "" {
					uid, err := strconv.ParseUint(uidStr, 10, 64)
					if err == nil && uid > 0 {
						var exists uint64
						gdb.Table("users").Select("id").Where("id = ?", uid).Scan(&exists)
						if exists > 0 {
							userID = uid
							log.Printf("[StripeIPN] Matched user %d from customer metadata", userID)
						}
					}
				}

				// Try customer email.
				if userID == 0 && cust.Email != "" {
					gdb.Table("users_emails").Select("userid").Where("email = ? AND userid IS NOT NULL", cust.Email).Limit(1).Scan(&userID)
					if userID > 0 {
						log.Printf("[StripeIPN] Matched user %d from customer email %s", userID, cust.Email)
					}
				}
			}
		}
	}

	// 3. Try billing_details.email from the charge.
	if userID == 0 && charge.BillingDetails != nil && charge.BillingDetails.Email != "" {
		billingEmail := charge.BillingDetails.Email
		gdb.Table("users_emails").Select("userid").Where("email = ? AND userid IS NOT NULL", billingEmail).Limit(1).Scan(&userID)
		if userID > 0 {
			log.Printf("[StripeIPN] Matched user %d from billing email %s", userID, billingEmail)
		}
	}

	// 4. Canonical-email and prior-donation fallbacks (V1 parity), using the
	//    best available payer email.
	if userID == 0 {
		payerEmail := ""
		if charge.BillingDetails != nil {
			payerEmail = charge.BillingDetails.Email
		}
		if payerEmail != "" {
			userID = MatchUserByEmailOrPriorDonation(payerEmail)
			if userID > 0 {
				log.Printf("[StripeIPN] Matched user %d via email/canon/prior donation for %s", userID, payerEmail)
			}
		}
	}

	// Get user name and email for the matched user.
	if userID > 0 {
		gdb.Table("users_emails").Select("email").Where("userid = ?", userID).Order("preferred DESC").Limit(1).Scan(&userEmail)
		gdb.Table("users").Select(utils.UserNameSQL).Where("id = ?", userID).Scan(&userName)
		log.Printf("[StripeIPN] User %d: name=%s email=%s", userID, userName, userEmail)
	} else {
		// Use billing details as fallback.
		if charge.BillingDetails != nil {
			userEmail = charge.BillingDetails.Email
			userName = charge.BillingDetails.Name
		}
		log.Printf("[StripeIPN] No user matched, using billing details: name=%s email=%s", userName, userEmail)
	}

	return userID, userName, userEmail
}

// handleGiftAidNotification delegates to the canonical triggerGiftAidNotification
// helper (donations.go) which applies the correct AND deleted IS NULL filter and
// uniform INSERT IGNORE column set shared with the admin-entry path (AddDonation).
func handleGiftAidNotification(userID uint64) {
	triggerGiftAidNotification(userID)
	log.Printf("[StripeIPN] Processed gift aid notification for user %d", userID)
}
