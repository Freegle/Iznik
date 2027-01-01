package merge

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/freegle/iznik-server-go/auth"
	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/queue"
	"github.com/freegle/iznik-server-go/user"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
	"gorm.io/plugin/dbresolver"
)

// How a merge offer works (docs/developers/reference/account-merge.md):
//
//   - Each account gets its own link. Its key is LinkKey(merges.secret, offer id, account id), so
//     the link alone says which account is answering, never who is signed in. Links in emails sent
//     before that carry merges.uid, the same for both, and count as "one of the two accounts, we do
//     not know which".
//   - The first yes merges nothing. It records agreed, agreedby and keepuser, and the batch emails
//     the other account and records when (asked). A yes from the other account merges at once. A no
//     from either is final.
//   - If nobody says no within a week of asked, the batch (merges:complete-agreed) finishes the
//     merge with action Complete and a key of its own. An account that was never asked is never
//     merged that way.
//   - If the other account can't be emailed, the batch passes the offer to a volunteer instead
//     (referred). It then never goes ahead by itself: a volunteer who may merge the two accounts
//     combines them or keeps them separate, from Related Members in ModTools (Approve, Decline).

const (
	msgClosed         = "This offer is closed, so the accounts will stay separate."
	msgAlreadyMerged  = "This merge has already been accepted"
	msgNotDue         = "The other account still has time to answer."
	msgNotReferred    = "This offer isn't waiting for a volunteer."
	completeWho       = "complete"
	linkNone          = 0
	linkAccount       = 1
	linkOld           = 2
	linkBatch         = 3
	agreedByYou       = "you"
	agreedByOther     = "other"
	agreedByUnknown   = "unknown"
	mergeWaitInterval = "INTERVAL 7 DAY"
)

// LinkKey is the key in the link for one account of an offer (who is the account id), or for the
// batch (who is "complete"): the first 32 hex characters of HMAC-SHA256 with the offer's secret
// (merges.secret) as the key and "<offer id>:<who>" as the message. iznik-batch's MergeOfferKeys
// makes the same keys. The secret never leaves the server: anybody who had it could answer for
// both accounts.
func LinkKey(secret string, offerID uint64, who string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte(strconv.FormatUint(offerID, 10) + ":" + who))
	return hex.EncodeToString(mac.Sum(nil))[:32]
}

// QueueTaskTx queues a background task on the given connection. Tests replace it to make
// queueing fail.
var QueueTaskTx = queue.QueueTaskTx

func sameKey(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// london is for the dates that members read.
var london = func() *time.Location {
	if l, err := time.LoadLocation("Europe/London"); err == nil {
		return l
	}
	return time.UTC
}()

type offerRow struct {
	ID        uint64
	User1     uint64
	User2     uint64
	Offeredby uint64
	UID       string
	Secret    string
	Agreed    *time.Time
	Asked     *time.Time
	Referred  *time.Time
	Agreedby  *uint64
	Keepuser  *uint64
	Accepted  *time.Time
	Rejected  *time.Time
	Mergeon   *time.Time
}

// loadOffer reads from the write node, because an offer is read again straight after it changes.
func loadOffer(db *gorm.DB, id uint64) offerRow {
	var m offerRow
	db.Clauses(dbresolver.Write).Table("merges").
		Select("id, user1, user2, offeredby, COALESCE(uid, '') AS uid, COALESCE(secret, '') AS secret, agreed, asked, referred, agreedby, keepuser, "+
			"accepted, rejected, IF(referred IS NULL, DATE_ADD(COALESCE(asked, agreed), "+mergeWaitInterval+"), NULL) AS mergeon").
		Where("id = ?", id).Scan(&m)
	return m
}

// openOffer is the offer, while nobody has answered it for good. Every change starts from this.
func openOffer(db *gorm.DB, id uint64) *gorm.DB {
	return db.Table("merges").Where("id = ? AND accepted IS NULL AND rejected IS NULL", id)
}

// whoIsAsking says which link this key is: one account's (and which), an old link that does not
// say, the batch's, or none. An old link carries merges.uid, which both accounts were sent, so
// nothing else is ever made from that.
func whoIsAsking(m offerRow, key string) (uint64, int) {
	if m.ID == 0 || key == "" {
		return 0, linkNone
	}
	if m.Secret != "" {
		for _, account := range []uint64{m.User1, m.User2} {
			if sameKey(key, LinkKey(m.Secret, m.ID, strconv.FormatUint(account, 10))) {
				return account, linkAccount
			}
		}
		if sameKey(key, LinkKey(m.Secret, m.ID, completeWho)) {
			return 0, linkBatch
		}
	}
	if m.UID != "" && sameKey(key, m.UID) {
		return 0, linkOld
	}
	return 0, linkNone
}

// agreedByFor says who said yes first, from the point of view of the account answering (you, or 0
// when the link does not say).
func agreedByFor(m offerRow, you uint64) interface{} {
	if m.Agreed == nil {
		return nil
	}
	if m.Agreedby == nil || you == 0 {
		return agreedByUnknown
	}
	if *m.Agreedby == you {
		return agreedByYou
	}
	return agreedByOther
}

func otherAccount(m offerRow, account uint64) uint64 {
	if account == m.User1 {
		return m.User2
	}
	return m.User1
}

type loginRow struct {
	Type string `json:"type"`
}

// fetchLoginsForUser returns only the type of each login, which is all the /merge page shows.
func fetchLoginsForUser(userID uint64) []loginRow {
	logins := make([]loginRow, 0)
	database.DBConn.Table("users_logins").Select("type").
		Where("userid = ?", userID).Order("lastaccess DESC").Scan(&logins)
	return logins
}

// obfuscateEmail replaces the middle characters of the local part with stars.
// e.g. "test@example.com" -> "t***@example.com"
func obfuscateEmail(email string) string {
	if email == "" {
		return ""
	}

	parts := strings.SplitN(email, "@", 2)
	if len(parts) != 2 {
		return email
	}

	local := parts[0]
	domain := parts[1]

	if len(local) <= 1 {
		return local + "***@" + domain
	}

	return string(local[0]) + strings.Repeat("*", len(local)-1) + "@" + domain
}

// generateSecret generates a random 32-character hex string.
func generateSecret() string {
	b := make([]byte, 16)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// GetMerge handles GET /merge - an offer, seen through the link of one of its accounts.
//
// @Summary Get merge offer by ID and link key
// @Description uid is the key from the link. The answer says which account the link is for (you, 0 for a link that does not say), when the first yes came (agreed), when the merge will happen if nobody says no (mergeon), whether a volunteer will decide instead (referred), and who said yes (agreedby: you, other, unknown or null).
// @Tags merge
// @Produce json
// @Param id query integer true "Merge ID"
// @Param uid query string true "Key from the link"
// @Success 200 {object} map[string]interface{}
// @Router /api/merge [get]
func GetMerge(c *fiber.Ctx) error {
	id, _ := strconv.ParseUint(c.Query("id", "0"), 10, 64)
	key := c.Query("uid", "")

	if id == 0 || key == "" {
		return fiber.NewError(fiber.StatusBadRequest, "Missing id or uid")
	}

	db := database.DBConn
	m := loadOffer(db, id)
	you, kind := whoIsAsking(m, key)

	if kind != linkAccount && kind != linkOld {
		return fiber.NewError(fiber.StatusNotFound, "Not found")
	}

	// Get user info for both users in parallel.
	var name1, email1, name2, email2 string
	var logins1, logins2 []loginRow
	var wg sync.WaitGroup
	wg.Add(6)
	go func() {
		defer wg.Done()
		db.Table("users").Select("COALESCE(fullname, 'A freegler')").Where("id = ?", m.User1).Scan(&name1)
	}()
	go func() {
		defer wg.Done()
		db.Table("users_emails").Select("COALESCE(email, '')").Where("userid = ?", m.User1).Order("preferred DESC").Limit(1).Scan(&email1)
	}()
	go func() {
		defer wg.Done()
		db.Table("users").Select("COALESCE(fullname, 'A freegler')").Where("id = ?", m.User2).Scan(&name2)
	}()
	go func() {
		defer wg.Done()
		db.Table("users_emails").Select("COALESCE(email, '')").Where("userid = ?", m.User2).Order("preferred DESC").Limit(1).Scan(&email2)
	}()
	go func() {
		defer wg.Done()
		logins1 = fetchLoginsForUser(m.User1)
	}()
	go func() {
		defer wg.Done()
		logins2 = fetchLoginsForUser(m.User2)
	}()
	wg.Wait()

	return c.JSON(fiber.Map{
		"ret":    0,
		"status": "Success",
		"merge": fiber.Map{
			"id":  m.ID,
			"uid": key,
			"you": you,
			"user1": fiber.Map{
				"id":     m.User1,
				"name":   name1,
				"email":  obfuscateEmail(email1),
				"logins": logins1,
			},
			"user2": fiber.Map{
				"id":     m.User2,
				"name":   name2,
				"email":  obfuscateEmail(email2),
				"logins": logins2,
			},
			"agreed":   m.Agreed,
			"mergeon":  m.Mergeon,
			"referred": m.Referred != nil,
			"agreedby": agreedByFor(m, you),
			"accepted": m.Accepted,
			"rejected": m.Rejected,
		},
	})
}

// CreateMerge handles PUT /merge - mod creates a merge offer.
//
// @Summary Create merge offer
// @Tags merge
// @Accept json
// @Produce json
// @Security BearerAuth
// @Success 200 {object} map[string]interface{}
// @Router /api/merge [put]
func CreateMerge(c *fiber.Ctx) error {
	myid := user.WhoAmI(c)
	if myid == 0 {
		return fiber.NewError(fiber.StatusUnauthorized, "Not logged in")
	}

	// Any moderator, as for a direct merge: MayStartMerge below decides which accounts. Checking
	// the system role here refused a community moderator whose role had not been updated, although
	// the Related Members list offered them the pair.
	if !auth.IsModOfAnyGroup(myid) {
		return fiber.NewError(fiber.StatusForbidden, "Permission denied")
	}

	type CreateRequest struct {
		User1 uint64 `json:"user1"`
		User2 uint64 `json:"user2"`
		Email *bool  `json:"email"`
	}

	var req CreateRequest
	if strings.Contains(c.Get("Content-Type"), "application/json") {
		c.BodyParser(&req)
	}
	if req.User1 == 0 {
		req.User1, _ = strconv.ParseUint(c.FormValue("user1", c.Query("user1", "0")), 10, 64)
	}
	if req.User2 == 0 {
		req.User2, _ = strconv.ParseUint(c.FormValue("user2", c.Query("user2", "0")), 10, 64)
	}

	if req.User1 == 0 || req.User2 == 0 {
		return fiber.NewError(fiber.StatusBadRequest, "Invalid parameters")
	}

	// Accepting the offer merges the two accounts, so it follows the same rules as a moderator
	// merging them directly.
	if ok, why := user.MayStartMerge(myid, req.User1, req.User2); !ok {
		return fiber.NewError(fiber.StatusForbidden, why)
	}

	db := database.DBConn

	// Asking again replaces an offer for the pair that waits for a volunteer.
	closeReferred(db, req.User1, req.User2)

	// Plain, isolated, literal single-row
	// INSERT; id read back via GORM's map-Create "@id" writeback.
	row := map[string]interface{}{
		"user1":     req.User1,
		"user2":     req.User2,
		"offeredby": myid,
		"secret":    generateSecret(),
	}
	if err := db.Table("merges").Create(row).Error; err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Create failed")
	}
	newIDInt, _ := row["@id"].(int64)
	newID := uint64(newIDInt)

	// Queue email to both users (default true).
	sendEmail := true
	if req.Email != nil {
		sendEmail = *req.Email
	}

	if sendEmail {
		if err := queue.QueueTask(queue.TaskEmailMerge, map[string]interface{}{
			"merge_id": newID,
			"user1":    req.User1,
			"user2":    req.User2,
		}); err != nil {
			log.Printf("Failed to queue merge email for merge %d: %v", newID, err)
		}
	}

	dealtWith(db, req.User1, req.User2)

	return c.JSON(fiber.Map{"ret": 0, "status": "Success", "id": newID})
}

// closeReferred closes every offer for this pair that waits for a volunteer, because one has now said
// what to do about the pair. Nothing else would settle such an offer once the pair is off the list.
func closeReferred(db *gorm.DB, user1, user2 uint64) *gorm.DB {
	return referredOffers(db, user1, user2).Update("rejected", gorm.Expr("NOW()"))
}

func referredOffers(db *gorm.DB, user1, user2 uint64) *gorm.DB {
	return db.Table("merges").
		Where("referred IS NOT NULL AND accepted IS NULL AND rejected IS NULL").
		Where("(user1 = ? AND user2 = ?) OR (user1 = ? AND user2 = ?)", user1, user2, user2, user1)
}

// dealtWith takes a pair off the Related Members list.
func dealtWith(db *gorm.DB, user1, user2 uint64) {
	db.Table("users_related").
		Where("(user1 = ? AND user2 = ?) OR (user1 = ? AND user2 = ?)", user1, user2, user2, user1).
		Update("notified", gorm.Expr("1"))
}

// PostMerge handles POST /merge - an answer to a merge offer, from the link in the email, or a
// volunteer's decision on one that waits for it.
//
// @Summary Answer a merge offer
// @Description Action Accept (user1 is the account to keep, user2 the other), Reject, or Complete (the batch only, after a week). The first Accept answers {waiting: true, mergeon}; the other account's Accept merges at once. Approve and Decline are for a signed-in moderator who may merge the two accounts, on an offer that was passed to a volunteer.
// @Tags merge
// @Accept json
// @Produce json
// @Success 200 {object} map[string]interface{}
// @Router /api/merge [post]
func PostMerge(c *fiber.Ctx) error {
	type ActionRequest struct {
		// The page takes id from the link's query string, so it sends it as a JSON string.
		// A plain uint64 here makes the whole body fail to parse and the request is refused.
		ID     utils.FlexUint64 `json:"id"`
		UID    string           `json:"uid"`
		User1  utils.FlexUint64 `json:"user1"`
		User2  utils.FlexUint64 `json:"user2"`
		Action string           `json:"action"`
		// Waits is set by a page that knows a yes can wait for the other account.
		Waits bool `json:"waits"`
	}

	var req ActionRequest
	if strings.Contains(c.Get("Content-Type"), "application/json") {
		c.BodyParser(&req)
	}
	if req.ID == 0 {
		id, _ := strconv.ParseUint(c.FormValue("id", c.Query("id", "0")), 10, 64)
		req.ID = utils.FlexUint64(id)
	}
	if req.UID == "" {
		req.UID = c.FormValue("uid", c.Query("uid", ""))
	}
	if req.Action == "" {
		req.Action = c.FormValue("action", c.Query("action", ""))
	}

	db := database.DBConn

	// These two go by who is signed in, never by a link.
	if req.ID != 0 && (req.Action == "Approve" || req.Action == "Decline") {
		return decideOffer(c, db, uint64(req.ID), req.Action == "Approve")
	}

	if req.ID == 0 || req.UID == "" || req.Action == "" {
		return fiber.NewError(fiber.StatusBadRequest, "Missing parameters")
	}

	m := loadOffer(db, uint64(req.ID))
	you, kind := whoIsAsking(m, req.UID)

	if kind == linkNone {
		return fiber.NewError(fiber.StatusNotFound, "Not found")
	}

	// Validate user1/user2 match the merge record (either order).
	if req.User1 > 0 && req.User2 > 0 {
		valid := (uint64(req.User1) == m.User1 && uint64(req.User2) == m.User2) ||
			(uint64(req.User1) == m.User2 && uint64(req.User2) == m.User1)
		if !valid {
			return fiber.NewError(fiber.StatusForbidden, "User mismatch")
		}
	}

	err := answer(c, db, m, you, kind, req.Action, uint64(req.User1), uint64(req.User2), req.Waits)
	var fe *fiber.Error
	if errors.As(err, &fe) && fe.Message == msgClosed {
		// closed lets the page show a closed offer without depending on the wording.
		return c.Status(fe.Code).JSON(fiber.Map{"error": fe.Code, "message": msgClosed, "closed": true})
	}
	return err
}

func answer(c *fiber.Ctx, db *gorm.DB, m offerRow, you uint64, kind int, action string, user1, user2 uint64, waits bool) error {
	switch action {
	case "Accept":
		if kind == linkBatch {
			return fiber.NewError(fiber.StatusBadRequest, "Invalid action")
		}
		if user1 == 0 || user2 == 0 {
			return fiber.NewError(fiber.StatusBadRequest, "Missing parameters")
		}
		return acceptOffer(c, db, m, you, user1, user2, waits)
	case "Reject":
		if kind == linkBatch {
			return fiber.NewError(fiber.StatusBadRequest, "Invalid action")
		}
		return rejectOffer(c, db, m)
	case "Complete":
		if kind != linkBatch {
			return fiber.NewError(fiber.StatusNotFound, "Not found")
		}
		return completeOffer(c, db, m)
	default:
		return fiber.NewError(fiber.StatusBadRequest, "Invalid action")
	}
}

// openOrRefuse refuses an offer that has been answered for good: merged, or closed (somebody said
// no, or the accounts could no longer be merged).
func openOrRefuse(m offerRow) error {
	if m.Accepted != nil {
		return fiber.NewError(fiber.StatusConflict, msgAlreadyMerged)
	}
	if m.Rejected != nil {
		// Not a 409: an older page takes any 409 to mean that the accounts are already combined.
		return fiber.NewError(fiber.StatusBadRequest, msgClosed)
	}
	return nil
}

// mayMerge refuses, now rather than a week later, an offer whose accounts can never be merged.
// An account its owner has deleted counts as gone, even before it is forgotten. An offer that
// involves an owner of a community goes ahead only on the word of somebody who may merge an owner:
// an owner of each such community, Support or Admin (user.OwnersOutOfReach). by is that person: whoever
// made the offer, or the volunteer deciding it. Otherwise the offer is closed.
func mayMerge(db *gorm.DB, m offerRow, by, keep, other uint64) error {
	if len(user.OwnersOutOfReach(by, []uint64{keep, other})) > 0 {
		openOffer(db, m.ID).Update("rejected", gorm.Expr("NOW()"))
		return fiber.NewError(fiber.StatusBadRequest, msgClosed)
	}

	var present int64
	if err := db.Table("users").Where("id IN (?, ?) AND deleted IS NULL", keep, other).Count(&present).Error; err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to read the accounts")
	}
	if present != 2 {
		return fiber.NewError(fiber.StatusNotFound, "One of those accounts no longer exists")
	}

	// TrashNothing accounts, two TrashNothing usernames, and a member who opted out of merging.
	return user.MergeRefusal(db, other, keep)
}

// waitingAnswer says that the yes counts and the merge is waiting. An older page or app takes any
// success to mean that the accounts are merged, so one that does not say it knows about waiting
// gets a refusal, whose words it shows as they are.
func waitingAnswer(c *fiber.Ctx, m offerRow, waits bool) error {
	if !waits && m.Referred != nil {
		return fiber.NewError(fiber.StatusBadRequest,
			"We can't email your other account, so one of our volunteers will decide. You don't need to do anything else.")
	}
	if !waits {
		on := "a week from now"
		if m.Mergeon != nil {
			on = m.Mergeon.In(london).Format("Monday 2 January")
		}
		return fiber.NewError(fiber.StatusBadRequest,
			"We have to check with your other account by email first. If nobody says no by "+on+", we'll combine them. "+
				"If we can't email it, one of our volunteers will decide.")
	}
	return c.JSON(fiber.Map{"ret": 0, "status": "Success", "waiting": true, "mergeon": m.Mergeon, "referred": m.Referred != nil})
}

// acceptOffer records a yes. The first yes waits for the other account; the other account's yes
// merges. Each change is one guarded UPDATE, and when it finds the offer changed under it the
// offer is read again and the answer decided afresh, so two requests at once cannot both act.
func acceptOffer(c *fiber.Ctx, db *gorm.DB, m offerRow, you, keep, other uint64, waits bool) error {
	for attempt := 0; attempt < 3; attempt++ {
		if err := openOrRefuse(m); err != nil {
			return err
		}
		if err := mayMerge(db, m, m.Offeredby, keep, other); err != nil {
			return err
		}

		if m.Agreed == nil {
			// The first yes. agreedby stays NULL for an old link, which does not say who it is.
			var agreedBy interface{}
			if you != 0 {
				agreedBy = you
			}
			// The yes and the task to email the other account are one transaction, so neither is
			// kept without the other. An older offer gets its secret here, for the link in that
			// email.
			recorded := false
			err := db.Transaction(func(tx *gorm.DB) error {
				res := openOffer(tx, m.ID).Where("agreed IS NULL").Updates(map[string]interface{}{
					"agreed":   gorm.Expr("NOW()"),
					"agreedby": agreedBy,
					"keepuser": keep,
					"secret":   gorm.Expr("COALESCE(secret, ?)", generateSecret()),
				})
				if res.Error != nil {
					return res.Error
				}
				if res.RowsAffected != 1 {
					return nil
				}
				recorded = true
				return askTheOtherAccount(tx, m, you)
			})
			if err != nil {
				log.Printf("Failed to record the first yes for merge %d: %v", m.ID, err)
				return fiber.NewError(fiber.StatusInternalServerError, "Failed to record the answer")
			}
			if recorded {
				return waitingAnswer(c, loadOffer(db, m.ID), waits)
			}
			m = loadOffer(db, m.ID)
			continue
		}

		if you == 0 {
			// An old link after the first yes: we cannot tell whether it is the same person.
			return waitingAnswer(c, m, waits)
		}

		if m.Agreedby == nil {
			// The first yes came from an old link. Now we know who that may have been.
			res := openOffer(db, m.ID).Where("agreedby IS NULL").Update("agreedby", you)
			if res.Error != nil {
				return fiber.NewError(fiber.StatusInternalServerError, "Failed to record the answer")
			}
			if res.RowsAffected == 1 {
				return waitingAnswer(c, loadOffer(db, m.ID), waits)
			}
			m = loadOffer(db, m.ID)
			continue
		}

		if *m.Agreedby == you {
			return waitingAnswer(c, m, waits)
		}

		// The other account says yes too: merge now, keeping the account this person chose.
		if err := mergeOffer(db, m, keep, other, keep, "agreedby = ?", *m.Agreedby); err != nil {
			return err
		}
		return c.JSON(fiber.Map{"ret": 0, "status": "Success"})
	}

	return fiber.NewError(fiber.StatusConflict, "This offer changed while we were answering. Please try again.")
}

// rejectOffer turns the offer down for good, from either link, at any time before the merge.
func rejectOffer(c *fiber.Ctx, db *gorm.DB, m offerRow) error {
	res := openOffer(db, m.ID).Update("rejected", gorm.Expr("NOW()"))
	if res.Error != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to record the answer")
	}
	if res.RowsAffected == 0 {
		m = loadOffer(db, m.ID)
		if m.Accepted != nil {
			// An offer that was accepted has merged the accounts; it cannot then be rejected.
			return fiber.NewError(fiber.StatusConflict, msgAlreadyMerged)
		}
	}
	return c.JSON(fiber.Map{"ret": 0, "status": "Success"})
}

// completeOffer finishes, for the batch, an offer whose other account was asked at least a week ago
// and that nobody has turned down. Every condition is checked here, against the database's clock.
func completeOffer(c *fiber.Ctx, db *gorm.DB, m offerRow) error {
	if err := openOrRefuse(m); err != nil {
		return err
	}
	if m.Agreed == nil || m.Asked == nil || m.Keepuser == nil {
		return fiber.NewError(fiber.StatusConflict, msgNotDue)
	}

	var due int64
	if err := db.Table("merges").Where("id = ? AND asked <= NOW() - "+mergeWaitInterval, m.ID).Count(&due).Error; err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to read the offer")
	}
	if due == 0 {
		return fiber.NewError(fiber.StatusConflict, msgNotDue)
	}

	keep := *m.Keepuser
	other := otherAccount(m, keep)

	if err := mayMerge(db, m, m.Offeredby, keep, other); err != nil {
		// These accounts can never be merged, so the offer is closed and not tried again. A failure
		// to find out is not that: the batch asks again in an hour.
		var fe *fiber.Error
		if errors.As(err, &fe) && fe.Code < fiber.StatusInternalServerError {
			openOffer(db, m.ID).Update("rejected", gorm.Expr("NOW()"))
		}
		return err
	}

	if err := mergeOffer(db, m, keep, other, keep, "asked <= NOW() - "+mergeWaitInterval+" AND keepuser = ?", keep); err != nil {
		return err
	}
	return c.JSON(fiber.Map{"ret": 0, "status": "Success"})
}

// decideOffer is a volunteer's decision on an offer that waits for one, because the other account
// can't be emailed. It is for a moderator who may merge these two accounts; combining them needs
// MayStartMerge. Combining keeps the account that the member chose.
func decideOffer(c *fiber.Ctx, db *gorm.DB, id uint64, combine bool) error {
	myid := user.WhoAmI(c)
	if myid == 0 {
		return fiber.NewError(fiber.StatusUnauthorized, "Not logged in")
	}
	if !auth.IsModOfAnyGroup(myid) {
		return fiber.NewError(fiber.StatusForbidden, "Permission denied")
	}

	m := loadOffer(db, id)
	if m.ID == 0 {
		return fiber.NewError(fiber.StatusNotFound, "Not found")
	}
	if !user.MayMergeAccounts(myid, m.User1, m.User2) {
		return fiber.NewError(fiber.StatusForbidden, user.MayNotMergeMessage(myid))
	}
	if err := openOrRefuse(m); err != nil {
		return err
	}
	if m.Agreed == nil || m.Referred == nil || m.Keepuser == nil {
		return fiber.NewError(fiber.StatusConflict, msgNotReferred)
	}

	if combine {
		// Combining is a direct merge, so it follows that rule. Keeping them apart is open to anyone
		// who may merge them.
		if ok, why := user.MayStartMerge(myid, m.User1, m.User2); !ok {
			return fiber.NewError(fiber.StatusForbidden, why)
		}
		keep := *m.Keepuser
		other := otherAccount(m, keep)
		if err := mayMerge(db, m, myid, keep, other); err != nil {
			return err
		}
		if err := mergeOffer(db, m, keep, other, myid, "referred IS NOT NULL AND keepuser = ?", keep); err != nil {
			return err
		}
		return c.JSON(fiber.Map{"ret": 0, "status": "Success"})
	}

	res := closeReferred(db, m.User1, m.User2)
	if res.Error != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to record the answer")
	}
	if res.RowsAffected == 0 {
		// Somebody else answered at the same moment.
		if err := openOrRefuse(loadOffer(db, m.ID)); err != nil {
			return err
		}
		return fiber.NewError(fiber.StatusConflict, msgNotReferred)
	}
	dealtWith(db, m.User1, m.User2)
	return c.JSON(fiber.Map{"ret": 0, "status": "Success"})
}

// mergeOffer merges other into keep and marks the offer accepted, in one transaction. by is whose word
// it is, for the log. The offer is claimed only while it is still open and still meets cond, so a no,
// or a second yes, that arrives at the same moment either comes first and stops the merge, or finds
// it done.
func mergeOffer(db *gorm.DB, m offerRow, keep, other, by uint64, cond string, condArg interface{}) error {
	var discardedEmail string
	db.Table("users_emails").Select("COALESCE(email, '')").Where("userid = ?", other).
		Order("preferred DESC").Limit(1).Scan(&discardedEmail)

	err := user.MergeUsersTxClaiming(db, other, keep, by, func(tx *gorm.DB) error {
		res := openOffer(tx, m.ID).Where("agreed IS NOT NULL").Where(cond, condArg).Update("accepted", gorm.Expr("NOW()"))
		if res.Error != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "Failed to record the answer")
		}
		if res.RowsAffected != 1 {
			now := loadOffer(db, m.ID)
			if err := openOrRefuse(now); err != nil {
				return err
			}
			return fiber.NewError(fiber.StatusConflict, msgNotDue)
		}
		return nil
	})
	if err != nil {
		return err
	}

	if qerr := queue.QueueTask(queue.TaskEmailMergeDone, map[string]interface{}{
		"merge_id":        m.ID,
		"kept":            keep,
		"discarded_email": discardedEmail,
	}); qerr != nil {
		log.Printf("Failed to queue merge done email for merge %d: %v", m.ID, qerr)
	}
	return nil
}

// askTheOtherAccount queues the email that asks the other account whether it agrees. When the
// first yes came from an old link we do not know which account that was, so both are asked.
func askTheOtherAccount(tx *gorm.DB, m offerRow, you uint64) error {
	to := []uint64{m.User1, m.User2}
	if you != 0 {
		to = []uint64{otherAccount(m, you)}
	}
	return QueueTaskTx(tx, queue.TaskEmailMergeCheck, map[string]interface{}{
		"merge_id": m.ID,
		"to":       to,
		"asker":    you,
	})
}

// DeleteMerge handles DELETE /merge - mod marks related users as notified.
//
// @Summary Delete merge / mark related notified
// @Tags merge
// @Produce json
// @Param user1 query integer true "User 1 ID"
// @Param user2 query integer true "User 2 ID"
// @Security BearerAuth
// @Success 200 {object} map[string]interface{}
// @Router /api/merge [delete]
func DeleteMerge(c *fiber.Ctx) error {
	myid := user.WhoAmI(c)
	if myid == 0 {
		return fiber.NewError(fiber.StatusUnauthorized, "Not logged in")
	}

	if !auth.IsSystemMod(myid) {
		return fiber.NewError(fiber.StatusForbidden, "Permission denied")
	}

	type DeleteRequest struct {
		User1 uint64 `json:"user1"`
		User2 uint64 `json:"user2"`
	}

	var req DeleteRequest
	if strings.Contains(c.Get("Content-Type"), "application/json") {
		c.BodyParser(&req)
	}
	if req.User1 == 0 {
		req.User1, _ = strconv.ParseUint(c.FormValue("user1", c.Query("user1", "0")), 10, 64)
	}
	if req.User2 == 0 {
		req.User2, _ = strconv.ParseUint(c.FormValue("user2", c.Query("user2", "0")), 10, 64)
	}

	if req.User1 == 0 || req.User2 == 0 {
		return fiber.NewError(fiber.StatusBadRequest, "Invalid parameters")
	}

	db := database.DBConn

	// Ignoring a pair that waits for a decision is a decision, to keep them separate. Hiding the pair without
	// closing the offer would leave it with nobody able to settle it.
	if user.MayMergeAccounts(myid, req.User1, req.User2) {
		closeReferred(db, req.User1, req.User2)
	} else {
		var waiting int64
		referredOffers(db, req.User1, req.User2).Count(&waiting)
		if waiting > 0 {
			return fiber.NewError(fiber.StatusForbidden, user.MayNotMergeMessage(myid))
		}
	}
	dealtWith(db, req.User1, req.User2)

	return c.JSON(fiber.Map{"ret": 0, "status": "Success"})
}
