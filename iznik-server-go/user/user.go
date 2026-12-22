package user

import (
	"crypto/rand"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"math"
	"math/big"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/freegle/iznik-server-go/auth"
	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/emailhygiene"
	"github.com/freegle/iznik-server-go/location"
	"github.com/freegle/iznik-server-go/lockdown"
	log2 "github.com/freegle/iznik-server-go/log"
	"github.com/freegle/iznik-server-go/queue"
	"github.com/freegle/iznik-server-go/reachqueue"
	"github.com/freegle/iznik-server-go/roadblur"
	sentrylogpackage "github.com/freegle/iznik-server-go/sentrylog"
	"github.com/freegle/iznik-server-go/sso"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/go-sql-driver/mysql"
	"github.com/gofiber/fiber/v2"
	"github.com/golang-jwt/jwt/v4"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/plugin/dbresolver"
)

type Aboutme struct {
	Text      string    `json:"text"`
	Timestamp time.Time `json:"timestamp"`
}

type User struct {
	ID                  uint64      `json:"id" gorm:"primary_key"`
	Firstname           *string     `json:"firstname"`
	Lastname            *string     `json:"lastname"`
	Fullname            *string     `json:"fullname"`
	Displayname         string      `json:"displayname" gorm:"-"`
	Profile             UserProfile `json:"profile" gorm:"-"`
	Lastaccess          time.Time   `json:"lastaccess"`
	Info                UserInfo    `json:"info" gorm:"-"`
	Supporter           bool        `json:"supporter" gorm:"-"`
	Donated             *time.Time  `json:"donated" gorm:"-"`
	DonatedType         *string     `json:"donatedtype" gorm:"-"`
	Donor               bool        `json:"donor,omitempty" gorm:"-"`
	NoDonationAsks      bool        `json:"nodonationasks,omitempty" gorm:"-"`
	NoDonationAsksUntil *string     `json:"nodonationasksuntil,omitempty" gorm:"-"`
	Comments            []Comment   `json:"comments,omitempty" gorm:"-"`
	Spammer             interface{} `json:"spammer" gorm:"-"`
	Showmod             bool        `json:"showmod" gorm:"-"`
	Lat                 float32     `json:"lat" gorm:"-"` // Exact for logged in user, approx for others.
	Lng                 float32     `json:"lng" gorm:"-"`
	Aboutme             Aboutme     `json:"aboutme" gorm:"-"`
	Added               time.Time   `json:"added"`
	ExpectedReplies     int         `json:"expectedreplies" gorm:"-"`
	ExpectedChats       []uint64    `json:"expectedchats" gorm:"-"`
	// No gorm:"->" — user/auth.go GetLoveJunkUser writes this column via
	// db.Create(&ljuser) when first creating an LJ-linked user; making it
	// read-only would silently drop the value and cause a fresh user to be
	// created on every LJ call (TestCreateChatMessageLoveJunk regression).
	Ljuserid        *uint64          `json:"ljuserid,omitempty"`
	Deleted         *time.Time       `json:"deleted"`
	Forgotten       *time.Time       `json:"forgotten"`
	Lastlocation    *uint64          `json:"lastlocation"`
	Privateposition *PrivatePosition `json:"privateposition,omitempty" gorm:"-"`

	// Only returned for logged-in user.
	Email              string               `json:"email" gorm:"-"`
	Emails             []UserEmail          `json:"emails" gorm:"-"`
	MessageHistory     []UserMessageHistory `json:"messagehistory,omitempty" gorm:"-"`
	Systemrole         string               `json:"systemrole"`
	Settings           json.RawMessage      `json:"settings"` // This is JSON stored in the DB as a string.
	Relevantallowed    bool                 `json:"relevantallowed"`
	Newslettersallowed bool                 `json:"newslettersallowed"`
	Bouncing           bool                 `json:"bouncing"`
	Bouncereason       *string              `json:"bouncereason,omitempty" gorm:"-"`
	Bounceat           *string              `json:"bounceat,omitempty" gorm:"-"`
	Trustlevel         *string              `json:"trustlevel"`
	Marketingconsent   bool                 `json:"marketingconsent"`
	Source             *string              `json:"source"`
	Modmails           uint64               `json:"modmails" gorm:"-"`
	Suspectreason      *string              `json:"suspectreason,omitempty" gorm:"-"`
	Locationchanges    *int                 `json:"locationchanges,omitempty" gorm:"-"`
	Chatmodstatus      *string              `json:"chatmodstatus,omitempty" gorm:"->"`
	Newsfeedmodstatus  *string              `json:"newsfeedmodstatus,omitempty" gorm:"->"`
	Tnuserid           *uint64              `json:"tnuserid,omitempty" gorm:"->"`
	Lastpush           *time.Time           `json:"lastpush,omitempty" gorm:"-"`
	Donations          []UserDonation       `json:"donations,omitempty" gorm:"-"`
	Giftaid            *UserGiftAid         `json:"giftaid,omitempty" gorm:"-"`
	Loginlink          string               `json:"loginlink,omitempty" gorm:"-"`
	Engagement         *string              `json:"engagement" gorm:"->"`

	// A member's email frequency, events/volunteering opt-in, posting status and ban are
	// site-wide attributes on users now, not per-community memberships rows.
	Emailfrequency      int        `json:"emailfrequency"`
	Eventsallowed       bool       `json:"eventsallowed"`
	Volunteeringallowed bool       `json:"volunteeringallowed"`
	Postingstatus       *string    `json:"postingstatus,omitempty"`
	Banned              *time.Time `json:"banned,omitempty"`
	Bannedby            *uint64    `json:"bannedby,omitempty"`
	Welcomed            *time.Time `json:"welcomed,omitempty"`
	Reviewrequestedat   *time.Time `json:"reviewrequestedat,omitempty"`
	Reviewreason        *string    `json:"reviewreason,omitempty"`
	Reviewedat          *time.Time `json:"reviewedat,omitempty"`
	Modconfigid         *uint64    `json:"modconfigid,omitempty"`

	// Set when the name, photo and about-me were withheld (see hideTNIdentityFromAnonymous),
	// so a client that cached this copy before logging in knows to fetch it again.
	Redacted bool `json:"redacted,omitempty" gorm:"-"`
}

type UserGiftAid struct {
	ID        uint64    `json:"id"`
	Userid    uint64    `json:"userid"`
	Timestamp time.Time `json:"timestamp"`
	Period    string    `json:"period"`
}

type UserDonation struct {
	ID              uint64    `json:"id"`
	Userid          *uint64   `json:"userid"`
	Timestamp       time.Time `json:"timestamp"`
	GrossAmount     float64   `json:"GrossAmount"`
	Source          string    `json:"source"`
	TransactionType *string   `json:"TransactionType"`
	Giftaidconsent  bool      `json:"giftaidconsent"`
}

type Tabler interface {
	TableName() string
}

func (UserProfileRecord) TableName() string {
	return "users_images"
}

type UserProfileRecord struct {
	ID           uint64 `json:"id" gorm:"primary_key"`
	Profileid    uint64
	Url          string
	Archived     int
	Useprofile   bool            `json:"-"`
	Externaluid  string          `json:"externaluid"`
	Ouruid       string          `json:"ouruid"`
	Externalmods json.RawMessage `json:"externalmods"`
}

type UserMessageHistory struct {
	ID         uint64    `json:"id"`
	Subject    string    `json:"subject"`
	Type       string    `json:"type"`
	Arrival    time.Time `json:"arrival"`
	Postdate   time.Time `json:"postdate"` // V1-parity: frontend reads msg.postdate for $recentwanted
	Collection string    `json:"collection"`
	Daysago    int       `json:"daysago"`
	Outcome    *string   `json:"outcome"`
}

type Search struct {
	ID         uint64    `json:"id" gorm:"primary_key"`
	Date       time.Time `json:"date"`
	Userid     uint64    `json:"userid"`
	Term       string    `json:"term"`
	Maxmsg     uint64    `json:"maxmsg"`
	Locationid uint64    `json:"locationid"`
}

func hideSensitiveFields(user *User, myid uint64) {
	// Hide sensitive fields for non-logged in user or different user.
	// Systemrole is not hidden — it's public information (mod/admin status)
	// and is needed by the frontend for crown icons in mod logs.
	if myid != user.ID {
		user.Relevantallowed = false
		user.Newslettersallowed = false
		user.Bouncing = false
		user.Marketingconsent = false
		user.Source = nil
		// Mod-only fields: only visible to moderators.
		if !auth.IsModerator(myid) {
			user.Settings = nil
			user.Chatmodstatus = nil
			user.Newsfeedmodstatus = nil
			user.Tnuserid = nil
			user.Ljuserid = nil
		}
	}
}

// hideTNIdentityFromAnonymous withholds a Trash Nothing member's name, photo and about-me
// from someone who is not logged in. Trash Nothing asked for this: its members never log in
// to Freegle, and their details should only be visible to other members. tnuserid must be
// read before hideSensitiveFields, which clears it for most viewers.
func hideTNIdentityFromAnonymous(user *User, myid uint64, tnuserid *uint64) {
	if myid != 0 || tnuserid == nil {
		return
	}

	user.Firstname = nil
	user.Lastname = nil
	user.Fullname = nil
	user.Displayname = "A freegler"
	user.Profile = UserProfile{}
	user.Aboutme = Aboutme{}
	user.Redacted = true
}

func GetUserByEmail(c *fiber.Ctx) error {
	email := c.Params("email")

	if email == "" {
		return fiber.NewError(fiber.StatusBadRequest, "Email parameter required")
	}

	// Looking up a user by email
	db := database.DBConn
	var userId uint64

	// Join with users table to ensure the user exists and isn't deleted
	err := db.Table("users").
		Select("users.id").
		Joins("INNER JOIN users_emails ON users_emails.userid = users.id").
		Where("users_emails.email = ? AND users.deleted IS NULL", email).
		Limit(1).
		Scan(&userId).Error

	if err != nil || userId == 0 {
		return c.JSON(fiber.Map{
			"exists": false,
		})
	}

	return c.JSON(fiber.Map{
		"exists": true,
	})
}

func GetUser(c *fiber.Ctx) error {
	modtools := c.Query("modtools") == "true"

	if c.Params("id") != "" {
		// Check if this is a comma-separated list of IDs (batch request).
		idsParam := c.Params("id")
		if strings.Contains(idsParam, ",") {
			// Batch request for multiple users.
			ids := strings.Split(idsParam, ",")
			myid := WhoAmI(c)

			if len(ids) > 30 {
				return fiber.NewError(fiber.StatusBadRequest, "Too many users requested")
			}

			users := GetUsersByIds(ids, myid, modtools)
			return c.JSON(users)
		}

		// Looking for a specific user.
		id, err := strconv.ParseUint(idsParam, 10, 64)

		if err == nil {
			myid := WhoAmI(c)

			user := GetUserById(id, myid)

			if user.ID != id {
				return fiber.NewError(fiber.StatusNotFound, "User not found")
			}

			// Capture tnuserid/ljuserid before hideSensitiveFields strips them;
			// partners and mod-or-above callers need them to match records to
			// Freegle users.
			tnuserid := user.Tnuserid
			ljuserid := user.Ljuserid

			hideSensitiveFields(&user, myid)
			enrichUserForModtools(&user, id, myid, modtools)

			isPartner := false
			partnerKey := c.Query("partner")
			if partnerKey != "" {
				if _, _, _, err := ValidatePartnerKey(database.DBConn, partnerKey); err == nil {
					isPartner = true
				}
			}

			if !isPartner {
				hideTNIdentityFromAnonymous(&user, myid, tnuserid)
			}

			// Mod-or-above callers (Moderator/Support/Admin systemrole) get
			// tnuserid/ljuserid restored even when not a mod of a shared group
			// with the target. authMiddleware sets c.Locals("userRole") only
			// AFTER c.Next() (so it can overlap the auth query with the handler
			// via goroutine), so we have to check the caller's role here.
			// Skip the systemrole lookup when there's nothing to restore or
			// when this is a self-fetch (hideSensitiveFields didn't strip).
			if (tnuserid != nil || ljuserid != nil) && myid > 0 && myid != id && auth.IsModerator(myid) {
				user.Tnuserid = tnuserid
				user.Ljuserid = ljuserid
			}

			// Partners (e.g. Trash Nothing) can see the internal @users.ilovefreegle.org
			// email for a user so they can match their records to Freegle users.
			// External emails are not returned to protect user privacy.
			// GetOrCreateInternalEmail ensures a correctly-formatted address exists
			// even for users whose only stored internal email has the wrong user ID
			// (e.g. after a merge), and creates one if none exists at all.
			if isPartner {
				user.Email = GetOrCreateInternalEmail(database.DBConn, id)
				user.Tnuserid = tnuserid
				user.Ljuserid = ljuserid
			}

			return c.JSON(user)
		}

		return fiber.NewError(fiber.StatusBadRequest, "Invalid user ID")
	} else {
		// Looking for the currently logged-in user as authenticated by the Authorization header JWT (if present).
		id := WhoAmI(c)

		if id > 0 {
			// We want to get information in parallel.
			var wg sync.WaitGroup
			var user User
			var latlng utils.LatLng
			var emails []UserEmail

			wg.Add(1)
			go func() {
				defer wg.Done()
				user = GetUserById(id, id)
			}()

			wg.Add(1)
			go func() {
				defer wg.Done()
				latlng = GetLatLng(id)
			}()

			wg.Add(1)
			go func() {
				defer wg.Done()
				emails = getEmails(id)
			}()

			// Now wait for these parallel requests to complete.
			wg.Wait()
			user.Lat = latlng.Lat
			user.Lng = latlng.Lng
			user.Emails = emails

			if len(emails) > 0 {
				// First email is preferred (by construction) or best guess.
				//
				// Find first email that is not ourDomain
				for _, email := range emails {
					if user.Email == "" && utils.OurDomain(email.Email) == 0 {
						user.Email = email.Email
					}
				}
			}

			if user.Settings == nil {
				user.Settings = json.RawMessage("{}")
			}

			if user.ID == id {
				return c.JSON(user)
			}
		}

		return fiber.NewError(fiber.StatusNotFound, "Not logged in")
	}
}

func GetExpectedReplies(id uint64) []uint64 {
	var expectedReplies []uint64

	db := database.DBConn

	start := time.Now().AddDate(0, 0, -utils.CHAT_ACTIVE_LIMIT).Format("2006-01-02")
	db.Table("users_expected").
		Select("DISTINCT(chatid)").
		Joins("INNER JOIN users ON users.id = users_expected.expectee").
		Joins("INNER JOIN chat_messages ON chat_messages.id = users_expected.chatmsgid").
		Where("expectee = ? AND chat_messages.date >= ? AND replyexpected = 1 AND replyreceived = 0 AND TIMESTAMPDIFF(MINUTE, chat_messages.date, users.lastaccess) >= ?",
			id, start, utils.CHAT_REPLY_GRACE).
		Pluck("chatid", &expectedReplies)

	return expectedReplies
}

// inventNameAttempts bounds the retries when the generated name is one we
// cannot keep. Each attempt is independent, so a handful is plenty.
const inventNameAttempts = 10

// usableInventedName reports whether a candidate is one we can store as a
// user's fullname.
//
// The isSuspiciousName check is the important one, and it is not paranoia:
// SanitizeDisplayName rewrites a suspicious name back to "A freegler" on
// every read, but InventName is only reached when the stored fullname *is*
// "A freegler". So storing a suspicious name is a one-way trap — the user
// displays as "A freegler" forever and we never invent again.
//
// Both sources can produce one. Role addresses (info@, support@, admin@) are
// common, and a trigram-generated word lands on an authority word like "team"
// or "update" often enough to have failed CI.
func usableInventedName(name string) bool {
	return name != "" && name != "A freegler" && !isSuspiciousName(name)
}

// InventName derives a display name from the user's email address and stores it
// as the user's fullname. Returns the invented name, or "A freegler"
// if no usable email is found.
func InventName(db *gorm.DB, id uint64) string {
	// Try the email local part first (V1 parity: use real email when it's clean).
	var email string
	db.Table("users_emails").Select("email").Where("userid = ?", id).Order("preferred DESC, id ASC").Limit(1).Scan(&email)

	var name string
	if at := strings.Index(email, "@"); at > 0 {
		name = utils.TidyName(email[:at])
	}

	// Fall back to a trigram-generated name when the email local part is
	// unusable, retrying until we get one we can actually keep.
	if !usableInventedName(name) {
		name = ""
		for i := 0; i < inventNameAttempts; i++ {
			if candidate := utils.GenerateName(); usableInventedName(candidate) {
				name = candidate
				break
			}
		}
	}

	if name == "" {
		return "A freegler"
	}

	// Store so subsequent reads return the correct name.
	// Also overwrites legacy bad names: "A freegler", FBUser*, and 32-char Yahoo hex strings.
	db.Table("users").Where("id = ? AND (fullname IS NULL OR fullname = '' OR fullname = 'A freegler' OR fullname LIKE 'FBUser%' OR (CHAR_LENGTH(fullname) = 32 AND fullname REGEXP '[A-Za-z].*[0-9]|[0-9].*[A-Za-z]'))", id).
		Updates(map[string]interface{}{"fullname": name, "inventedname": gorm.Expr("1")})

	return name
}

func GetUserMessageHistory(userid uint64) []UserMessageHistory {
	db := database.DBConn

	var history []UserMessageHistory
	// A message now has one location and one moderation state of its own, not
	// one per group, so there is no fan-out to guard against here any more
	// (this used to join messages_groups; see Discourse #9672 and #9851).
	db.Table("messages m").
		Select("m.id, m.subject, m.type, "+
			"COALESCE((SELECT MAX(mp.date) FROM messages_postings mp WHERE mp.msgid = m.id), m.arrival) AS arrival, "+
			"m.collection, "+
			"(SELECT outcome FROM messages_outcomes WHERE messages_outcomes.msgid = m.id ORDER BY timestamp DESC LIMIT 1) AS outcome").
		Where("m.fromuser = ? AND m.deleted IS NULL AND m.collection IN (?, ?)",
			userid, utils.COLLECTION_APPROVED, utils.COLLECTION_PENDING).
		Order("arrival DESC").
		Scan(&history)

	now := time.Now()
	for ix, h := range history {
		history[ix].Daysago = int(now.Sub(h.Arrival).Hours() / 24)
		history[ix].Postdate = h.Arrival
	}

	return history
}

// ApplySettingsDefaultsToJSON applies V1-parity defaults to a raw settings JSON
// blob and returns the updated blob.  It is safe to call on any GET response path
// because it never persists to the database.  Callers outside this package (e.g.
// GetSession) use this to avoid the V1/V2 parity gap where absent keys render as
// undefined in the frontend rather than their implicit true/4/12 defaults.
func ApplySettingsDefaultsToJSON(settings json.RawMessage, systemrole string) json.RawMessage {
	if len(settings) == 0 {
		return settings
	}

	var m map[string]interface{}
	if err := json.Unmarshal(settings, &m); err != nil {
		return settings
	}
	// The JSON literal null unmarshals without error and leaves the map nil. Writing a default into a nil
	// map panics, so settings stored as null are returned as they are, like empty settings above.
	if m == nil {
		return settings
	}

	changed := false

	if _, ok := m["notificationmails"]; !ok {
		m["notificationmails"] = true
		changed = true
	}
	if _, ok := m["engagement"]; !ok {
		m["engagement"] = true
		changed = true
	}

	// settings.notifications is a nested object; create it when absent.
	// Inject per-key defaults for any key absent from that sub-object.
	{
		var notifs map[string]interface{}
		if raw, ok := m["notifications"]; ok {
			notifs, _ = raw.(map[string]interface{})
		}
		if notifs == nil {
			notifs = make(map[string]interface{})
		}
		notifChanged := false
		if _, ok := notifs["dailypostspush"]; !ok {
			notifs["dailypostspush"] = true
			notifChanged = true
		}
		if notifChanged {
			m["notifications"] = notifs
			changed = true
		}
	}

	// Mod-specific defaults only for users with a moderator+ systemrole.
	// Injecting these for regular users caused settings contamination when
	// the frontend echoed the full settings blob back via PATCH.
	isMod := systemrole == utils.SYSTEMROLE_MODERATOR ||
		systemrole == utils.SYSTEMROLE_SUPPORT ||
		systemrole == utils.SYSTEMROLE_ADMIN
	if isMod {
		if _, ok := m["modnotifs"]; !ok {
			m["modnotifs"] = 4
			changed = true
		}
		if _, ok := m["backupmodnotifs"]; !ok {
			m["backupmodnotifs"] = 12
			changed = true
		}
	}

	if changed {
		if b, err := json.Marshal(m); err == nil {
			return b
		}
	}
	return settings
}

// applySettingsDefaults applies V1-parity defaults for settings fields that may
// be absent from the JSON stored in the database. V1 (User.php) applies these
// defaults on read: notificationmails=true, engagement=true, modnotifs=4,
// backupmodnotifs=12.
func applySettingsDefaults(user *User) {
	user.Settings = ApplySettingsDefaultsToJSON(user.Settings, user.Systemrole)
}

func GetUserById(id uint64, myid uint64) User {
	db := database.DBConn

	var user User
	var info UserInfo
	var aboutme Aboutme
	var profileRecord UserProfileRecord
	var expectedReplies []uint64

	isMod := auth.IsModerator(myid)

	type spamRow struct {
		ID         uint64    `gorm:"column:id"`
		Userid     uint64    `gorm:"column:userid"`
		Byuserid   *uint64   `gorm:"column:byuserid"`
		Collection string    `gorm:"column:collection"`
		Reason     *string   `gorm:"column:reason"`
		Added      time.Time `gorm:"column:added"`
	}
	var spam spamRow
	var spamFound bool

	var wg sync.WaitGroup

	wg.Add(1)
	go func() {
		defer wg.Done()

		// Settings are needed for modtools toggles (notificationmails etc.).
		// Return for self, or for mods viewing other users.
		//
		// Whether
		// "settings, " is included is the only toggle - 2 possible rendered
		// forms, both proven by the retired ormharness (shapes.json /
		// TestTier3Shapes_e0558c2c039d, removed in d22ba1d6c).
		selectCols := "users.id, firstname, lastname, fullname, lastaccess, users.added, systemrole, relevantallowed, newslettersallowed, marketingconsent, trustlevel, bouncing, deleted, forgotten, source, engagement, " +
			"chatmodstatus, newsfeedmodstatus, tnuserid, ljuserid, "
		if id == myid || isMod {
			selectCols += "settings, "
		}
		if isMod {
			// Moderation-only card fields for GET /modtools/members/:id -
			// never returned to a non-mod viewing someone else's profile.
			selectCols += "postingstatus, banned, bannedby, welcomed, reviewrequestedat, reviewreason, reviewedat, emailfrequency, eventsallowed, volunteeringallowed, modconfigid, "
		}
		selectCols += "CASE WHEN systemrole IN (?, ?, ?) AND JSON_EXTRACT(users.settings, '$.showmod') IS NULL THEN 1 ELSE JSON_EXTRACT(users.settings, '$.showmod') END AS showmod"

		// Find, not First: First unconditionally adds an implicit "ORDER
		// BY <primary key>" + LIMIT 1 and raises ErrRecordNotFound, but
		// this is a Table()-only query with no registered Model, so
		// Schema stays nil and resolving that ORDER BY's primary key
		// column fails outright with "model value required" (gorm's
		// statement.go, the clause.Column PrimaryKey case). See
		// group/group.go's GetGroup (site 2811b4d3acf7) for the
		// established fix: Find() never adds those clauses, so the
		// caller checks RowsAffected instead of comparing the error to
		// ErrRecordNotFound.
		tx := db.Table("users").
			Select(selectCols, utils.SYSTEMROLE_MODERATOR, utils.SYSTEMROLE_SUPPORT, utils.SYSTEMROLE_ADMIN).
			Where("users.id = ?", id).
			Find(&user)

		if tx.RowsAffected > 0 {
			if user.Deleted == nil || isMod {
				// Show real name for active users, and also for deleted
				// users when viewed by a moderator.
				if user.Fullname != nil {
					user.Displayname = *user.Fullname
				} else {
					user.Displayname = ""

					if user.Firstname != nil {
						user.Displayname += *user.Firstname

						if user.Lastname != nil {
							user.Displayname += " " + *user.Lastname
						}
					} else if user.Lastname != nil {
						user.Displayname = *user.Lastname
					}
				}

				user.Displayname = utils.TidyName(user.Displayname)

				// if display name resolved to "A freegler" (empty or
				// explicitly set), invent a name from the user's email address and
				// store it so subsequent reads return a real name.
				if user.Displayname == "A freegler" {
					user.Displayname = InventName(db, id)
				}

				// Rewrite misleading/fraudulent names for non-mods on display
				// (Discourse #9587). Stored fullname is untouched. Moderators
				// are a national pool (users.systemrole), so this is a pure
				// systemrole check with no membership lookup.
				isExempt := IsExemptBySystemrole(user.Systemrole)
				if !isExempt && isSuspiciousName(user.Displayname) {
					// Only now worth the lookup: Freegle's own mailboxes keep names
					// like "Freegle Support".
					isExempt = IsOfficialFreegleUser(db, id)
				}
				user.Displayname = SanitizeDisplayName(user.Displayname, isExempt)
			} else {
				// Censor name for deleted user when viewed by non-mod.
				user.Displayname = "Deleted User #" + strconv.FormatUint(id, 10)
				user.Firstname = nil
				user.Lastname = nil
			}
		}
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		profileRecord = GetProfileRecord(id)
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		info = GetUserInfo(id, myid)
	}()

	// We return the approximate location of the user.
	var lat, lng float64

	wg.Add(1)
	go func() {
		defer wg.Done()
		latlng := GetLatLng(id)

		if (latlng.Lat != 0) || (latlng.Lng != 0) {
			lat, lng = roadblur.RoadBlur((float64)(latlng.Lat), (float64)(latlng.Lng), utils.BLUR_USER)
		}
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		db.Table("users_aboutme").Where("userid = ?", id).Order("timestamp DESC").Limit(1).Scan(&aboutme)
	}()

	var supporter struct {
		Supporter      bool       `json:"supporter"`
		Donated        *time.Time `json:"donated"`
		DonatedType    *string    `json:"donatedtype"`
		NoDonationAsks bool       `json:"nodonationasks"`
		Until          *string    `json:"-"`
	}

	wg.Add(1)
	go func() {
		// Get whether they are a supporter - a mod, someone who has donated, or someone who has volunteered.
		// Also get whether they have ever donated - that's used for our own user.
		defer wg.Done()
		start := time.Now().AddDate(0, 0, -utils.SUPPORTER_PERIOD).Format("2006-01-02")

		db.Table("users").
			Select("(CASE WHEN "+
				"((users.systemrole != ? OR "+
				"EXISTS(SELECT id FROM users_donations WHERE userid = ? AND users_donations.timestamp >= ?) OR "+
				"EXISTS(SELECT id FROM microactions WHERE userid = ? AND microactions.timestamp >= ?)) AND "+
				"(CASE WHEN JSON_EXTRACT(users.settings, '$.hidesupporter') IS NULL THEN 0 ELSE JSON_EXTRACT(users.settings, '$.hidesupporter') END) = 0) "+
				"THEN 1 ELSE 0 END) "+
				"AS supporter, "+
				"(SELECT MAX(timestamp) FROM users_donations WHERE userid = ?) AS donated, "+
				"(SELECT type FROM users_donations WHERE userid = ? ORDER BY timestamp DESC LIMIT 1) AS donatedtype, "+
				"COALESCE(JSON_EXTRACT(users.settings, '$.nodonationasks') = CAST('true' AS JSON), 0) AS no_donation_asks, "+
				"JSON_UNQUOTE(JSON_EXTRACT(users.settings, '$.nodonationasksuntil')) AS until",
				utils.SYSTEMROLE_USER, id, start, id, start, id, id).
			Where("users.id = ?", id).
			Scan(&supporter)
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		expectedReplies = GetExpectedReplies(id)
	}()

	wg.Add(1)
	go func() {
		defer wg.Done()
		var rows []spamRow
		db.Table("spam_users").Select("id, userid, byuserid, collection, reason, added").
			Where("userid = ?", id).Order("id ASC").Limit(1).Scan(&rows)
		if len(rows) > 0 {
			spam = rows[0]
			spamFound = true
		}
	}()

	wg.Wait()

	if user.Deleted == nil && profileRecord.Useprofile {
		ProfileSetPath(profileRecord.Profileid, profileRecord.Url, profileRecord.Externaluid, profileRecord.Externalmods, profileRecord.Archived, &user.Profile)
	}

	user.Lat = (float32)(lat)
	user.Lng = (float32)(lng)

	user.Info = info

	if user.Deleted == nil {
		user.Aboutme = aboutme
	}

	user.Supporter = supporter.Supporter

	// V1 parity (User::getPublicSpammer): mods see rich spam_users object so ModSpammer.vue
	// can show "Unconfirmed Spammer" etc. Non-mods see bool TRUE only for confirmed Spammer
	// collection — PendingAdd must not leak to regular users.
	if spamFound {
		if isMod {
			obj := map[string]interface{}{
				"id":         spam.ID,
				"userid":     spam.Userid,
				"byuserid":   spam.Byuserid,
				"collection": spam.Collection,
				"reason":     spam.Reason,
				"added":      spam.Added,
			}
			user.Spammer = obj
		} else if spam.Collection == utils.SPAM_COLLECTION_SPAMMER {
			user.Spammer = true
		} else {
			user.Spammer = false
		}
	} else {
		user.Spammer = false
	}

	// Apply V1-parity defaults for settings fields that may be absent from the JSON.
	applySettingsDefaults(&user)

	if id == myid {
		// We can see our own donor status.
		user.Donated = supporter.Donated
		user.DonatedType = supporter.DonatedType
	}

	if id == myid || auth.IsAdminOrSupport(myid) {
		// Whether they have ever donated, and whether they have turned donation requests off, so
		// support can show that switch. Only yes/no: the donations stay behind PERM_GIFTAID, and
		// Admin/Support who do not moderate the member's groups do not get the full settings.
		user.Donor = supporter.Donated != nil
		// A lapsed opt-out reads as off; the date says when a running one ends.
		user.NoDonationAsks = DonationAsksPaused(supporter.NoDonationAsks, supporter.Until, time.Now())
		if user.NoDonationAsks && supporter.Until != nil && *supporter.Until != "null" {
			user.NoDonationAsksUntil = supporter.Until
		}
	}

	if user.Deleted == nil {
		user.ExpectedReplies = len(expectedReplies)
		user.ExpectedChats = expectedReplies
	}

	// Fetch most recent bounce reason for bouncing users.
	if user.Bouncing {
		type BounceInfo struct {
			Reason string `gorm:"column:reason"`
			Date   string `gorm:"column:date"`
		}
		var bi BounceInfo
		db.Table("bounces_emails be").
			Select("be.reason, be.date").
			Joins("INNER JOIN users_emails ue ON ue.id = be.emailid").
			Where("ue.userid = ?", id).
			Order("be.id DESC").
			Limit(1).
			Scan(&bi)
		if bi.Date != "" {
			user.Bouncereason = &bi.Reason
			user.Bounceat = &bi.Date
		}
	}

	return user
}

// GetUsersByIds fetches multiple users in parallel by their IDs.
func GetUsersByIds(ids []string, myid uint64, modtools bool) []User {
	var mu sync.Mutex
	users := []User{}

	var wg sync.WaitGroup
	wg.Add(len(ids))

	for _, idStr := range ids {
		go func(idStr string) {
			defer wg.Done()

			id, err := strconv.ParseUint(idStr, 10, 64)
			if err != nil {
				return
			}

			user := GetUserById(id, myid)
			tnuserid := user.Tnuserid
			hideSensitiveFields(&user, myid)
			hideTNIdentityFromAnonymous(&user, myid, tnuserid)

			if user.ID == id {
				mu.Lock()
				users = append(users, user)
				mu.Unlock()
			}
		}(idStr)
	}

	wg.Wait()

	// Enrich each user with modtools data (emails, etc.) and fetch
	// comments in a single batch.
	if modtools && myid > 0 && len(users) > 0 {
		for i := range users {
			enrichUserForModtools(&users[i], users[i].ID, myid, modtools)
		}

		userids := make([]uint64, len(users))
		for i, u := range users {
			userids[i] = u.ID
		}
		comments := GetComments(userids, myid)
		for i := range users {
			if c, ok := comments[users[i].ID]; ok {
				users[i].Comments = c
			}
		}
	}

	return users
}

func GetProfileRecord(id uint64) UserProfileRecord {
	db := database.DBConn
	var profile UserProfileRecord

	db.Table("users_images ui").
		Select("ui.id AS profileid, ui.url AS url, ui.archived, ui.externaluid, ui.externalmods, CASE WHEN JSON_EXTRACT(settings, '$.useprofile') IS NULL THEN 1 ELSE JSON_EXTRACT(settings, '$.useprofile') END AS useprofile").
		Joins("INNER JOIN users ON users.id = ui.userid").
		Where("userid = ?", id).
		Order("ui.id DESC").
		Limit(1).
		Scan(&profile)

	return profile
}

func GetLatLng(id uint64) utils.LatLng {
	var ret utils.LatLng

	ret.Lat = 0
	ret.Lng = 0

	db := database.DBConn

	type userLoc struct {
		ID      uint64 `gorm:"primary_key"`
		Mylat   float32
		Mylng   float32
		Lastlat float32
		Lastlng float32
	}

	var ul, ulmsg userLoc

	// We look for the location in the following descending order:
	// - mylocation in settings, which we need to decode - except for a Trash Nothing
	//   member, whose location TN is the master for and whose mylocation is stale V1 data
	// - lastlocation in user
	// - last message posted, which has its own location
	//
	// Tests show that the first query is fast to fetch, whereas the others are less so.  The first will handle
	// a user with a known location, so it's a good mainline case to keep fast.
	// If it doesn't give us what we need them , then fetch the others in parallel.
	db.Table("users").
		Select("users.id, locations.lat AS lastlat, locations.lng as lastlng, "+
			"CASE WHEN users.tnuserid IS NULL THEN CAST(JSON_EXTRACT(JSON_EXTRACT(settings, '$.mylocation'), '$.lat') AS DECIMAL(10,6)) END AS mylat,"+
			"CASE WHEN users.tnuserid IS NULL THEN CAST(JSON_EXTRACT(JSON_EXTRACT(settings, '$.mylocation'), '$.lng') AS DECIMAL(10,6)) END as mylng").
		Joins("LEFT JOIN locations ON locations.id = users.lastlocation").
		Joins("LEFT JOIN spam_users ON spam_users.userid = users.id").
		Where("users.id = ?", id).
		Scan(&ul)

	if ul.Mylng != 0 || ul.Mylat != 0 {
		ret.Lat = ul.Mylat
		ret.Lng = ul.Mylng
	} else {
		var wg sync.WaitGroup

		wg.Add(1)
		go func() {
			defer wg.Done()
			db.Table("locations").
				Select("messages.fromuser AS id, locations.lat AS lastlat, locations.lng AS lastlng").
				Joins("INNER JOIN messages ON messages.locationid = locations.id").
				Where("messages.fromuser = ?", id).
				Order("arrival DESC").
				Limit(1).
				Scan(&ulmsg)
		}()

		wg.Wait()

		if ul.Lastlat != 0 || ul.Lastlng != 0 {
			ret.Lat = ul.Lastlat
			ret.Lng = ul.Lastlng
		} else if ulmsg.Lastlat != 0 || ulmsg.Lastlng != 0 {
			ret.Lat = ulmsg.Lastlat
			ret.Lng = ulmsg.Lastlng
		}
	}

	return ret
}

func GetSearchesForUser(c *fiber.Ctx) error {
	db := database.DBConn
	myid := WhoAmI(c)

	if c.Params("id") != "" {
		id, err := strconv.ParseUint(c.Params("id"), 10, 64)

		if err == nil && id == myid {
			var searches []Search

			// Show the last few.  Slightly hacky search to make sure we show the most recent searches.
			// The derived table goes
			// through .Table(expr, args...): Table() takes the raw-expression
			// path whenever the name contains a space or backtick (chainable_api.go),
			// so a parenthesised subquery with its own bind renders verbatim rather
			// than being (mis)quoted as an identifier.
			db.Table("(SELECT * FROM users_searches WHERE userid = ? AND deleted = 0 ORDER BY id desc LIMIT 100) t", id).
				Select("*").
				Group("t.term").
				Order("t.id DESC").
				Limit(10).
				Find(&searches)

			if searches == nil {
				searches = make([]Search, 0)
			}

			return c.JSON(searches)
		}
	}

	return fiber.NewError(fiber.StatusNotFound, "User not found")
}

// DeleteUserSearch soft-deletes a user search by setting deleted=1.
// The user can only delete their own searches, or admin/support can delete any.
//
// @Summary Delete a user search
// @Tags usersearch
// @Produce json
// @Param id query integer true "Search ID"
// @Security BearerAuth
// @Success 200 {object} map[string]interface{}
// @Router /api/usersearch [delete]
func DeleteUserSearch(c *fiber.Ctx) error {
	myid := WhoAmI(c)
	if myid == 0 {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"ret": 1, "status": "Not logged in"})
	}

	// Try JSON body first (frontend sends DELETE with JSON body), fall back to query param.
	var id uint64
	var req struct {
		ID uint64 `json:"id"`
	}
	if err := c.BodyParser(&req); err == nil && req.ID > 0 {
		id = req.ID
	} else {
		parsed, err := strconv.ParseUint(c.Query("id"), 10, 64)
		if err != nil || parsed == 0 {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"ret": 2, "status": "Invalid id"})
		}
		id = parsed
	}

	db := database.DBConn

	// Check ownership.
	var search Search
	if err := db.Table("users_searches").Where("id = ?", id).Scan(&search).Error; err != nil || search.ID == 0 {
		return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"ret": 2, "status": "Permission denied"})
	}

	if search.Userid != myid {
		// Check if admin/support.
		if !auth.IsAdminOrSupport(myid) {
			return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"ret": 2, "status": "Permission denied"})
		}
	}

	// Soft-delete: mark all searches with the same userid and term as deleted.
	db.Table("users_searches").Where("userid = ? AND term = ?", search.Userid, search.Term).Update("deleted", gorm.Expr("1"))

	return c.JSON(fiber.Map{"ret": 0, "status": "Success"})
}

func GetPublicLocation(c *fiber.Ctx) error {
	var ret Publiclocation

	if c.Params("id") != "" {
		id, err := strconv.ParseUint(c.Params("id"), 10, 64)

		if err == nil {
			if loc := GetPublicLocationForUser(id); loc != nil {
				ret = *loc
			}
		}
	}

	return c.JSON(ret)
}

// SearchUsers searches across users by name, email, ID, yahooid, or login UID.
// Requires Admin or Support role.
func SearchUsers(c *fiber.Ctx) error {
	myid := WhoAmI(c)
	if myid == 0 {
		return fiber.NewError(fiber.StatusUnauthorized, "Not logged in")
	}

	db := database.DBConn

	if !auth.IsAdminOrSupport(myid) {
		return fiber.NewError(fiber.StatusForbidden, "Not authorized")
	}

	q := c.Query("q")
	if q == "" {
		return fiber.NewError(fiber.StatusBadRequest, "Search term required")
	}

	numericID, _ := strconv.ParseUint(q, 10, 64)

	// If query is purely numeric, do a fast direct ID lookup first.
	if numericID > 0 {
		var exists uint64
		db.Table("users").Select("id").Where("id = ?", numericID).Scan(&exists)
		if exists > 0 {
			// Found by ID — skip the slow LIKE searches.
			return c.JSON(fiber.Map{"users": []uint64{exists}})
		}
	}

	// Use prefix match (term%) for canon/fullname/yahooid/uid,
	// and reversed prefix match for backwards column. Substring match (%term%)
	// on email only. This is faster (uses indexes) and more precise.
	prefixTerm := q + "%"
	emailLikeTerm := "%" + q + "%"
	reversed := reverseString(q)
	backwardsTerm := reversed + "%"

	var userIDs []uint64
	// Same .Table(expr, args...)
	// derived-table mechanism as GetSearchesForUser (06d02e94fa4a): the whole
	// parenthesised UNION is the "table", so it renders verbatim rather than
	// being quoted as an identifier.
	db.Table("("+
		// userid is nullable: an address row with no account must not be selected, or its
		// NULL (which sorts first) makes the whole result fail to scan and the search
		// comes back empty.
		"(SELECT userid FROM users_emails WHERE (email LIKE ? OR canon LIKE ? OR backwards LIKE ?) AND userid IS NOT NULL) "+
		"UNION "+
		// firstname/lastname and their concatenation as well as fullname: LoveJunk-origin
		// members have fullname NULL and their name split across the two columns, and the
		// displayname shown is "firstname lastname" (Discourse 9518/379).
		"(SELECT id AS userid FROM users WHERE fullname LIKE ? OR firstname LIKE ? "+
		"OR lastname LIKE ? OR CONCAT_WS(' ', firstname, lastname) LIKE ?) "+
		"UNION "+
		"(SELECT id AS userid FROM users WHERE yahooid LIKE ?) "+
		"UNION "+
		"(SELECT id AS userid FROM users WHERE id = ?) "+
		"UNION "+
		"(SELECT userid FROM users_logins WHERE uid LIKE ?) "+
		") t",
		emailLikeTerm, prefixTerm, backwardsTerm,
		prefixTerm, prefixTerm, prefixTerm, prefixTerm,
		prefixTerm, numericID, prefixTerm).
		Select("DISTINCT userid").
		Order("userid ASC").
		Limit(100).
		Pluck("userid", &userIDs)

	// Extra matches for support: the email a donor paid with (which may differ from any email on their
	// account) and postcode. Each records why the user matched so the UI can show it. This endpoint is
	// support/admin only (checked above); these fields are personal data and must stay that way.
	matches := map[uint64][]string{}
	addMatches := func(reason string, ids []uint64) {
		for _, id := range ids {
			matches[id] = append(matches[id], reason)
			found := false
			for _, existing := range userIDs {
				if existing == id {
					found = true
					break
				}
			}
			if !found && len(userIDs) < searchUsersLimit {
				userIDs = append(userIDs, id)
			}
		}
	}

	// users_donations.Payer is indexed, so this is a prefix range scan (an exact email is a prefix of itself).
	var payerIDs []uint64
	db.Raw("SELECT DISTINCT userid FROM users_donations WHERE userid IS NOT NULL AND Payer LIKE ? LIMIT ?",
		prefixTerm, searchUsersLimit).Scan(&payerIDs)
	addMatches("donation_payer", payerIDs)

	if outcode, full, ok := parsePostcodeQuery(q); ok {
		// locations.name is indexed and users.lastlocation is indexed, so both are range/ref lookups.
		var pcIDs []uint64
		if full {
			db.Raw("SELECT DISTINCT u.id FROM locations l INNER JOIN users u ON u.lastlocation = l.id "+
				"WHERE l.type = 'Postcode' AND l.name = ? LIMIT ?", outcode, searchUsersLimit).Scan(&pcIDs)
		} else {
			db.Raw("SELECT DISTINCT u.id FROM locations l INNER JOIN users u ON u.lastlocation = l.id "+
				"WHERE l.type = 'Postcode' AND l.name LIKE ? LIMIT ?", outcode+" %", searchUsersLimit).Scan(&pcIDs)
		}
		addMatches("postcode", pcIDs)

		// giftaid is a few thousand rows and has no postcode index; compare with the space removed so
		// "EH36SS" and "EH3 6SS" both match.
		var gaIDs []uint64
		compact := strings.ReplaceAll(outcode, " ", "")
		db.Raw("SELECT DISTINCT userid FROM giftaid WHERE REPLACE(postcode, ' ', '') LIKE ? LIMIT ?",
			compact+"%", searchUsersLimit).Scan(&gaIDs)
		addMatches("giftaid_postcode", gaIDs)
	}

	// Existing clients read only "users"; "matches" says why the extra users matched.
	outMatches := map[string][]string{}
	for id, reasons := range matches {
		outMatches[strconv.FormatUint(id, 10)] = reasons
	}

	return c.JSON(fiber.Map{"users": userIDs, "matches": outMatches})
}

const searchUsersLimit = 100

var ukPostcodeRe = regexp.MustCompile(`^([A-Z]{1,2}[0-9][A-Z0-9]?)(?: ?([0-9][A-Z]{2}))?$`)

// parsePostcodeQuery recognises a full UK postcode or an outcode (district). It returns the normalised
// text ("EH3 6SS" or "EH3") and whether it is a full postcode.
func parsePostcodeQuery(q string) (string, bool, bool) {
	m := ukPostcodeRe.FindStringSubmatch(strings.ToUpper(strings.TrimSpace(q)))
	if m == nil {
		return "", false, false
	}
	if m[2] != "" {
		return m[1] + " " + m[2], true, true
	}
	return m[1], false, true
}

func generateRandomKey(length int) string {
	const chars = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	b := make([]byte, length)
	for i := range b {
		n, _ := rand.Int(rand.Reader, big.NewInt(int64(len(chars))))
		b[i] = chars[n.Int64()]
	}
	return string(b)
}

func ReverseString(s string) string {
	return reverseString(s)
}

func reverseString(s string) string {
	runes := []rune(s)
	for i, j := 0, len(runes)-1; i < j; i, j = i+1, j-1 {
		runes[i], runes[j] = runes[j], runes[i]
	}
	return string(runes)
}

// enrichUserForModtools adds modtools-specific data to a user when modtools=true.
// This includes emails, messagehistory, location, comments, donations, etc.
func enrichUserForModtools(u *User, id uint64, myid uint64, modtools bool) {
	db := database.DBConn

	// SECURITY: gate the two genuinely sensitive modtools-only fields - a user's posting history
	// (including pending posts) and their precise/private location - on the caller being a platform
	// moderator (system role) or the user themselves. `modtools` is a client-supplied query flag and
	// myid may be 0 (anonymous), so without this an anonymous/ordinary caller could pass
	// ?modtools=true and read anyone's posting history and precise location (this data is not shown
	// on the public Freegle site, only in ModTools). Other modtools fields keep their own gates
	// (giftaid = PERM_GIFTAID, modmails = caller-is-moderator, public location = public by design),
	// so we do NOT disable modtools wholesale.
	modDataAuthz := myid > 0 && (auth.IsModerator(myid) || myid == id)

	var emails []UserEmail
	var messageHistory []UserMessageHistory
	var privatePos utils.LatLng
	var publicLoc *Publiclocation
	var modmails uint64
	var wg sync.WaitGroup

	// Emails: visible to the user themselves or a moderator.
	if myid > 0 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if auth.IsModerator(myid) || id == myid {
				emails = getEmails(id)
			}
		}()
	}

	// Sensitive: posting history and precise/private location - mod (system role) or self only.
	if modtools && modDataAuthz {
		wg.Add(1)
		go func() {
			defer wg.Done()
			messageHistory = GetUserMessageHistory(id)
		}()

		wg.Add(1)
		go func() {
			defer wg.Done()
			privatePos = GetLatLng(id)
		}()
	}

	// Public location and the modmail count keep their own scoping.
	if modtools {
		wg.Add(1)
		go func() {
			defer wg.Done()
			publicLoc = GetPublicLocationForUser(id)
		}()

		wg.Add(1)
		go func() {
			defer wg.Done()
			// Moderators are a national pool, so this is a straight count of
			// mod mails sent about this user, not scoped to any group.
			// modmails is uint64 (not int64), so this stays Select+Scan
			// rather than Count, which only accepts *int64.
			if auth.IsModerator(myid) {
				db.Table("users_modmails").Select("COUNT(*)").
					Where("userid = ?", id).Scan(&modmails)
			}
		}()
	}

	var lastpush *time.Time
	if modtools {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var lastpushStr *string
			db.Table("users_push_notifications").Select("MAX(lastsent)").Where("userid = ?", id).Scan(&lastpushStr)
			if lastpushStr != nil {
				if parsed, err := time.Parse("2006-01-02 15:04:05", *lastpushStr); err == nil && !parsed.IsZero() {
					lastpush = &parsed
				}
			}
		}()
	}

	callerIsMod := myid > 0 && auth.IsModerator(myid)

	// Under rippling-out a post's reach follows the poster's declared location, so a member who keeps
	// changing location is the spam vector group-spread used to be. Surface the
	// count of distinct postcodes they have set in the last 90 days so mods reviewing a flagged member
	// can see the hopping directly. We expose the count (cleanly available from the PostcodeChange log)
	// rather than a geographic spread, which would need historical lat/lng we do not retain.
	var locationchanges *int
	if modtools {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var n int
			db.Table("logs").Select("COUNT(DISTINCT text)").
				Where("user = ? AND type = ? AND subtype = ? AND timestamp >= NOW() - INTERVAL 90 DAY",
					id, log2.LOG_TYPE_USER, log2.LOG_SUBTYPE_POSTCODECHANGE).Scan(&n)
			if n > 0 {
				locationchanges = &n
			}
		}()
	}

	wg.Wait()

	u.MessageHistory = messageHistory
	u.Modmails = modmails

	if callerIsMod || myid == id {
		u.Locationchanges = locationchanges
		u.Lastpush = lastpush
	}

	if modtools {
		if privatePos.Lat != 0 || privatePos.Lng != 0 {
			var locNamePtr *string
			// Not for a Trash Nothing member: their mylocation is stale V1 data.
			db.Table("users").Select("JSON_UNQUOTE(JSON_EXTRACT(JSON_EXTRACT(settings, '$.mylocation'), '$.name'))").
				Where("id = ? AND settings IS NOT NULL AND tnuserid IS NULL", id).Scan(&locNamePtr)

			locName := ""
			if locNamePtr != nil && *locNamePtr != "null" {
				locName = *locNamePtr
			}

			if locName == "" {
				locName = ""
				if u.Lastlocation != nil && *u.Lastlocation > 0 {
					db.Table("locations").Select("name").Where("id = ?", *u.Lastlocation).Scan(&locName)
				}
			}

			if locName == "" && (privatePos.Lat != 0 || privatePos.Lng != 0) {
				// Nearest postcode via the spatial sidecar's KNN index rather than an
				// unindexed bounding-box + distance-sort scan of `locations` (see user.go:1077
				// for the same helper used for an analogous need). The KNN has no distance
				// cap, so keep the replaced query's ~0.1-degree bounding box as a guard: a
				// position with no postcode that close used to show nothing, not a postcode
				// from miles away.
				//
				// Site 753270f0ca22 (formerly wave 1) is retired, not converted-and-kept:
				// master replaced the SQL statement entirely with this KNN sidecar call,
				// so there is no query left for the manifest to describe.
				closest := location.ClosestPostcode(privatePos.Lat, privatePos.Lng)
				if closest.Name != "" &&
					math.Abs(float64(closest.Lat-privatePos.Lat)) <= 0.1 &&
					math.Abs(float64(closest.Lng-privatePos.Lng)) <= 0.1 {
					locName = closest.Name
				}
			}

			u.Privateposition = &PrivatePosition{
				Lat:  privatePos.Lat,
				Lng:  privatePos.Lng,
				Name: locName,
				Loc:  locName,
			}
		}
		if publicLoc != nil {
			u.Info.Publiclocation = publicLoc
		}
	}

	if len(emails) > 0 {
		u.Emails = emails
		// Prefer a non-internal email; fall back to an internal one if no external address exists.
		for _, email := range emails {
			if u.Email == "" && utils.OurDomain(email.Email) == 0 {
				u.Email = email.Email
			}
		}
		if u.Email == "" {
			u.Email = emails[0].Email
		}
	}

	if modtools && myid > 0 {
		comments := GetComments([]uint64{id}, myid)
		if c, ok := comments[id]; ok {
			u.Comments = c
		}

		if auth.HasPermission(myid, auth.PERM_GIFTAID) {
			var donations []UserDonation
			db.Table("users_donations").Select("id, userid, timestamp, GrossAmount, source, TransactionType, giftaidconsent").
				Where("userid = ?", id).Order("timestamp DESC").Scan(&donations)
			if len(donations) > 0 {
				u.Donations = donations
			}

			var giftaid UserGiftAid
			result := db.Table("giftaid").Select("id, userid, timestamp, period").
				Where("userid = ? AND deleted IS NULL", id).Limit(1).Scan(&giftaid)
			if result.RowsAffected > 0 {
				u.Giftaid = &giftaid
			}
		}

		if auth.IsAdminOrSupport(myid) {
			// Generate login link for impersonation.
			// Admin can impersonate anyone, support can impersonate non-mods.
			isAdmin := auth.IsAdmin(myid)
			canImpersonate := isAdmin || !auth.IsModerator(id)
			// id 0 is a ghost reference (e.g. a purged user still linked from
			// a chat): creating a Link credential for it fails the users FK
			// (Error 1452, steadily since at least May) and the u=0 login
			// link it would emit is dead anyway.
			if canImpersonate && id > 0 {
				var key string
				db.Table("users_logins").Select("credentials").Where("userid = ? AND type = 'Link'", id).Limit(1).Scan(&key)
				if key == "" {
					key = generateRandomKey(32)
					db.Table("users_logins").Create(map[string]interface{}{
						"userid":      id,
						"type":        gorm.Expr("'Link'"),
						"credentials": key,
					})
				}
				if key != "" {
					userSite := os.Getenv("USER_SITE")
					if userSite == "" {
						userSite = "www.ilovefreegle.org"
					}
					u.Loginlink = fmt.Sprintf("https://%s/?u=%d&k=%s", userSite, id, key)
				}
			}
		}
	}
}

type UserPostRequest struct {
	Action   string           `json:"action"`
	Engageid utils.FlexUint64 `json:"engageid"`
	Ratee    uint64           `json:"ratee"`
	Rating   *string          `json:"rating"`
	Reason   *string          `json:"reason"`
	Text     *string          `json:"text"`
	Ratingid uint64           `json:"ratingid"`
	ID       uint64           `json:"id"`
	Email    string           `json:"email"`
	Primary  *bool            `json:"primary"`
	ID1      utils.FlexUint64 `json:"id1"`
	ID2      utils.FlexUint64 `json:"id2"`
	Email1   string           `json:"email1"`
	Email2   string           `json:"email2"`
}

func PostUser(c *fiber.Ctx) error {
	myid := WhoAmI(c)

	var req UserPostRequest
	if err := c.BodyParser(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Invalid request body")
	}

	db := database.DBConn

	// Engaged doesn't require login.
	if req.Engageid > 0 {
		return handleEngaged(c, db, uint64(req.Engageid))
	}

	if myid == 0 {
		return fiber.NewError(fiber.StatusUnauthorized, "Not logged in")
	}

	switch req.Action {
	case "Rate":
		return handleRate(c, db, myid, req)
	case "RatingReviewed":
		return handleRatingReviewed(c, db, myid, req)
	case "AddEmail":
		return handleAddEmail(c, db, myid, req)
	case "RemoveEmail":
		return handleRemoveEmail(c, db, myid, req)
	case "Unbounce":
		return handleUnbounce(c, myid, req)
	case "Unsubscribe":
		return handleUserUnsubscribe(c, myid, req)
	case "Merge":
		return handleMerge(c, myid, req)
	default:
		return fiber.NewError(fiber.StatusBadRequest, "Unknown action")
	}
}

func handleEngaged(c *fiber.Ctx, db *gorm.DB, engageid uint64) error {
	// Record engagement success.
	var mailid uint64
	db.Table("engage").Select("mailid").Where("id = ?", engageid).Scan(&mailid)

	if mailid > 0 {
		db.Table("engage").Where("id = ?", engageid).Update("succeeded", gorm.Expr("NOW()"))
		db.Table("engage_mails").Where("id = ?", mailid).
			Updates(map[string]interface{}{"action": gorm.Expr("action + 1"), "rate": gorm.Expr("COALESCE(100 * action / shown, 0)")})
	}

	return c.JSON(fiber.Map{"ret": 0, "status": "Success"})
}

func handleRate(c *fiber.Ctx, db *gorm.DB, myid uint64, req UserPostRequest) error {
	if req.Ratee == 0 {
		return fiber.NewError(fiber.StatusBadRequest, "ratee is required")
	}

	// Validate rating value.
	if req.Rating != nil && *req.Rating != utils.RATING_UP && *req.Rating != utils.RATING_DOWN {
		return fiber.NewError(fiber.StatusBadRequest, "Invalid rating value")
	}

	// Can't rate yourself.
	if req.Ratee == myid {
		return fiber.NewError(fiber.StatusBadRequest, "Cannot rate yourself")
	}

	// Determine if review is required (down-vote with reason and text).
	reviewRequired := false
	if req.Rating != nil && *req.Rating == utils.RATING_DOWN && req.Reason != nil && req.Text != nil {
		reviewRequired = true
	}

	db.Table("ratings").Clauses(clause.Insert{Modifier: "REPLACE"}).
		Create(map[string]interface{}{
			"rater": myid, "ratee": req.Ratee, "rating": req.Rating, "reason": req.Reason,
			"text": req.Text, "timestamp": gorm.Expr("NOW()"), "reviewrequired": reviewRequired,
		})

	// Update lastupdated for both users.
	db.Table("users").Where("id IN (?, ?)", myid, req.Ratee).Update("lastupdated", gorm.Expr("NOW()"))

	return c.JSON(fiber.Map{"ret": 0, "status": "Success"})
}

func handleRatingReviewed(c *fiber.Ctx, db *gorm.DB, myid uint64, req UserPostRequest) error {
	if req.Ratingid == 0 {
		return fiber.NewError(fiber.StatusBadRequest, "ratingid is required")
	}

	// Moderation is national now: any moderator can review any rating, not just
	// one scoped to a shared group with the ratee (that per-group memberships
	// table is gone).
	if !auth.IsModerator(myid) {
		return fiber.NewError(fiber.StatusForbidden, "Not authorized to review this rating")
	}

	// Section 11.3 of the lockdown plan: POST /user RatingReviewed is a moderator
	// action, refused outright while "mods" is held.
	if lockdown.GateMod(c, myid) {
		return nil
	}

	db.Table("ratings").Where("id = ?", req.Ratingid).Update("reviewrequired", gorm.Expr("0"))

	return c.JSON(fiber.Map{"ret": 0, "status": "Success"})
}

// linkDonationsToUser attaches donations made under this payer email that were
// never matched to an account (userid IS NULL) to the given user. V1 did this on
// every addEmail (User::assignUserToToDonation), so a payer address added after
// the donation — e.g. by support once a Gift Aid declaration reveals it — picks
// up the donation history immediately rather than waiting for the weekly
// donations:correct-userids reconciliation in batch. Exact Payer match only,
// like V1; the weekly job handles canonical-form matches. SELECT first and
// update by primary key so a no-op add sends nothing for the cluster to
// replicate.
func linkDonationsToUser(db *gorm.DB, email string, userid uint64) {
	email = strings.TrimSpace(email)
	if email == "" || userid == 0 {
		return
	}

	var ids []uint64
	db.Table("users_donations").Where("Payer = ? AND userid IS NULL", email).Pluck("id", &ids)

	for _, id := range ids {
		db.Table("users_donations").Where("id = ? AND userid IS NULL", id).Update("userid", userid)
	}
}

func handleAddEmail(c *fiber.Ctx, db *gorm.DB, myid uint64, req UserPostRequest) error {
	if req.Email == "" {
		return fiber.NewError(fiber.StatusBadRequest, "email is required")
	}

	email := strings.TrimSpace(req.Email)
	// Observe only - never reject. TrimSpace does not remove the invisible
	// formatting characters that actually get through here (U+200F, U+202C and
	// friends), so this says so in Sentry rather than silently storing one.
	emailhygiene.Report(email, "user.handleAddEmail", myid)
	targetID := req.ID
	if targetID == 0 {
		targetID = myid
	}

	// Only allow if admin/support or own account.
	if targetID != myid {
		if !auth.IsAdminOrSupport(myid) {
			return fiber.NewError(fiber.StatusForbidden, "You cannot administer those users")
		}
		// An address is a way to reset the password and log in as the account, so it follows the
		// impersonation rule: Admin may change anyone's, Support only an account with no system role.
		if !auth.IsAdmin(myid) && auth.IsSystemMod(targetID) {
			return fiber.NewError(fiber.StatusForbidden, "Only Admin can add an email to a moderator, Support or Admin account")
		}
	}

	// Check if email already exists in the table.
	var existingUID *uint64
	var existingID uint64
	row := db.Table("users_emails").Select("id, userid").Where("email = ?", email).Limit(1).Row()
	if row != nil {
		row.Scan(&existingID, &existingUID)
	}

	canon := CanonicalizeEmail(email)
	isPrimary := true
	if req.Primary != nil {
		isPrimary = *req.Primary
	}
	var primaryVal int
	if isPrimary {
		primaryVal = 1
	}

	if existingID > 0 {
		if existingUID != nil && *existingUID == targetID {
			// Already on this user — update preferred if needed.
			if isPrimary {
				db.Table("users_emails").Where("id = ?", existingID).Update("preferred", primaryVal)
				db.Table("users_emails").Where("userid = ? AND id != ?", targetID, existingID).Update("preferred", gorm.Expr("0"))
			}
			linkDonationsToUser(db, email, targetID)
			return c.JSON(fiber.Map{"ret": 0, "status": "Success", "emailid": existingID})
		}

		if existingUID != nil && *existingUID != targetID {
			// Email is used by a different user.
			if !auth.IsAdminOrSupport(myid) {
				return c.Status(fiber.StatusConflict).JSON(fiber.Map{"ret": 3, "status": "Email already used"})
			}
			// Taking an address off a moderator, Support or Admin account is the same as adding one
			// to it: only Admin may.
			if !auth.IsAdmin(myid) && auth.IsSystemMod(*existingUID) {
				return fiber.NewError(fiber.StatusForbidden, "Only Admin can take an email from a moderator, Support or Admin account")
			}
		}

		// Orphaned row (userid IS NULL) or admin reassigning: update the existing row.
		// None of these five
		// assignments reference another assigned column, so the SET order is
		// not load-bearing and GORM's alphabetical Updates(map) order is safe;
		// see the retired check-set-order.sh / setOrderIsLoadBearing (removed
		// in d22ba1d6c).
		db.Table("users_emails").Where("id = ?", existingID).Updates(map[string]interface{}{
			"userid":    targetID,
			"preferred": primaryVal,
			"validated": gorm.Expr("NOW()"),
			"canon":     canon,
			"backwards": reverseString(canon),
		})

		if isPrimary {
			db.Table("users_emails").Where("userid = ? AND id != ?", targetID, existingID).Update("preferred", gorm.Expr("0"))
		}

		linkDonationsToUser(db, email, targetID)
		return c.JSON(fiber.Map{"ret": 0, "status": "Success", "emailid": existingID})
	}

	// Email doesn't exist at all — insert new row. Table()+map Create reads the
	// generated id back from the same sql.Result the INSERT returned, under
	// the map key "@id" (see test/insertid_gorm_writeback_test.go) - the
	// write connection, same as ExecInsertGetID, so still immune to the read/write
	// split's Discourse-9832-class staleness.
	// Named newRow, not row:
	// "row" is already declared above (line ~1809) as the *sql.Row from the
	// existing-email lookup, and this map has an incompatible type - reusing
	// the name here made := illegal (no new variable on the left) and, worse,
	// silently type-mismatched had Go allowed it.
	newRow := map[string]interface{}{
		"userid":    targetID,
		"email":     email,
		"preferred": primaryVal,
		"validated": gorm.Expr("NOW()"),
		"canon":     canon,
		"backwards": reverseString(canon),
	}
	if err := db.Table("users_emails").Create(newRow).Error; err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"ret": 4, "status": "Email add failed"})
	}
	emailIDInt, _ := newRow["@id"].(int64)
	emailID := uint64(emailIDInt)

	if isPrimary {
		db.Table("users_emails").Where("userid = ? AND email != ?", targetID, email).Update("preferred", gorm.Expr("0"))
	}

	linkDonationsToUser(db, email, targetID)
	return c.JSON(fiber.Map{"ret": 0, "status": "Success", "emailid": emailID})
}

func handleRemoveEmail(c *fiber.Ctx, db *gorm.DB, myid uint64, req UserPostRequest) error {
	if req.Email == "" {
		return fiber.NewError(fiber.StatusBadRequest, "email is required")
	}

	targetID := req.ID
	if targetID == 0 {
		targetID = myid
	}

	// Only allow if admin/support or own account.
	if targetID != myid {
		if !auth.IsAdminOrSupport(myid) {
			return fiber.NewError(fiber.StatusForbidden, "You cannot administer those users")
		}
	}

	// Verify email belongs to this user.
	var emailUserid uint64
	db.Table("users_emails").Select("userid").Where("email = ? AND userid = ?", req.Email, targetID).Scan(&emailUserid)

	if emailUserid == 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"ret": 3, "status": "Not on same user"})
	}

	db.Table("users_emails").Where("email = ? AND userid = ?", req.Email, targetID).Delete(nil)

	return c.JSON(fiber.Map{"ret": 0, "status": "Success"})
}

// CanonicalizeEmail returns users_emails.canon for an address: iznik-batch's User::canonMail
// applied to the lowercased address, which is what users:backfill-email-canon stores. The two
// must agree, or a row one side writes is invisible to the other's canon lookup.
//
// In order: googlemail becomes gmail; a Trash Nothing -gNNN alias suffix is stripped; a "+"
// suffix is stripped, unless the address starts with "+" (O2 does that) or is a Facebook proxy
// address; dots are dropped from the username for Gmail only; dots are dropped from the domain.
func CanonicalizeEmail(email string) string {
	email = strings.ToLower(strings.TrimSpace(email))
	email = strings.ReplaceAll(email, "@googlemail.", "@gmail.")

	if m := canonTNAlias.FindStringSubmatch(email); m != nil {
		email = m[1] + m[2]
	}

	if !strings.HasPrefix(email, "+") && !strings.Contains(email, "@proxymail.facebook.com") {
		if m := canonPlus.FindStringSubmatch(email); m != nil {
			email = m[1] + m[3]
		}
	}

	if p := strings.Index(email, "@"); p >= 0 {
		lhs, rhs := email[:p], email[p:]
		if strings.Contains(rhs, "@gmail") || strings.Contains(rhs, "@googlemail") {
			lhs = strings.ReplaceAll(lhs, ".", "")
		}
		email = lhs + strings.ReplaceAll(rhs, ".", "")
	}

	return email
}

// canonMail's two patterns. Go's regexp picks submatches leftmost-first as PCRE does, so the
// greedy groups split the address at the same "+" and "-g" as PHP.
var (
	canonTNAlias = regexp.MustCompile(`^(.+)-g\d+(@user\.trashnothing\.com)$`)
	canonPlus    = regexp.MustCompile(`(.*)\+(.*)(@.*)`)
)

// UserPutRequest is the body for PUT /user (signup).
type UserPutRequest struct {
	Email       string `json:"email"`
	Password    string `json:"password"`
	Firstname   string `json:"firstname"`
	Lastname    string `json:"lastname"`
	Displayname string `json:"displayname"`
}

// UserPatchRequest is the body for PATCH /user (profile update).
type UserPatchRequest struct {
	ID                 uint64           `json:"id"`
	Displayname        *string          `json:"displayname,omitempty"`
	Settings           *json.RawMessage `json:"settings,omitempty"`
	Onholidaytill      *string          `json:"onholidaytill,omitempty"`
	Relevantallowed    *utils.FlexInt   `json:"relevantallowed,omitempty"`
	Newslettersallowed *utils.FlexInt   `json:"newslettersallowed,omitempty"`
	Aboutme            *string          `json:"aboutme,omitempty"`
	Newsfeedmodstatus  *string          `json:"newsfeedmodstatus,omitempty"`
	Chatmodstatus      *string          `json:"chatmodstatus,omitempty"`
	Email              *string          `json:"email,omitempty"`
	Source             *string          `json:"source,omitempty"`
	Password           *string          `json:"password,omitempty"`
	Trustlevel         *string          `json:"trustlevel,omitempty"`
}

// UserDeleteRequest is the body for DELETE /user.
type UserDeleteRequest struct {
	ID uint64 `json:"id"`
}

// errNoNewUserID is returned inside the signup transaction when the insert gave no id back.
var errNoNewUserID = errors.New("no id returned for the new user")

// isDuplicateEmail is true when err is MySQL's duplicate entry error (1062) on the address
// key of users_emails. MySQL 8 names the key "users_emails.email"; MySQL 5.7, Percona and
// MariaDB name it just "email".
func isDuplicateEmail(err error) bool {
	var me *mysql.MySQLError
	if !errors.As(err, &me) || me.Number != 1062 {
		return false
	}
	return strings.Contains(me.Message, "for key 'email'") || strings.Contains(me.Message, "for key 'users_emails.email'")
}

// PutUser creates a new user (signup).
//
// @Summary Create/signup a new user
// @Tags user
// @Accept json
// @Produce json
// @Param body body UserPutRequest true "Signup details"
// @Success 200 {object} map[string]interface{}
// @Router /user [put]
func PutUser(c *fiber.Ctx) error {
	var req UserPutRequest
	if err := c.BodyParser(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Invalid request body")
	}

	if req.Email == "" {
		return fiber.NewError(fiber.StatusBadRequest, "email is required")
	}

	email := strings.TrimSpace(req.Email)
	// Observe only - never reject. Signup is where the evidence points: the bad
	// addresses are 75% preferred=1 primaries and none are partner-sourced.
	emailhygiene.Report(email, "user.PutUser", 0)
	db := database.DBConn

	// What to answer when the address already belongs to an account. Used both when the
	// address is found up front and when another signup for the same address wins the race
	// between that check and our insert.
	respondExisting := func(existingUID uint64) error {
		// Authenticated callers (e.g. moderators using Add Member in ModTools) get the existing
		// user's ID back — idempotent, mirrors PHP v1 behaviour for mods.
		myid := WhoAmI(c)
		if myid > 0 {
			return c.JSON(fiber.Map{"ret": 0, "status": "Success", "id": existingUID})
		}

		// If they provided a correct password, treat signup as login — avoids
		// forcing users to switch to the login screen and re-enter credentials.
		if req.Password != "" && auth.VerifyPassword(existingUID, req.Password) {
			persistent, jwtString, err := auth.CreateSessionAndJWT(c, existingUID, auth.LoginMethodPassword)
			if err != nil {
				return fiber.NewError(fiber.StatusInternalServerError, "Failed to create session")
			}
			return c.JSON(fiber.Map{
				"ret":        0,
				"status":     "Success",
				"id":         existingUID,
				"persistent": persistent,
				"jwt":        jwtString,
			})
		}

		return c.Status(fiber.StatusConflict).JSON(fiber.Map{
			"ret":    2,
			"status": "That email is already in use",
		})
	}

	// Check if email already exists. userid is nullable, so an address with no account reads as 0.
	var existingUID uint64
	db.Table("users_emails").Select("COALESCE(userid, 0)").Where("email = ?", email).Limit(1).Scan(&existingUID)

	if existingUID > 0 {
		return respondExisting(existingUID)
	}

	// Build display name from parts.
	fullname := strings.TrimSpace(req.Displayname)
	if fullname == "" {
		parts := []string{}
		if req.Firstname != "" {
			parts = append(parts, req.Firstname)
		}
		if req.Lastname != "" {
			parts = append(parts, req.Lastname)
		}
		fullname = strings.Join(parts, " ")
	}

	var firstname *string
	var lastname *string
	if req.Firstname != "" {
		firstname = &req.Firstname
	}
	if req.Lastname != "" {
		lastname = &req.Lastname
	}

	// Create user. Table()+map Create reads the generated id back from the
	// same sql.Result the INSERT returned (gorm.io/gorm/callbacks/create.go),
	// under the map key "@id" - no separate connection-scoped
	// SELECT LAST_INSERT_ID() query, so no connection-pool race. See
	// test/insertid_gorm_writeback_test.go, which proves this against the
	// real database.
	//
	// The user and its address go in together. users_emails.email is unique, so when two
	// signups for one address race, the loser's insert fails; inside a transaction that
	// rolls its user row back too, instead of leaving an account with no address.
	// Generate random password if none provided (for email-only signup).
	// The client shows this to the user in the welcome modal.
	password := req.Password
	if password == "" {
		password = utils.RandomHex(4) // 8 char random hex password
	}

	// Hash with sha1+salt and store.
	salt := os.Getenv("PASSWORD_SALT")
	if salt == "" {
		salt = "zzzz"
	}
	h := sha1.New()
	h.Write([]byte(password + salt))
	hashed := hex.EncodeToString(h.Sum(nil))

	canon := CanonicalizeEmail(email)
	var newUserID uint64

	// The password goes in with the account and its address. A signup that loses the race reads
	// the winner as soon as its address commits and checks the password it was given, so the
	// password must not arrive later than the address.
	createLogin := func(tx *gorm.DB) error {
		return tx.Table("users_logins").Create(map[string]interface{}{
			"userid":      newUserID,
			"type":        utils.LOGIN_TYPE_NATIVE,
			"uid":         newUserID,
			"credentials": hashed,
			"salt":        salt,
		}).Error
	}

	createUserAndAddress := func() error {
		// Built afresh each time: GORM writes the new id back into this map.
		row := map[string]interface{}{
			"fullname":  fullname,
			"firstname": firstname,
			"lastname":  lastname,
			"added":     gorm.Expr("NOW()"),
		}

		return db.Transaction(func(tx *gorm.DB) error {
			if err := tx.Table("users").Create(row).Error; err != nil {
				return err
			}

			newUserIDInt, _ := row["@id"].(int64)
			if newUserIDInt == 0 {
				return errNoNewUserID
			}
			newUserID = uint64(newUserIDInt)

			// Insert first. Looking for an orphan to claim before inserting would take a gap
			// lock on a row that is not there, and two racing signups would deadlock on it.
			// A duplicate here is an answer, not a fault: the address is taken, handled below.
			insertErr := tx.WithContext(sentrylogpackage.ExpectDuplicate(tx.Statement.Context, "users_emails", "email")).Table("users_emails").Create(map[string]interface{}{
				"userid":    newUserID,
				"email":     email,
				"preferred": gorm.Expr("1"),
				"validated": gorm.Expr("NOW()"),
				"canon":     canon,
				"backwards": reverseString(canon),
			}).Error
			if insertErr == nil {
				return createLogin(tx)
			}
			if !isDuplicateEmail(insertErr) {
				return insertErr
			}

			// The address is already there. If it belongs to no account (userid NULL), take
			// it over; a failed statement leaves this transaction usable. Otherwise someone
			// else has it, and the caller answers as for an existing account.
			claim := tx.Table("users_emails").Where("email = ? AND userid IS NULL", email).Updates(map[string]interface{}{
				"userid":    newUserID,
				"preferred": gorm.Expr("1"),
				"validated": gorm.Expr("NOW()"),
				"canon":     canon,
				"backwards": reverseString(canon),
			})
			if claim.Error != nil {
				return claim.Error
			}
			if claim.RowsAffected == 0 {
				return insertErr
			}

			return createLogin(tx)
		})
	}

	// A lost race shows up as a duplicate address, or, when two signups claim the same
	// orphan row at once, as a deadlock. Either way the other signup has won: answer as if
	// we had found them in the first place. A deadlock with no winner visible yet gets one
	// more go.
	var txErr error
	for attempt := 0; attempt < 2; attempt++ {
		txErr = createUserAndAddress()
		if txErr == nil {
			break
		}

		lostRace := isDuplicateEmail(txErr)
		deadlocked := database.IsDeadlockOrLockTimeout(txErr)
		if !lostRace && !deadlocked {
			break
		}

		var winner uint64
		// From the write node: a replica may not have the winner's row yet.
		db.Clauses(dbresolver.Write).Table("users_emails").Select("COALESCE(userid, 0)").Where("email = ?", email).Limit(1).Scan(&winner)
		if winner > 0 {
			return respondExisting(winner)
		}
		if lostRace {
			break
		}
	}
	if txErr != nil {
		if errors.Is(txErr, errNoNewUserID) {
			return fiber.NewError(fiber.StatusInternalServerError, "Failed to get new user ID")
		}
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to create user")
	}

	// Membership no longer exists as a concept - a signed-up user is a national
	// member from creation, so there is no group join step here any more.
	reachqueue.QueueMember(db, newUserID, reachqueue.ReasonJoined)

	// Create a session. Series is a random numeric value (bigint unsigned);
	// token is a random hex string. Previously passed userID for series,
	// which collided across every session for the same user.
	series := utils.RandomUint64()
	token := utils.RandomHex(16)
	// Use the INSERT's LastInsertId (write connection) rather than a
	// "SELECT ... WHERE userid ORDER BY id DESC LIMIT 1", which the read/write
	// split routes to a replica that can return the user's PREVIOUS session under
	// Galera's cross-node apply window - putting the wrong session id in the JWT.
	var sessionID uint64
	sessionRow := map[string]interface{}{
		"userid":     newUserID,
		"series":     series,
		"token":      token,
		"lastactive": gorm.Expr("NOW()"),
	}
	if db.Table("sessions").Create(sessionRow).Error == nil {
		if lastID, ok := sessionRow["@id"].(int64); ok && lastID > 0 {
			sessionID = uint64(lastID)
		}
	}

	// Generate JWT.
	jwtToken := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"id":        fmt.Sprint(newUserID),
		"sessionid": fmt.Sprint(sessionID),
		"exp":       time.Now().Unix() + 30*24*60*60, // 30 days
	})

	jwtString, err := jwtToken.SignedString([]byte(os.Getenv("JWT_SECRET")))
	if err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to generate JWT")
	}

	// If an authenticated user (e.g. a moderator using Add Member) created this account,
	// don't return auth tokens — returning them would overwrite the caller's own session.
	// Auth tokens are only needed for self-signup where the caller becomes the new user.
	callerID := WhoAmI(c)
	if callerID > 0 {
		resp := fiber.Map{
			"ret":    0,
			"status": "Success",
			"id":     newUserID,
		}
		if req.Password == "" {
			resp["password"] = password
		}
		return c.JSON(resp)
	}

	resp := fiber.Map{
		"ret":    0,
		"status": "Success",
		"id":     newUserID,
		"persistent": fiber.Map{
			"id":     sessionID,
			"series": series,
			"token":  token,
			"userid": newUserID,
		},
		"jwt": jwtString,
	}

	// Return the generated password so the client can show it in the welcome modal.
	if req.Password == "" {
		resp["password"] = password
	}

	return c.JSON(resp)
}

// ProcessSettingsUpdate applies V1-parity side effects when settings are saved:
//   - If mylocation changes to a new Postcode, update lastlocation, clear isochrones, log PostcodeChange.
//   - Prune groupsnear from mylocation before saving (keeps the DB row smaller).
//   - Date a "don't ask me to donate" opt-out a year ahead (applyDonationAskLapse).
//
// Returns the pruned settings JSON ready for storage, and appends any SET clauses needed for the
// users table (e.g. lastlocation) to the provided slices. Callers must include those clauses in
// their UPDATE statement.
// RapidLocationChangeThreshold is the number of DISTINCT postcodes a user may set within 24 hours
// before they are flagged for moderator review. Rippling-out makes a post's reach follow the
// poster's declared location (not their group memberships), so rapidly hopping location is the new
// way to push posts into unrelated areas. This catches that pattern; it is the one spam signal
// rippling newly requires (see plans/rippling-out-rollout/spam-checks-review-2026-06-18.md).
//
// Relaxed 4 -> 8 alongside the rippling go-live (this PR): under rippling, legitimate members
// refine/correct their declared location more than before (it now drives what they see and where
// their posts reach), so a few changes in a day is expected. 8 distinct postcodes in 24h is still
// clearly abnormal and keeps the guard against genuine reach-hopping while cutting the false
// positives the tighter value produced. Like PR #818's SEEN_THRESHOLD relax, this WEAKENS a spam
// guard and is only safe once rippling is live. Tune the constant if it proves too tight/loose.
const RapidLocationChangeThreshold = 8

// CheckLocationChangeVelocity flags a user for moderator review when they have set too many distinct
// postcodes in the last 24 hours. It is NON-DESTRUCTIVE: it sets the member-review flag that mods
// already act on (users.reviewrequestedat), NOT a block, post-suppression, or auto-ban, so a genuine
// mover/traveller is reviewed rather than punished. Moderators are never flagged. Called right after
// a PostcodeChange has been logged.
//
// users.reviewrequestedat/reviewreason/reviewedat are not yet in the migration; this is the missing
// DDL those columns need (mirrors the dropped memberships columns, now one review flag per user
// instead of one per membership).
func CheckLocationChangeVelocity(db *gorm.DB, myid uint64) {
	if RapidLocationChangeThreshold <= 0 {
		return
	}

	var distinct int
	db.Table("logs").Select("COUNT(DISTINCT text)").
		Where("user = ? AND type = ? AND subtype = ? AND timestamp >= NOW() - INTERVAL 24 HOUR",
			myid, log2.LOG_TYPE_USER, log2.LOG_SUBTYPE_POSTCODECHANGE).Scan(&distinct)

	if distinct < RapidLocationChangeThreshold {
		return
	}

	// Never flag moderators.
	if auth.IsModerator(myid) {
		return
	}

	reason := fmt.Sprintf("Changed location %d times in 24h", distinct)

	// Flag the user for review, but don't re-flag one already pending (only a fresh request, or one
	// whose previous request has already been actioned). Neither assignment references the other
	// assigned column, so the SET order is not load-bearing.
	db.Table("users").Where("id = ? "+
		"AND (reviewrequestedat IS NULL OR (reviewedat IS NOT NULL AND reviewedat >= reviewrequestedat))", myid).
		Updates(map[string]interface{}{
			"reviewrequestedat": gorm.Expr("NOW()"),
			"reviewreason":      reason,
		})

	log2.Log(log2.LogEntry{
		Type:    log2.LOG_TYPE_USER,
		Subtype: log2.LOG_SUBTYPE_SUSPECT,
		User:    &myid,
		Byuser:  &myid,
		Text:    &reason,
	})
}

func ProcessSettingsUpdate(settingsJSON []byte, myid uint64, setClauses *[]string, setArgs *[]interface{}) []byte {
	db := database.DBConn

	// Detect postcode change.
	var newSettings struct {
		Mylocation *struct {
			ID   *uint64 `json:"id"`
			Name *string `json:"name"`
			Type *string `json:"type"`
		} `json:"mylocation"`
	}
	if jsonErr := json.Unmarshal(settingsJSON, &newSettings); jsonErr == nil &&
		newSettings.Mylocation != nil &&
		newSettings.Mylocation.Type != nil && *newSettings.Mylocation.Type == "Postcode" &&
		newSettings.Mylocation.ID != nil {

		var oldLastlocation *uint64
		db.Table("users").Select("lastlocation").Where("id = ?", myid).Scan(&oldLastlocation)

		newLocID := *newSettings.Mylocation.ID
		if oldLastlocation == nil || *oldLastlocation != newLocID {
			*setClauses = append(*setClauses, "lastlocation = ?")
			*setArgs = append(*setArgs, newLocID)
			db.Table("isochrones_users").Where("userid = ?", myid).Delete(nil)

			var textPtr *string
			if newSettings.Mylocation.Name != nil {
				textPtr = newSettings.Mylocation.Name
			}
			log2.Log(log2.LogEntry{
				Type:    log2.LOG_TYPE_USER,
				Subtype: log2.LOG_SUBTYPE_POSTCODECHANGE,
				User:    &myid,
				Byuser:  &myid,
				Text:    textPtr,
			})

			// A new location can put the member inside reaches that never covered them.
			reachqueue.QueueMember(db, myid, reachqueue.ReasonMoved)

			// Rippling-out: reach now follows declared location, so flag rapid location-hopping
			// for moderator review (non-destructive).
			CheckLocationChangeVelocity(db, myid)
		}
	}

	// Prune groupsnear from mylocation.
	var rawMap map[string]interface{}
	if jsonErr := json.Unmarshal(settingsJSON, &rawMap); jsonErr == nil {
		if myloc, ok := rawMap["mylocation"].(map[string]interface{}); ok {
			delete(myloc, "groupsnear")
		}
		applyDonationAskLapse(db, rawMap, myid, time.Now())
		if pruned, jsonErr := json.Marshal(rawMap); jsonErr == nil {
			settingsJSON = pruned
		}
	}

	return settingsJSON
}

// canModerateUser reports whether myid is a mod or owner of any group that
// targetID is also a member of. Callers check auth.IsAdminOrSupport first.
//
// The two inline copies of this join inside PatchUser are deliberately left
// alone - their comments mark them as a tracked converted pair - so this is
// used by newer callers rather than being retrofitted onto them.
// PatchUser updates user profile fields.
//
// @Summary Update user profile
// @Tags user
// @Accept json
// @Produce json
// @Security BearerAuth
// @Success 200 {object} map[string]interface{}
// @Router /user [patch]
func PatchUser(c *fiber.Ctx) error {
	myid := WhoAmI(c)
	if myid == 0 {
		return fiber.NewError(fiber.StatusUnauthorized, "Not logged in")
	}

	var req UserPatchRequest
	if err := c.BodyParser(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Invalid request body")
	}

	db := database.DBConn

	// Handle chatmodstatus for another user (mod action).
	//
	// This field was absent from UserPatchRequest until now, so BodyParser
	// silently dropped it and the ModTools "Chat Moderation" control (the
	// Fully/Moderated/Unmoderated dropdown in ModSupportUser.vue) was a no-op:
	// mods set "Fully moderated", got a success response, and nothing changed.
	// The only writes to the column were the ones setting 'Unmoderated'
	// (ApproveAllFuture here, and FreegleUserService on first reply), so a
	// member could be let out of moderation but never put into it.
	//
	// The enforcement side was always live - ChatProcessService::process()
	// holds every User2User message from a 'Fully' member for review - so
	// restoring the write path is all that is needed.
	if req.Chatmodstatus != nil && req.ID > 0 && req.ID != myid {
		// Fully-moderating someone is a shadow ban, so gate it exactly as the
		// sibling newsfeedmodstatus control below is gated: national moderation
		// means any moderator, not just admin/support or one sharing a now-gone
		// group with the target. A moderator can already ban a member outright,
		// so holding their chat for review is not a greater power than they have.
		if !auth.IsModerator(myid) {
			return fiber.NewError(fiber.StatusForbidden, "Not authorized to moderate this user")
		}

		// Section 11.3 of the lockdown plan: PATCH /user's moderation statuses
		// (chatmodstatus, newsfeedmodstatus, and a moderator setting someone else's
		// trustlevel below) are refused outright while "mods" is held.
		if lockdown.GateMod(c, myid) {
			return nil
		}

		// chatmodstatus is an ENUM. Without this check an unrecognised value is
		// coerced to '' by MySQL in non-strict mode, which reads back as neither
		// Moderated nor Fully and so quietly drops the member out of the spam
		// checks that 'Moderated' would have applied.
		switch *req.Chatmodstatus {
		case utils.CHATMODSTATUS_MODERATED, utils.CHATMODSTATUS_UNMODERATED, utils.CHATMODSTATUS_FULLY:
		default:
			return fiber.NewError(fiber.StatusBadRequest, "Invalid chatmodstatus")
		}

		if err := db.Table("users").Where("id = ?", req.ID).
			Update("chatmodstatus", *req.Chatmodstatus).Error; err != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "Failed to update chatmodstatus")
		}

		// Leave an audit trail - putting a member under full moderation is not
		// visible to them, so the record of who did it needs to survive.
		text := "chatmodstatus set to " + *req.Chatmodstatus
		target := req.ID
		log2.Log(log2.LogEntry{
			Type:    log2.LOG_TYPE_USER,
			Subtype: log2.LOG_SUBTYPE_EDIT,
			User:    &target,
			Byuser:  &myid,
			Text:    &text,
		})

		return c.JSON(fiber.Map{"ret": 0, "status": "Success"})
	}

	// newsfeedmodstatus is set by moderators about a member. A member cannot set
	// their own, or a suppression could be undone with one request.
	if req.Newsfeedmodstatus != nil && (req.ID == 0 || req.ID == myid) {
		return fiber.NewError(fiber.StatusForbidden, "Not authorized to set newsfeedmodstatus")
	}

	// Handle newsfeedmodstatus for another user (mod action).
	if req.Newsfeedmodstatus != nil && req.ID > 0 && req.ID != myid {
		// National moderation: any moderator, not just admin/support or one
		// sharing a now-gone group with the target (was a memberships self-join).
		if !auth.IsModerator(myid) {
			return fiber.NewError(fiber.StatusForbidden, "Not authorized to moderate this user")
		}

		if lockdown.GateMod(c, myid) {
			return nil
		}

		// newsfeedmodstatus is an ENUM; an unrecognised value would be coerced to
		// '' by MySQL in non-strict mode.
		switch *req.Newsfeedmodstatus {
		case utils.NEWSFEEDMODSTATUS_UNMODERATED, utils.NEWSFEEDMODSTATUS_MODERATED, utils.NEWSFEEDMODSTATUS_SUPPRESSED:
		default:
			return fiber.NewError(fiber.StatusBadRequest, "Invalid newsfeedmodstatus")
		}

		db.Table("users").Where("id = ?", req.ID).Update("newsfeedmodstatus", *req.Newsfeedmodstatus)
		return c.JSON(fiber.Map{"ret": 0, "status": "Success"})
	}

	// Determine which user to update. Settings, relevantallowed, and
	// newslettersallowed can be updated by a mod acting on a member.
	// Other fields (displayname, aboutme, email, etc.) are self-only.
	targetID := myid
	if req.ID > 0 && req.ID != myid {
		// National moderation: any moderator may target another user's
		// mod-editable settings here, not just admin/support or one sharing a
		// now-gone group with them (was a memberships self-join - twin of the
		// Chatmodstatus/Newsfeedmodstatus checks fixed above).
		if auth.IsModerator(myid) {
			targetID = req.ID
		}
	}

	// Note: when a caller targets another user they aren't authorised to moderate,
	// targetID intentionally falls back to their own id - the mod-editable fields
	// then apply to self and the other user is left untouched (see
	// TestPatchUserSettingsNonModCannotUpdateOther). This is a deliberate safe
	// default, not the cause of the 9923 "settings won't stick" report (that was a
	// frontend value-reading bug, fixed separately).

	// Setting the password of another user is checked before anything is written, so a refused
	// request leaves the account untouched. It needs admin/support. A new password is a way to
	// log in as that account, so it follows the impersonation rule: Admin may change anyone's,
	// Support only an account with no system role.
	if req.Password != nil && *req.Password != "" && req.ID > 0 && req.ID != myid {
		if !auth.IsAdminOrSupport(myid) {
			return fiber.NewError(fiber.StatusForbidden, "Not authorized to set password for another user")
		}
		if !auth.IsAdmin(myid) && auth.IsSystemMod(req.ID) {
			return fiber.NewError(fiber.StatusForbidden, "Only Admin can set the password of a moderator, Support or Admin account")
		}
	}

	// Self-only updates always target the logged-in user.
	if req.Displayname != nil {
		// Section 11.3 of the lockdown plan (Profile/"posts" row): a member
		// changing their public-facing name is refused while "posts" is held.
		if lockdown.GateMember(c, myid, "posts") {
			return nil
		}

		// None of these three
		// assignments reference another assigned column.
		db.Table("users").Where("id = ?", myid).Updates(map[string]interface{}{
			"fullname":  *req.Displayname,
			"firstname": gorm.Expr("NULL"),
			"lastname":  gorm.Expr("NULL"),
		})
	}

	if req.Settings != nil {
		if settingsJSON, err := json.Marshal(req.Settings); err == nil {
			var setClauses []string
			var setArgs []interface{}
			settingsJSON = ProcessSettingsUpdate(settingsJSON, targetID, &setClauses, &setArgs)
			// ProcessSettingsUpdate appends at most ONE extra clause
			// ("lastlocation = ?", on a postcode change) - a genuine 2-shape
			// site, not the N-independent-fields kind PatchModConfig/
			// PatchSession are. Both shapes were proven by the retired
			// ormharness (shapes.json / TestTier1BatchShapes_941509171a6e,
			// removed in d22ba1d6c). Left setClauses/setArgs
			// untouched (session.go's PatchSession shares
			// ProcessSettingsUpdate and stays raw/string-based on purpose -
			// see f85b0b8ed693 - so its signature isn't changed here).
			assignments := clause.Set{}
			if len(setClauses) > 0 {
				assignments = append(assignments, clause.Assignment{
					Column: clause.Column{Name: "lastlocation"},
					Value:  setArgs[0],
				})
			}
			// Merge incoming settings into existing rather than replacing,
			// so partial updates don't wipe unrelated fields.
			assignments = append(assignments, clause.Assignment{
				Column: clause.Column{Name: "settings"},
				Value:  gorm.Expr("JSON_MERGE_PATCH(COALESCE(settings, '{}'), CAST(? AS JSON))", string(settingsJSON)),
			})
			// Surface a failed write rather than swallowing it and returning 200
			// (a silent no-op is how "settings won't stick" bugs hide).
			if res := db.Table("users").Clauses(assignments).Where("id = ?", targetID).Updates(map[string]interface{}{}); res.Error != nil {
				return fiber.NewError(fiber.StatusInternalServerError, "Failed to update settings")
			}
		}
	}

	if req.Onholidaytill != nil {
		if *req.Onholidaytill == "" {
			db.Table("users").Where("id = ?", myid).Update("onholidaytill", gorm.Expr("NULL"))
		} else {
			db.Table("users").Where("id = ?", myid).Update("onholidaytill", *req.Onholidaytill)
		}
	}

	if req.Relevantallowed != nil {
		db.Table("users").Where("id = ?", targetID).Update("relevantallowed", int(*req.Relevantallowed))
	}

	if req.Newslettersallowed != nil {
		db.Table("users").Where("id = ?", targetID).Update("newslettersallowed", int(*req.Newslettersallowed))
	}

	if req.Aboutme != nil {
		// Section 11.3 of the lockdown plan (Profile/"posts" row): a member
		// editing their "about me" text is refused while "posts" is held.
		if lockdown.GateMember(c, myid, "posts") {
			return nil
		}

		SaveAboutMe(db, myid, *req.Aboutme)
	}

	if req.Email != nil && *req.Email != "" {
		// Queue email verification rather than adding directly.
		// New addresses must be verified before being linked to the account.
		if err := queue.QueueTask(queue.TaskEmailVerify, map[string]interface{}{
			"user_id": myid,
			"email":   strings.TrimSpace(*req.Email),
		}); err != nil {
			// Log but don't fail the whole request.
			fmt.Printf("Failed to queue email verify for user %d: %v\n", myid, err)
		}
	}

	if req.Source != nil {
		db.Table("users").Where("id = ?", myid).Update("source", *req.Source)
	}

	if req.Password != nil && *req.Password != "" {
		targetID := myid
		if req.ID > 0 && req.ID != myid {
			// Permission was checked before any write, above.
			targetID = req.ID
		}

		salt := auth.GetPasswordSalt()
		hashed := auth.HashPassword(*req.Password, salt)
		uid := strconv.FormatUint(targetID, 10)
		db.Table("users_logins").Clauses(clause.OnConflict{
			DoUpdates: clause.Assignments(map[string]interface{}{
				"credentials": hashed,
				"salt":        salt,
			}),
		}).Create(map[string]interface{}{
			"userid":      targetID,
			"type":        utils.LOGIN_TYPE_NATIVE,
			"uid":         uid,
			"credentials": hashed,
			"salt":        salt,
		})
	}

	// Trustlevel mirrors the legacy V1 PHP user API endpoint.
	// A moderator (systemrole Moderator/Support/Admin) can set any trust level
	// on any user. A regular user can only self-set Basic or Declined, or
	// clear it by sending an empty string. Attempts that don't match either
	// rule must be rejected — silent-drop was the NUXT3 bug that lost
	// microvolunteering "Decline" clicks.
	if req.Trustlevel != nil {
		trustTarget := req.ID
		if trustTarget == 0 {
			trustTarget = myid
		}

		// A moderator acting on self or someone else — full permission.
		isMod := auth.IsAdminOrSupport(myid)
		if !isMod {
			var systemrole string
			db.Table("users").Select("systemrole").Where("id = ?", myid).Scan(&systemrole)
			if systemrole == utils.SYSTEMROLE_MODERATOR {
				isMod = true
			}
		}

		if isMod {
			// A moderator setting someone's trust level is a moderation status
			// change, refused while "mods" is held (section 11.3 of the lockdown
			// plan) - the self-service Basic/Declined path below is a personal
			// setting, not moderation, and stays ungated.
			if lockdown.GateMod(c, myid) {
				return nil
			}

			if *req.Trustlevel == "" {
				db.Table("users").Where("id = ?", trustTarget).Update("trustlevel", gorm.Expr("NULL"))
			} else {
				db.Table("users").Where("id = ?", trustTarget).Update("trustlevel", *req.Trustlevel)
			}
		} else {
			// Non-moderator: self only, Basic/Declined/empty only.
			if trustTarget != myid {
				return fiber.NewError(fiber.StatusForbidden, "Not authorized to set another user's trust level")
			}
			tl := *req.Trustlevel
			if tl == "" {
				db.Table("users").Where("id = ?", myid).Update("trustlevel", gorm.Expr("NULL"))
			} else if tl == "Basic" || tl == "Declined" {
				db.Table("users").Where("id = ?", myid).Update("trustlevel", tl)
			} else {
				return fiber.NewError(fiber.StatusForbidden, "Only moderators can set elevated trust levels")
			}
		}
	}

	return c.JSON(fiber.Map{"ret": 0, "status": "Success"})
}

// LimboUser soft-deletes a user — they can recover by logging back in within ~14 days.
// After the grace period, a background job calls handleForget to do GDPR erasure.
//
// @Summary Soft-delete (limbo) a user
// @Tags user
// @Produce json
// @Security BearerAuth
// @Success 200 {object} map[string]interface{}
// @Router /user [delete]
func LimboUser(c *fiber.Ctx) error {
	myid := WhoAmI(c)
	if myid == 0 {
		return fiber.NewError(fiber.StatusUnauthorized, "Not logged in")
	}

	db := database.DBConn

	// Parse the target user ID from body or query.
	var req UserDeleteRequest
	_ = c.BodyParser(&req) // Ignore parse errors - body is optional, query param fallback below.

	if req.ID == 0 {
		// Try query parameter.
		if idStr := c.Query("id"); idStr != "" {
			fmt.Sscanf(idStr, "%d", &req.ID)
		}
	}

	targetID := req.ID
	if targetID == 0 {
		// Self-delete.
		targetID = myid
	}

	if targetID != myid {
		// Admin/support purging another user: queue an immediate GDPR forget.
		// Laravel's forgetUser() wipes all personal data and sets forgotten = NOW().
		// This matches V1 PHP behaviour where support DELETE was a hard purge, not a soft limbo.
		if !auth.IsAdminOrSupport(myid) {
			return fiber.NewError(fiber.StatusForbidden, "Only admin/support can delete other users")
		}

		// Cannot delete moderators/support/admins - national systemrole now,
		// not a per-group memberships role - they must demote themselves first.
		if auth.IsModerator(targetID) {
			return fiber.NewError(fiber.StatusForbidden, "Cannot delete a moderator/owner — they must demote first")
		}

		if err := queue.QueueTask(queue.TaskUserForget, map[string]interface{}{
			"user_id": targetID,
			"reason":  "Support purge",
			"by_user": myid,
		}); err != nil {
			log.Printf("LimboUser: failed to queue user_forget for user %d: %v", targetID, err)
			return fiber.NewError(fiber.StatusInternalServerError, "Failed to queue purge")
		}

		return c.JSON(fiber.Map{"ret": 0, "status": "Success"})
	}

	// Self-delete: put the user into limbo so they can recover within ~14 days.
	// A background job (users:cleanup) will call forgetUser() after the grace period.
	if auth.IsModerator(myid) {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{
			"ret":    2,
			"status": "Please demote yourself to a member first",
		})
	}

	var spammerCount int64
	db.Table("spam_users").Where("userid = ? AND collection IN (?, ?)", myid, utils.SPAM_COLLECTION_SPAMMER, utils.SPAM_COLLECTION_PENDING_ADD).Count(&spammerCount)

	if spammerCount > 0 {
		return c.Status(fiber.StatusForbidden).JSON(fiber.Map{
			"ret":    3,
			"status": "We can't do this.",
		})
	}

	// Signal the auth middleware to skip the post-handler session check —
	// matching handleForget (session/session.go) which does the same.
	c.Locals("skipPostAuthCheck", true)

	// Soft, recoverable limbo (shared with the Unsubscribe action).
	softLimboUser(db, targetID, myid)

	// Destroy the session so the user is logged out immediately — matching
	// handleForget which does the same DELETE FROM sessions after soft-delete.
	db.Exec("DELETE FROM sessions WHERE userid = ?", targetID)

	return c.JSON(fiber.Map{"ret": 0, "status": "Success"})
}

// handleUnbounce clears the bouncing flag on a user. A regular user may unbounce
// only themselves (the self-service "Try again" button in their own Settings —
// AccountSection.vue); admin/support may unbounce anyone. This mirrors the
// self-or-admin gate on handleUserUnsubscribe.
func handleUnbounce(c *fiber.Ctx, myid uint64, req UserPostRequest) error {
	db := database.DBConn

	if req.ID == 0 {
		return fiber.NewError(fiber.StatusBadRequest, "id is required")
	}

	if req.ID != myid && !auth.IsAdminOrSupport(myid) {
		return fiber.NewError(fiber.StatusForbidden, "Only admin/support can unbounce other users")
	}

	// Clear both the user-level bouncing flag and the per-email bounced
	// timestamps, matching the canonical reset (UnbounceDomainCommand). Leaving
	// users_emails.bounced set would let processBouncedEmails re-mark the address
	// invalid and re-flag the user as bouncing.
	db.Table("users").Where("id = ?", req.ID).Update("bouncing", gorm.Expr("0"))
	db.Table("users_emails").Where("userid = ?", req.ID).Update("bounced", gorm.Expr("NULL"))

	return c.JSON(fiber.Map{"ret": 0, "status": "Success"})
}

// softLimboUser puts a user into a recoverable "limbo": it marks the account deleted
// (a 14-day grace period before users:cleanup runs forgetUser), and logs a
// User/Deleted entry. The user can recover by logging back in within the grace
// period. Shared by self-delete (DELETE /user) and the Support-tools Unsubscribe
// action (POST /user action=Unsubscribe) so both behave identically. byUser is the
// actor recorded in the log (the user themselves, or the support volunteer).
func softLimboUser(db *gorm.DB, targetID uint64, byUser uint64) {
	db.Table("users").Where("id = ?", targetID).Update("deleted", gorm.Expr("NOW()"))
	db.Table("logs").Create(map[string]interface{}{
		"timestamp": gorm.Expr("NOW()"),
		"type":      log2.LOG_TYPE_USER,
		"subtype":   log2.LOG_SUBTYPE_DELETED,
		"user":      targetID,
		"byuser":    byUser,
	})
}

// handleUserUnsubscribe puts a target user into a recoverable limbo (soft-delete)
// via the Support-tools "Unsubscribe" action. V1 parity: POST /user action=Unsubscribe
// maps to a recoverable removal (User::limbo) — NOT the hard GDPR purge that
// DELETE /user performs for support-on-another-user — so a user who unsubscribed
// by mistake (e.g. one-click email unsubscribe) can recover by logging back in.
// A regular user may unsubscribe only themselves; admin/support may unsubscribe
// anyone. (Discourse #9738.)
func handleUserUnsubscribe(c *fiber.Ctx, myid uint64, req UserPostRequest) error {
	if req.ID == 0 {
		return fiber.NewError(fiber.StatusBadRequest, "id is required")
	}

	targetID := req.ID

	if targetID != myid && !auth.IsAdminOrSupport(myid) {
		return fiber.NewError(fiber.StatusForbidden, "Only admin/support can unsubscribe other users")
	}

	softLimboUser(database.DBConn, targetID, myid)

	return c.JSON(fiber.Map{"ret": 0, "status": "Success"})
}

// systemRoleRank orders the system roles so a merge can be checked against the caller's own.
func systemRoleRank(role string) int {
	switch role {
	case utils.SYSTEMROLE_ADMIN:
		return 3
	case utils.SYSTEMROLE_SUPPORT:
		return 2
	case utils.SYSTEMROLE_MODERATOR:
		return 1
	}

	return 0
}

// MayMergeAccounts reports whether myid may merge the two accounts, or offer to. Admin may merge any
// two accounts. Everyone else is held to their own system role: the merge keeps the higher system role,
// so neither account may hold a higher system role than the person merging, which means a merge never
// raises anyone above the person doing it. Support may therefore merge anything except an Admin
// account, and a moderator cannot absorb a Support or Admin account, as source or as target. Moderators
// are one national pool, so a moderator may merge any two accounts that pass that test. Two Moderator
// accounts may be merged. A member who is not a moderator may merge nothing.
func MayMergeAccounts(myid, id1, id2 uint64) bool {
	var mine string
	database.DBConn.Table("users").Where("id = ?", myid).Limit(1).Pluck("systemrole", &mine)

	if mine == utils.SYSTEMROLE_ADMIN {
		return true
	}

	if systemRoleRank(mine) < systemRoleRank(utils.SYSTEMROLE_MODERATOR) {
		return false
	}

	var theirs []string
	database.DBConn.Table("users").Where("id IN (?, ?)", id1, id2).Pluck("systemrole", &theirs)

	if len(theirs) != 2 {
		return false
	}

	for _, r := range theirs {
		if systemRoleRank(r) > systemRoleRank(mine) {
			return false
		}
	}

	return true
}

// MayNotMergeMessage is the refusal when MayMergeAccounts says no. It says what the rule is and who can
// help, because the person who sees it has no other way to find out (SR-45GNT). Support is only ever
// refused because an Admin account is involved.
func MayNotMergeMessage(myid uint64) string {
	if auth.IsAdminOrSupport(myid) {
		return "Only an Admin can merge an Admin account."
	}

	return "You can only merge two accounts if neither is a Support or Admin account. Ask Support to merge these two."
}

// MayMergeSidesSQL is MayMergeAccounts as a SQL condition on the users rows aliased a and b, with its
// bind arguments. A list that offers merges (Related Members, and the counts on its badges) uses it so
// that it only offers a merge the server will then allow. Keep the two in step: a test checks they
// agree.
func MayMergeSidesSQL(myid uint64, a, b string) (string, []interface{}) {
	var mine string
	database.DBConn.Table("users").Where("id = ?", myid).Limit(1).Pluck("systemrole", &mine)

	if mine == utils.SYSTEMROLE_ADMIN {
		return "1 = 1", nil
	}

	if systemRoleRank(mine) < systemRoleRank(utils.SYSTEMROLE_MODERATOR) {
		return "1 = 0", nil
	}

	// Neither account may hold a higher system role than the person merging.
	allowed := []string{}
	for _, r := range []string{utils.SYSTEMROLE_USER, utils.SYSTEMROLE_MODERATOR, utils.SYSTEMROLE_SUPPORT} {
		if systemRoleRank(r) <= systemRoleRank(mine) {
			allowed = append(allowed, r)
		}
	}

	return "(" + a + ".systemrole IN ? AND " + b + ".systemrole IN ?)", []interface{}{allowed, allowed}
}

// handleMerge merges user id1 (discard) into user id2 (keep).
// UI text: "merge FROM the first user INTO the second user" → id1=discard, id2=keep.
// Moderators (including Admin/Support) can merge.
func handleMerge(c *fiber.Ctx, myid uint64, req UserPostRequest) error {
	// Early gate: must be a moderator to call this endpoint. This prevents
	// unauthenticated/regular users from probing email existence.
	if !auth.IsModerator(myid) {
		return fiber.NewError(fiber.StatusForbidden, "Only moderators can merge users")
	}

	db := database.DBConn

	// If email addresses were provided instead of user IDs, resolve them first.
	// Join to users to exclude deleted accounts (same pattern as GetUserByEmail).
	if req.ID1 == 0 && req.Email1 != "" {
		// Converted together with its
		// identical twin below (15c4586ac31e): a half-converted pair renumbers
		// the survivor's site ID, so gate (h) refuses the split state.
		result := db.Table("users").
			Select("users.id").
			Joins("INNER JOIN users_emails ON users_emails.userid = users.id").
			Where("users_emails.email = ? AND users.deleted IS NULL", req.Email1).
			Limit(1).
			Scan((*uint64)(&req.ID1))
		if result.Error != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "Database error looking up email1")
		}
		if req.ID1 == 0 {
			return fiber.NewError(fiber.StatusBadRequest, "No user found for email1")
		}
	}
	if req.ID2 == 0 && req.Email2 != "" {
		// Twin of cfcce3676000 above.
		result := db.Table("users").
			Select("users.id").
			Joins("INNER JOIN users_emails ON users_emails.userid = users.id").
			Where("users_emails.email = ? AND users.deleted IS NULL", req.Email2).
			Limit(1).
			Scan((*uint64)(&req.ID2))
		if result.Error != nil {
			return fiber.NewError(fiber.StatusInternalServerError, "Database error looking up email2")
		}
		if req.ID2 == 0 {
			return fiber.NewError(fiber.StatusBadRequest, "No user found for email2")
		}
	}

	if req.ID1 == 0 || req.ID2 == 0 {
		return fiber.NewError(fiber.StatusBadRequest, "id1 and id2 are required")
	}

	if req.ID1 == req.ID2 {
		return fiber.NewError(fiber.StatusBadRequest, "Cannot merge a user with themselves")
	}

	if !MayMergeAccounts(myid, uint64(req.ID1), uint64(req.ID2)) {
		return fiber.NewError(fiber.StatusForbidden, MayNotMergeMessage(myid))
	}

	// MergeUsersTx refuses a TrashNothing account, with another or with a Freegle account, whoever
	// asks.
	if err := MergeUsersTx(db, uint64(req.ID1), uint64(req.ID2), myid); err != nil {
		return err
	}

	return c.JSON(fiber.Map{"ret": 0, "status": "Success"})
}

// userOptedOutOfMerge reports whether a user's settings say canmerge is false.
// PHP reads it as `$settings['canmerge'] ?? TRUE`, so only a falsy value set
// explicitly counts; a missing key, null, or unreadable settings mean "may merge".
func userOptedOutOfMerge(db *gorm.DB, id uint64) bool {
	var raw string
	if err := db.Raw("SELECT COALESCE(settings, '{}') FROM users WHERE id = ?", id).Row().Scan(&raw); err != nil {
		return false
	}
	var settings map[string]interface{}
	if json.Unmarshal([]byte(raw), &settings) != nil {
		return false
	}
	switch v := settings["canmerge"].(type) {
	case bool:
		return !v
	case float64:
		return v == 0
	case string:
		return v == "" || v == "0" || v == "false"
	}
	return false
}

// MergeUsersTx merges id1 (discarded) into id2 (kept): every table's rows
// move from id1 to id2 inside one transaction, mirroring V1's User::merge,
// then id1's users row is hard-deleted after commit. byuser is recorded in
// the merge log entries.
//
// This is the only account merge. The moderator merge (handleMerge) and the
// email-verify merge (session.PatchSession, when a member confirms an address
// that belongs to another of their accounts) both come through here, so they
// move the same tables and leave the same log rows. Do not add a cut-down copy
// for a new caller: the email-verify path had one until October 2026, and it
// stranded chat rooms and wrote no log row.
// docs/developers/reference/account-merge.md says what a merge does in plain words.
func MergeUsersTx(db *gorm.DB, id1, id2, byuser uint64) error {
	// TrashNothing accounts are never merged, with each other or with a Freegle account
	// (.claude/rules/conventions.md). Only a TN id says who a TN member is, and a merge keeps one
	// account and deletes the other with whatever it held. Two accounts of one TN member are left
	// apart: the TN address goes to the one holding the id TN names (moveTNAlias), and the other
	// keeps its posts and chats. Every merge path comes through here, the email-verify one included.
	if IsTrashNothingAccount(db, id1) || IsTrashNothingAccount(db, id2) {
		return fiber.NewError(fiber.StatusBadRequest, msgMergeTrashNothing)
	}

	// Neither is a TrashNothing account, but either can still hold a TN address that is not its
	// preferred one. Two different usernames may be two members, and a merge cannot be undone.
	usernames := map[string]bool{}
	for _, id := range []uint64{id1, id2} {
		for _, username := range tnUsernames(db, id, tnPartnerDomain) {
			usernames[username] = true
		}
	}
	if len(usernames) > 1 {
		return fiber.NewError(fiber.StatusBadRequest, "These accounts hold two different TrashNothing usernames, so they may be two members, and can't be merged.")
	}

	// A member can set canmerge to false in their settings to stop their account being merged.
	// V1 and the PHP merge in iznik-batch both refuse in that case; so does this.
	if userOptedOutOfMerge(db, id1) || userOptedOutOfMerge(db, id2) {
		return fiber.NewError(fiber.StatusBadRequest, "One of these accounts has asked not to be merged.")
	}

	// All merge operations run inside a single transaction (V1 parity).
	// id1 = DISCARD (source), id2 = KEEP (destination). All data moves FROM id1 TO id2.
	tx := db.Begin()
	if tx.Error != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to start transaction")
	}

	committed := false
	defer func() {
		if !committed {
			tx.Rollback()
		}
	}()

	// ── SECTION A: emails, memberships ──────────────────────────────────────────

	// Email merge: move id1's emails to id2. id2's own dominant email must
	// survive the merge (UI: "the second user's preferred email will be the
	// preferred email of the merged user"), so id1's preferred flag is always
	// demoted first. If id2 had no preferred=1 row of its own - e.g. it was
	// never (re)set - promote id2's best candidate so id1's email cannot
	// become dominant merely by inheriting an unset flag.
	if err := tx.Table("users_emails").Where("userid = ? AND preferred = 1", id1).Update("preferred", gorm.Expr("0")).Error; err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to demote id1 preferred email")
	}
	var id2HasPreferred int64
	tx.Table("users_emails").Where("userid = ? AND preferred = 1", id2).Count(&id2HasPreferred)
	if id2HasPreferred == 0 {
		var bestEmailID uint64
		tx.Table("users_emails").Select("id").Where("userid = ?", id2).
			Order("preferred DESC, id ASC").Limit(1).Scan(&bestEmailID)
		if bestEmailID == 0 {
			// id2 has no email of its own (only reachable via merge-by-id).
			// Fall back to id1's best so the merged account isn't left with
			// zero preferred emails.
			tx.Table("users_emails").Select("id").Where("userid = ?", id1).
				Order("preferred DESC, id ASC").Limit(1).Scan(&bestEmailID)
		}
		if bestEmailID > 0 {
			if err := tx.Table("users_emails").Where("id = ?", bestEmailID).Update("preferred", gorm.Expr("1")).Error; err != nil {
				return fiber.NewError(fiber.StatusInternalServerError, "Failed to promote preferred email")
			}
		}
	}
	if err := tx.Table("users_emails").Where("userid = ?", id1).Update("userid", id2).Error; err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to merge emails")
	}

	// Site-wide member attributes (email frequency, ban, posting status) live on users, and
	// id2 keeps its own. There are no memberships to merge.

	// ── SECTION B: messages, history, chat, sessions, logins ────────────────────

	// Messages.
	if err := tx.Table("messages").Where("fromuser = ?", id1).Update("fromuser", id2).Error; err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to merge messages")
	}
	// History tables.
	tx.Table("messages_history").Where("fromuser = ?", id1).Update("fromuser", id2)
	// Log references.
	tx.Table("logs").Where("user = ?", id1).Update("user", id2)
	tx.Table("logs").Where("byuser = ?", id1).Update("byuser", id2)

	// Chat rooms: consolidated rather than blindly reassigned, so the unique key
	// on (user1, user2, chattype) cannot abort the merge and strand rooms on
	// the account about to be deleted. See mergeChatRooms in merge.go.
	if err := mergeChatRooms(tx, id2, id1); err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to merge chat rooms")
	}
	tx.Table("chat_messages").Where("userid = ?", id1).Update("userid", id2)
	// A reply question asked of id1 (chat_prompts.userid) moves with their messages. Left behind, the foreign key
	// deletes it with id1, and the reply it holds (now id2's) is delivered unasked. The held reply itself is a chat
	// message and has just moved above.
	if err := tx.Table("chat_prompts").Where("userid = ?", id1).Update("userid", id2).Error; err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to merge reply questions")
	}

	// Sessions and logins.
	tx.Clauses(clause.Update{Modifier: "IGNORE"}).Table("sessions").Where("userid = ?", id1).Update("userid", id2)
	tx.Table("users_logins").Where("userid = ?", id1).Update("userid", id2)
	tx.Clauses(clause.Update{Modifier: "IGNORE"}).Table("users_logins").Where("userid = ? AND type = 'Native'", id2).Update("uid", id2)

	// ── SECTION C: user attributes, simple tables, bans, giftaid, log entries ───

	// User attributes: take id1's values if id2 doesn't have them.
	type UserAttrs struct {
		Fullname      *string
		Firstname     *string
		Lastname      *string
		Yahooid       *string
		Systemrole    string
		Added         string
		Tnuserid      *uint64
		Postingstatus *string
	}
	var u1Attrs, u2Attrs UserAttrs
	tx.Table("users").Select("fullname, firstname, lastname, yahooid, systemrole, added, tnuserid, postingstatus").
		Where("id = ?", id1).Scan(&u1Attrs)
	tx.Table("users").Select("fullname, firstname, lastname, yahooid, systemrole, added, tnuserid, postingstatus").
		Where("id = ?", id2).Scan(&u2Attrs)

	// fullname: take id1's if id2 is NULL, skip FBUser/-owner placeholder names.
	if u1Attrs.Fullname != nil && u2Attrs.Fullname == nil {
		fn := *u1Attrs.Fullname
		isBad := strings.HasPrefix(strings.ToLower(fn), "fbuser") || strings.HasSuffix(fn, "-owner")
		if !isBad {
			tx.Table("users").Where("id = ?", id2).Update("fullname", fn)
		}
	}
	// firstname, lastname, yahooid: take id1's if id2 is NULL.
	if u1Attrs.Firstname != nil && u2Attrs.Firstname == nil {
		tx.Table("users").Where("id = ?", id2).Update("firstname", *u1Attrs.Firstname)
	}
	if u1Attrs.Lastname != nil && u2Attrs.Lastname == nil {
		tx.Table("users").Where("id = ?", id2).Update("lastname", *u1Attrs.Lastname)
	}
	if u1Attrs.Yahooid != nil && u2Attrs.Yahooid == nil {
		// yahooid is unique, so take it off id1 first or the update below fails silently.
		tx.Table("users").Where("id = ?", id1).Update("yahooid", gorm.Expr("NULL"))
		tx.Table("users").Where("id = ?", id2).Update("yahooid", *u1Attrs.Yahooid)
	}

	// systemrole: take the max (User < Moderator < Support < Admin).
	sysRoleOrder := map[string]int{utils.SYSTEMROLE_USER: 0, utils.SYSTEMROLE_MODERATOR: 1, utils.SYSTEMROLE_SUPPORT: 2, utils.SYSTEMROLE_ADMIN: 3}
	if sysRoleOrder[u1Attrs.Systemrole] > sysRoleOrder[u2Attrs.Systemrole] {
		tx.Table("users").Where("id = ?", id2).Update("systemrole", u1Attrs.Systemrole)
	}

	// postingstatus: a restriction on the absorbed account is not lost by merging into a clean
	// one. PROHIBITED beats MODERATED, which beats anything else.
	restriction := func(s *string) int {
		if s == nil {
			return 0
		}
		switch *s {
		case utils.POSTINGSTATUS_PROHIBITED:
			return 2
		case utils.POSTINGSTATUS_MODERATED:
			return 1
		}
		return 0
	}
	if restriction(u1Attrs.Postingstatus) > restriction(u2Attrs.Postingstatus) {
		tx.Table("users").Where("id = ?", id2).Update("postingstatus", *u1Attrs.Postingstatus)
	}

	// added: take the older date — read id1's added timestamp and pass it directly.
	// Use SQL DATE comparison within MySQL to avoid driver string-format issues.
	// Same
	// mechanism as the memberships LEAST() conversion above; proven by the
	// retired ormharness's updatejoin_replace_test.go
	// TestUpdateJoin_SelfJoinWithLeastExpr (removed in d22ba1d6c).
	tx.Table("users u2 JOIN users u1 ON u1.id = ?", id1).
		Clauses(clause.Set{
			{Column: clause.Column{Table: "u2", Name: "added"}, Value: gorm.Expr("LEAST(u2.added, u1.added)")},
		}).
		Where("u2.id = ?", id2).
		Updates(map[string]interface{}{})

	// lastupdated.
	tx.Table("users").Where("id = ?", id2).Update("lastupdated", gorm.Expr("NOW()"))

	// tnuserid never moves: an account holding one is a TrashNothing account, refused above.

	// Simple UPDATE IGNORE tables (V1 parity — ~25 reference tables).
	//
	// volunteering has no FK on userid (communityevents does — ON DELETE SET NULL).
	// Without this rewrite, merging id1 leaves their volunteering opportunities pointing
	// at a userid that vanishes when id1 is deleted at the end of the merge.
	//
	// This was
	// never actually runtime-varying: every one of these 41 statements runs
	// unconditionally on every call (nothing here is caller-selected), so
	// there was no dynamic SQL to begin with - only a Go slice+loop shape the
	// extractor's static analysis couldn't trace u.sql through. Unrolled into
	// 41 individual GORM calls, each a plain single-table UPDATE[ IGNORE],
	// exactly the established wave 2 idiom already used a few lines below
	// (users_banned, line ~3189). Every one of the 41 was proven (as its own
	// shape for this one site id) by the retired ormharness (shapes.json /
	// TestTier2_d5ecca066b1b, removed in d22ba1d6c).
	tx.Table("locations_excluded").Where("userid = ?", id1).Update("userid", id2)
	tx.Clauses(clause.Update{Modifier: "IGNORE"}).Table("spam_users").Where("userid = ?", id1).Update("userid", id2)
	tx.Clauses(clause.Update{Modifier: "IGNORE"}).Table("spam_users").Where("byuserid = ?", id1).Update("byuserid", id2)
	tx.Clauses(clause.Update{Modifier: "IGNORE"}).Table("users_addresses").Where("userid = ?", id1).Update("userid", id2)
	tx.Table("users_comments").Where("userid = ?", id1).Update("userid", id2)
	tx.Table("users_comments").Where("byuserid = ?", id1).Update("byuserid", id2)
	tx.Clauses(clause.Update{Modifier: "IGNORE"}).Table("users_donations").Where("userid = ?", id1).Update("userid", id2)
	tx.Table("giftaid_asks").Where("userid = ?", id1).Update("userid", id2)
	tx.Clauses(clause.Update{Modifier: "IGNORE"}).Table("users_images").Where("userid = ?", id1).Update("userid", id2)
	tx.Clauses(clause.Update{Modifier: "IGNORE"}).Table("users_invitations").Where("userid = ?", id1).Update("userid", id2)
	tx.Clauses(clause.Update{Modifier: "IGNORE"}).Table("users_nearby").Where("userid = ?", id1).Update("userid", id2)
	tx.Clauses(clause.Update{Modifier: "IGNORE"}).Table("users_notifications").Where("fromuser = ?", id1).Update("fromuser", id2)
	tx.Clauses(clause.Update{Modifier: "IGNORE"}).Table("users_notifications").Where("touser = ?", id1).Update("touser", id2)
	tx.Clauses(clause.Update{Modifier: "IGNORE"}).Table("users_nudges").Where("fromuser = ?", id1).Update("fromuser", id2)
	tx.Clauses(clause.Update{Modifier: "IGNORE"}).Table("users_nudges").Where("touser = ?", id1).Update("touser", id2)
	tx.Clauses(clause.Update{Modifier: "IGNORE"}).Table("users_push_notifications").Where("userid = ?", id1).Update("userid", id2)
	tx.Clauses(clause.Update{Modifier: "IGNORE"}).Table("users_requests").Where("userid = ?", id1).Update("userid", id2)
	tx.Clauses(clause.Update{Modifier: "IGNORE"}).Table("users_requests").Where("completedby = ?", id1).Update("completedby", id2)
	tx.Clauses(clause.Update{Modifier: "IGNORE"}).Table("users_searches").Where("userid = ?", id1).Update("userid", id2)
	tx.Clauses(clause.Update{Modifier: "IGNORE"}).Table("newsfeed").Where("userid = ?", id1).Update("userid", id2)
	tx.Clauses(clause.Update{Modifier: "IGNORE"}).Table("messages_reneged").Where("userid = ?", id1).Update("userid", id2)
	tx.Clauses(clause.Update{Modifier: "IGNORE"}).Table("users_stories").Where("userid = ?", id1).Update("userid", id2)
	tx.Clauses(clause.Update{Modifier: "IGNORE"}).Table("users_stories_likes").Where("userid = ?", id1).Update("userid", id2)
	tx.Clauses(clause.Update{Modifier: "IGNORE"}).Table("users_stories_requested").Where("userid = ?", id1).Update("userid", id2)
	tx.Clauses(clause.Update{Modifier: "IGNORE"}).Table("users_thanks").Where("userid = ?", id1).Update("userid", id2)
	tx.Clauses(clause.Update{Modifier: "IGNORE"}).Table("modnotifs").Where("userid = ?", id1).Update("userid", id2)
	tx.Clauses(clause.Update{Modifier: "IGNORE"}).Table("teams_members").Where("userid = ?", id1).Update("userid", id2)
	tx.Clauses(clause.Update{Modifier: "IGNORE"}).Table("users_aboutme").Where("userid = ?", id1).Update("userid", id2)
	tx.Clauses(clause.Update{Modifier: "IGNORE"}).Table("ratings").Where("rater = ?", id1).Update("rater", id2)
	tx.Clauses(clause.Update{Modifier: "IGNORE"}).Table("ratings").Where("ratee = ?", id1).Update("ratee", id2)
	tx.Clauses(clause.Update{Modifier: "IGNORE"}).Table("users_replytime").Where("userid = ?", id1).Update("userid", id2)
	tx.Clauses(clause.Update{Modifier: "IGNORE"}).Table("messages_promises").Where("userid = ?", id1).Update("userid", id2)
	tx.Clauses(clause.Update{Modifier: "IGNORE"}).Table("messages_by").Where("userid = ?", id1).Update("userid", id2)
	tx.Clauses(clause.Update{Modifier: "IGNORE"}).Table("trysts").Where("user1 = ?", id1).Update("user1", id2)
	tx.Clauses(clause.Update{Modifier: "IGNORE"}).Table("trysts").Where("user2 = ?", id1).Update("user2", id2)
	tx.Clauses(clause.Update{Modifier: "IGNORE"}).Table("isochrones_users").Where("userid = ?", id1).Update("userid", id2)
	tx.Clauses(clause.Update{Modifier: "IGNORE"}).Table("microactions").Where("userid = ?", id1).Update("userid", id2)
	// The record of which experiment arm a send used. A merge must not depend on an analytics table,
	// so a table that has not been created yet is skipped. A row that clashes with one the surviving
	// account already has stays where it is.
	if tx.Migrator().HasTable("ux_experiment_exposures") {
		tx.Clauses(clause.Update{Modifier: "IGNORE"}).Table("ux_experiment_exposures").Where("userid = ?", id1).Update("userid", id2)
	}
	// Marks of interest in a post: where both accounts marked the same post the kept account's mark stays,
	// and the discarded account's is removed with the rest of its rows.
	if tx.Migrator().HasTable("messages_interested") {
		tx.Clauses(clause.Update{Modifier: "IGNORE"}).Table("messages_interested").Where("userid = ?", id1).Update("userid", id2)
		tx.Table("messages_interested").Where("userid = ?", id1).Delete(nil)
	}
	tx.Clauses(clause.Update{Modifier: "IGNORE"}).Table("ux_prompt_responses").Where("userid = ?", id1).Update("userid", id2)
	// Where both had answered the same question the IGNORE left id1's answer behind, and id1 is
	// about to be deleted. It would belong to nobody, out of reach of forget-me and the data
	// export for id2, and still counted as a second answer from one person. id2's answer wins.
	tx.Table("ux_prompt_responses").Where("userid = ?", id1).Delete(nil)
	tx.Table("volunteering").Where("userid = ?", id1).Update("userid", id2)
	tx.Table("volunteering").Where("deletedby = ?", id1).Update("deletedby", id2)
	tx.Table("volunteering").Where("heldby = ?", id1).Update("heldby", id2)
	tx.Table("communityevents").Where("userid = ?", id1).Update("userid", id2)
	tx.Table("communityevents").Where("heldby = ?", id1).Update("heldby", id2)

	// Bans: a ban is site-wide on users now. id2 keeps its own; otherwise it inherits id1's.
	// keep-raw: multi-table UPDATE copying the ban columns from one row to another, which GORM does not render
	tx.Exec("UPDATE users u2 JOIN users u1 ON u1.id = ? SET u2.banned = u1.banned, u2.bannedby = u1.bannedby "+
		"WHERE u2.id = ? AND u2.banned IS NULL AND u1.banned IS NOT NULL", id1, id2)

	// Giftaid: keep the most favourable declaration (V1 parity).
	giftaidWeight := map[string]int{
		"Past4YearsAndFuture": 0,
		"Since":               1,
		"Future":              2,
		"This":                3,
		"Declined":            4,
	}
	type MergeGiftaidRow struct {
		ID     uint64
		Period string
	}
	var giftaids []MergeGiftaidRow
	tx.Table("giftaid").Select("id, period").Where("userid IN (?, ?)", id1, id2).Scan(&giftaids)
	if len(giftaids) > 0 {
		best := giftaids[0]
		for _, g := range giftaids[1:] {
			gw, ok := giftaidWeight[g.Period]
			if !ok {
				gw = 99
			}
			bw, ok2 := giftaidWeight[best.Period]
			if !ok2 {
				bw = 99
			}
			if gw < bw {
				best = g
			}
		}
		for _, g := range giftaids {
			if g.ID != best.ID {
				tx.Table("giftaid").Where("id = ?", g.ID).Delete(nil)
			}
		}
		tx.Table("giftaid").Where("id = ?", best.ID).Update("userid", id2)
	}

	// Merge log entries (two entries, one per user — V1 parity).
	logText := fmt.Sprintf("Merged %d into %d", id1, id2)
	tx.Table("logs").Create(map[string]interface{}{
		"user":      id1,
		"byuser":    byuser,
		"type":      log2.LOG_TYPE_USER,
		"subtype":   log2.LOG_SUBTYPE_MERGED,
		"text":      logText,
		"timestamp": gorm.Expr("NOW()"),
	})
	tx.Table("logs").Create(map[string]interface{}{
		"user":      id2,
		"byuser":    byuser,
		"type":      log2.LOG_TYPE_USER,
		"subtype":   log2.LOG_SUBTYPE_MERGED,
		"text":      logText,
		"timestamp": gorm.Expr("NOW()"),
	})

	// ── Commit ──────────────────────────────────────────────────────────────────
	if err := tx.Commit().Error; err != nil {
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to commit merge")
	}
	committed = true

	// Hard-delete id1 AFTER commit (V1 parity: DELETE FROM users WHERE id = ?).
	// Table()+Delete(nil) carries no
	// model, so User.Deleted (a plain *time.Time, not gorm.DeletedAt) can never
	// turn this into a soft-delete UPDATE.
	// A deadlock here would leave the merged-away account behind, so run it again.
	_ = database.RetryOnDeadlock("merge delete", func() error {
		return db.Table("users").Where("id = ?", id1).Delete(nil).Error
	})

	// A moderator's Discourse account may be linked to the account that just went. Move it to the
	// kept one now, in the background, rather than at their next sign-in, so their email and name
	// keep updating. Only moderators have Discourse accounts, so members cost one query.
	if sso.IsModerator(id2) {
		go func() {
			if _, err := sso.RelinkMerged(id2); err != nil {
				log.Printf("[Merge] Discourse relink for %d failed: %v", id2, err)
			}
		}()
	}

	return nil
}

// All endpoints in this file are mod-only: the caller must be a moderator.
// Each returns a flat array — no nested enrichment.

func requireModOfUser(c *fiber.Ctx) (myid, targetid uint64, err error) {
	myid = WhoAmI(c)
	if myid == 0 {
		return 0, 0, fiber.NewError(fiber.StatusUnauthorized, "Not logged in")
	}
	targetid, parseErr := strconv.ParseUint(c.Params("id"), 10, 64)
	if parseErr != nil || targetid == 0 {
		return 0, 0, fiber.NewError(fiber.StatusBadRequest, "Invalid user ID")
	}
	if !auth.IsModerator(myid) {
		return 0, 0, fiber.NewError(fiber.StatusForbidden, "Not a moderator for this user")
	}
	return myid, targetid, nil
}

// GetUserChatrooms returns chat rooms for a target user.
//
// @Summary Get chat rooms for a user (mod-only)
// @Tags user
// @Router /api/user/{id}/chatrooms [get]
func GetUserChatrooms(c *fiber.Ctx) error {
	_, targetid, err := requireModOfUser(c)
	if err != nil {
		return err
	}

	db := database.DBConn

	type ChatroomRow struct {
		ID       uint64     `json:"id"`
		Chattype string     `json:"chattype"`
		User1    uint64     `json:"user1"`
		User2    uint64     `json:"user2"`
		Lastdate *time.Time `json:"lastdate"`
	}

	var rooms []ChatroomRow
	db.Table("chat_rooms").Select("id, chattype, user1, user2, latestmessage AS lastdate").
		Where("(user1 = ? OR user2 = ?)", targetid, targetid).Order("latestmessage DESC").Scan(&rooms)

	if rooms == nil {
		rooms = []ChatroomRow{}
	}

	return c.JSON(rooms)
}

// GetUserEmailHistory returns recent emails sent to a user.
//
// @Summary Get email history for a user (mod-only)
// @Tags user
// @Router /api/user/{id}/emailhistory [get]
func GetUserEmailHistory(c *fiber.Ctx) error {
	_, targetid, err := requireModOfUser(c)
	if err != nil {
		return err
	}

	db := database.DBConn

	type EmailHistoryRow struct {
		ID        uint64     `json:"id"`
		Timestamp *time.Time `json:"timestamp"`
		Eximid    *string    `json:"eximid"`
		From      *string    `json:"from"`
		To        *string    `json:"to"`
		Subject   *string    `json:"subject"`
		Status    *string    `json:"status"`
	}

	var emails []EmailHistoryRow
	db.Table("logs_emails").Select("id, timestamp, eximid, `from`, `to`, subject, status").
		Where("userid = ?", targetid).Order("id DESC").Limit(100).Scan(&emails)

	if emails == nil {
		emails = []EmailHistoryRow{}
	}

	return c.JSON(emails)
}

// GetUserBans returns ban records for a user.
//
// @Summary Get bans for a user (mod-only)
// @Tags user
// @Router /api/user/{id}/bans [get]
func GetUserBans(c *fiber.Ctx) error {
	_, targetid, err := requireModOfUser(c)
	if err != nil {
		return err
	}

	db := database.DBConn

	type BanRow struct {
		Date    *time.Time `json:"date"`
		Byuser  *uint64    `json:"byuser"`
		Byemail *string    `json:"byemail"`
	}

	// A ban is a site-wide column on users now, not a row per community.
	var bans []BanRow
	db.Table("users u").
		Select("u.banned AS date, u.bannedby AS byuser, "+
			"(SELECT ue.email FROM users_emails ue WHERE ue.userid = u.bannedby AND ue.preferred = 1 LIMIT 1) AS byemail").
		Where("u.id = ? AND u.banned IS NOT NULL", targetid).
		Scan(&bans)

	if bans == nil {
		bans = []BanRow{}
	}

	return c.JSON(bans)
}

// GetUserNewsfeed returns ChitChat posts by a user.
//
// @Summary Get newsfeed posts for a user (mod-only)
// @Tags user
// @Router /api/user/{id}/newsfeed [get]
func GetUserNewsfeed(c *fiber.Ctx) error {
	_, targetid, err := requireModOfUser(c)
	if err != nil {
		return err
	}

	db := database.DBConn

	type NewsfeedRow struct {
		ID        uint64     `json:"id"`
		Timestamp *time.Time `json:"timestamp"`
		Message   *string    `json:"message"`
		Hidden    *time.Time `json:"hidden"`
		Hiddenby  *uint64    `json:"hiddenby"`
		Deleted   *time.Time `json:"deleted"`
		Deletedby *uint64    `json:"deletedby"`
	}

	var posts []NewsfeedRow
	db.Table("newsfeed").Select("id, timestamp, message, hidden, hiddenby, deleted, deletedby").
		Where("userid = ?", targetid).Order("id DESC").Scan(&posts)

	if posts == nil {
		posts = []NewsfeedRow{}
	}

	return c.JSON(posts)
}

// GetUserReplies returns messages the user has replied to (expressed interest in).
//
// @Summary Get messages a user replied to (mod-only)
// @Tags user
// @Router /api/user/{id}/replies [get]
func GetUserReplies(c *fiber.Ctx) error {
	_, targetid, err := requireModOfUser(c)
	if err != nil {
		return err
	}

	msgtype := c.Query("type")

	db := database.DBConn
	start := time.Now().AddDate(0, 0, -utils.OPEN_AGE).Format("2006-01-02")

	type ReplyRow struct {
		ID      uint64  `json:"id"`
		Subject string  `json:"subject"`
		Type    string  `json:"type"`
		Arrival string  `json:"arrival"`
		Outcome *string `json:"outcome"`
	}

	// msgtype!="" is
	// the only toggle - 2 possible rendered forms, both proven by the retired
	// ormharness (shapes.json / TestTier3Shapes_395499023142, removed in
	// d22ba1d6c).
	whereSQL := "cm.userid = ? AND cm.date > ? AND cm.refmsgid IS NOT NULL AND cm.type = ?"
	whereArgs := []interface{}{targetid, start, utils.CHAT_MESSAGE_INTERESTED}
	if msgtype != "" {
		whereSQL += " AND m.type = ?"
		whereArgs = append(whereArgs, msgtype)
	}

	// One row per post. messages_outcomes holds a row per outcome, so the subquery takes the
	// most recent, as GetUserMessageHistory does; arrival is the post's own clock.
	tx := db.Table("chat_messages cm").
		Select("m.id, m.subject, m.type, m.arrival AS arrival, "+
			"(SELECT mo.outcome FROM messages_outcomes mo WHERE mo.msgid = m.id "+
			"ORDER BY mo.timestamp DESC LIMIT 1) AS outcome").
		Joins("INNER JOIN messages m ON m.id = cm.refmsgid").
		Where(whereSQL, whereArgs...).
		Group("m.id, m.subject, m.type, m.arrival")

	var replies []ReplyRow
	tx.Order("arrival DESC").Limit(100).Scan(&replies)

	if replies == nil {
		replies = []ReplyRow{}
	}

	return c.JSON(replies)
}

// GetUserLogins returns login history for a user.
//
// @Summary Get login history for a user (mod-only)
// @Tags user
// @Router /api/user/{id}/logins [get]
func GetUserLogins(c *fiber.Ctx) error {
	_, targetid, err := requireModOfUser(c)
	if err != nil {
		return err
	}

	db := database.DBConn

	type LoginRow struct {
		ID         uint64     `json:"id"`
		Userid     uint64     `json:"userid"`
		Type       string     `json:"type"`
		Added      *time.Time `json:"added"`
		Lastaccess *time.Time `json:"lastaccess"`
	}

	var logins []LoginRow
	db.Table("users_logins").Select("id, userid, type, added, lastaccess").
		Where("userid = ?", targetid).Order("lastaccess DESC").Limit(50).Scan(&logins)

	if logins == nil {
		logins = []LoginRow{}
	}

	return c.JSON(logins)
}

// TrashNothingSQL is a SQL condition that is true when the users row aliased as alias is a
// TrashNothing member, by the same definition as IsTrashNothingAccount.
func TrashNothingSQL(alias string) string {
	return "(" + alias + ".tnuserid IS NOT NULL OR EXISTS (SELECT 1 FROM users_emails tne WHERE tne.userid = " +
		alias + ".id AND tne.preferred = 1 AND tne.email LIKE '%@user.trashnothing.com'))"
}

// msgMergeTrashNothing is MergeUsersTx's refusal of a TrashNothing account.
const msgMergeTrashNothing = "TrashNothing accounts can't be merged, with each other or with a Freegle account. Add a note to each to say they are the same person."

// MergeableSidesSQL is a SQL condition that is true when the users rows aliased a and b
// could be merged: MergeUsersTx refuses any merge with a TrashNothing account in it, so a
// related-members pair with one is a pair a moderator can do nothing with.
func MergeableSidesSQL(a, b string) string {
	return "(NOT " + TrashNothingSQL(a) + " AND NOT " + TrashNothingSQL(b) + ")"
}

// IsTrashNothingAccount reports whether the user is a TrashNothing member: stamped with a
// tnuserid, or with a TrashNothing address as their preferred email. A non-preferred
// TrashNothing address does not count, since volunteers may also use TrashNothing. Same
// definition as the membership package's, which this package cannot import.
func IsTrashNothingAccount(db *gorm.DB, userid uint64) bool {
	var stamped int64
	db.Table("users").Where("id = ? AND tnuserid IS NOT NULL", userid).Count(&stamped)
	if stamped > 0 {
		return true
	}

	var tnPreferred int64
	db.Table("users_emails").
		Where("userid = ? AND preferred = 1 AND email LIKE ?", userid, "%@user.trashnothing.com").
		Count(&tnPreferred)
	return tnPreferred > 0
}
