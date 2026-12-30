package session

import (
	"fmt"
	stdlog "log"
	"os"
	"strings"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/emailhygiene"
	"github.com/freegle/iznik-server-go/user"
	"github.com/golang-jwt/jwt/v4"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Our own app ids with the social sign-in providers. They are public: the website and the apps
// carry them (FACEBOOK_APPID in iznik-nuxt3/config.js, and the bundle ids of the two iOS apps, the
// only places with an Apple button). FACEBOOK_APP_ID and APPLE_CLIENT_IDS replace them when set.
const (
	OurFacebookAppID  = "134980666550322"
	OurAppleClientIDs = "org.ilovefreegle.iphone,org.ilovefreegle.modtools"
)

// emailUnverified reports whether a provider said, in so many words, that it has not verified
// the address. Providers send a string ("false") or a boolean. Absent is not unverified: older
// tokens and some providers leave the claim out.
func emailUnverified(v interface{}) bool {
	switch x := v.(type) {
	case string:
		return strings.EqualFold(x, "false")
	case bool:
		return !x
	}
	return false
}

// ourAppIDs returns the app ids a provider's token may have been issued to: the comma-separated
// list named by the environment variable, or our own ids when it is not set.
func ourAppIDs(envName, ours string) []string {
	split := func(list string) []string {
		var ids []string
		for _, id := range strings.Split(list, ",") {
			if id = strings.TrimSpace(id); id != "" {
				ids = append(ids, id)
			}
		}
		return ids
	}
	if ids := split(os.Getenv(envName)); len(ids) > 0 {
		return ids
	}
	return split(ours)
}

// audienceAllowed checks the aud claim of a verified token against the app ids it may have been
// issued to. The signature only shows the provider issued the token; aud shows it was issued to us.
// A token that names no app, or an empty list, is refused.
func audienceAllowed(claims jwt.MapClaims, allowed []string) bool {
	var got []string
	switch aud := claims["aud"].(type) {
	case string:
		got = []string{aud}
	case []interface{}:
		for _, a := range aud {
			if str, ok := a.(string); ok {
				got = append(got, str)
			}
		}
	}

	for _, g := range got {
		for _, a := range allowed {
			if g == a {
				return true
			}
		}
	}
	return false
}

// saveProfileImage inserts a profile picture URL for a user.
// GetProfileRecord uses ORDER BY id DESC LIMIT 1, so the latest INSERT is always shown.
// Only called when a real (non-silhouette) picture URL is available.
//
// Golden column order (userid, url,
// default, contenttype) is not alphabetical, but normaliseColumnOrder sorted
// both sides' columns together with their values before comparing
// (the retired ormharness's normalise_test.go
// TestNormaliseColumnOrder_Insert, removed in d22ba1d6c); the two
// literal values (0, 'image/jpeg') go through gorm.Expr so they render inline
// rather than as binds.
func saveProfileImage(userID uint64, pictureURL string) {
	if pictureURL == "" {
		return
	}
	database.DBConn.Table("users_images").Create(map[string]interface{}{
		"userid":      userID,
		"url":         pictureURL,
		"default":     gorm.Expr("0"),
		"contenttype": gorm.Expr("'image/jpeg'"),
	})
}

// socialMatchOrCreate finds an existing user by email or social login UID,
// creates a new one if needed, and returns the user ID.
// loginType should be utils.LOGIN_TYPE_GOOGLE or utils.LOGIN_TYPE_FACEBOOK.
func socialMatchOrCreate(loginType, uid, email, firstname, lastname, fullname string) (uint64, error) {
	db := database.DBConn

	var emailUserID uint64
	var loginUserID uint64
	similarAddress := false

	// Find existing user by email. The database ignores accents when it compares, so the row it finds
	// can be for a different mailbox. Only the same address says this is the same member.
	if email != "" {
		var match struct {
			ID    uint64
			Email string
		}
		db.Table("users u").
			Select("u.id, ue.email").
			Joins("JOIN users_emails ue ON ue.userid = u.id").
			Where("ue.email = ?", email).
			Limit(1).
			Scan(&match)
		if user.SameEmailAddress(match.Email, email) {
			emailUserID = match.ID
		} else {
			similarAddress = match.ID > 0
		}
	}

	// Find existing user by social login UID.
	db.Table("users_logins").Select("userid").Where("type = ? AND uid = ?", loginType, uid).
		Limit(1).Scan(&loginUserID)

	// If both found and different, log it but pick the email user (PHP parity).
	if emailUserID > 0 && loginUserID > 0 && emailUserID != loginUserID {
		stdlog.Printf("Social login conflict: %s uid=%s matches user %d but email %s matches user %d; using email user",
			loginType, uid, loginUserID, email, emailUserID)
	}

	// Pick the user ID: prefer email match, then login match.
	userID := emailUserID
	if userID == 0 {
		userID = loginUserID
	}

	// If we found a user by email but not by social login, check for TN user.
	if userID > 0 && loginUserID == 0 {
		var tnUserID *uint64
		db.Table("users").Select("tnuserid").Where("id = ?", userID).Scan(&tnUserID)
		if tnUserID != nil && *tnUserID > 0 {
			return 0, fmt.Errorf("user %d is a TN user and cannot use %s login", userID, loginType)
		}
	}

	if userID == 0 && similarAddress {
		// The address cannot be stored beside the one it resembles (users_emails.email is unique
		// under the same comparison), so an account made here would have no address.
		return 0, fmt.Errorf("the %s address is too close to one another member has", loginType)
	}

	if userID == 0 {
		// Create new user.  Use the underlying sql.DB to get LastInsertId()
		// directly from the MySQL protocol response — never issue a separate
		// SELECT LAST_INSERT_ID() as it's unsafe under parallel load (GORM's
		// connection pool may assign a different connection).
		//
		// Table()+map
		// Create reads the generated id back from the SAME sql.Result the
		// INSERT returned (gorm.io/gorm/callbacks/create.go), writing it
		// into the map under "@id" - no separate connection-scoped query,
		// so no connection to lose. Proven against the real database in
		// test/insertid_gorm_writeback_test.go. Column order in the map
		// doesn't matter
		// either way: the retired ormharness's normaliseColumnOrder (removed
		// in d22ba1d6c) paired each column
		// with its value before comparing against the golden.
		row := map[string]interface{}{
			"fullname":  fullname,
			"firstname": firstname,
			"lastname":  lastname,
			"added":     gorm.Expr("NOW()"),
		}
		if err := db.Table("users").Create(row).Error; err != nil {
			return 0, fmt.Errorf("failed to create user: %w", err)
		}

		lastID, _ := row["@id"].(int64)
		if lastID == 0 {
			return 0, fmt.Errorf("failed to get new user ID")
		}
		userID = uint64(lastID)

		// Add email if provided.
		// Golden column order not
		// alphabetical, but normaliseColumnOrder handled the map-Create
		// reorder; see the retired ormharness's normalise_test.go
		// TestNormaliseColumnOrder_Insert (removed in d22ba1d6c).
		if email != "" {
			// Observe only. Addresses here come from Google/Facebook/Apple and
			// should be clean; if one is not, the source tag says so and the
			// signup theory is wrong.
			emailhygiene.Report(email, "session.socialAuth", userID)
			canon := user.CanonicalizeEmail(email)
			db.Table("users_emails").Create(map[string]interface{}{
				"userid":    userID,
				"email":     email,
				"preferred": gorm.Expr("0"),
				"validated": gorm.Expr("NOW()"),
				"canon":     canon,
				"backwards": user.ReverseString(canon),
			})
		}

		// Add social login record.
		db.Table("users_logins").Clauses(clause.Insert{Modifier: "IGNORE"}).Create(map[string]interface{}{
			"userid": userID,
			"type":   loginType,
			"uid":    uid,
		})
	} else {
		// User exists. Ensure they have the email and social login records.
		if email != "" && emailUserID == 0 {
			// They logged in via social UID but we don't have this email yet.
			canon := user.CanonicalizeEmail(email)
			db.Table("users_emails").Clauses(clause.Insert{Modifier: "IGNORE"}).Create(map[string]interface{}{
				"userid":    userID,
				"email":     email,
				"preferred": gorm.Expr("0"),
				"validated": gorm.Expr("NOW()"),
				"canon":     canon,
				"backwards": user.ReverseString(canon),
			})
		}

		if loginUserID == 0 {
			// They were found by email but don't have a social login record yet.
			db.Table("users_logins").Clauses(clause.Insert{Modifier: "IGNORE"}).Create(map[string]interface{}{
				"userid": userID,
				"type":   loginType,
				"uid":    uid,
			})
		}
	}

	// Update last access on the social login record.
	db.Table("users_logins").Where("userid = ? AND type = ?", userID, loginType).
		Update("lastaccess", gorm.Expr("NOW()"))

	// Update name if missing.
	// None of these three assignments
	// reference another assigned column (all plain binds), so the SET order is
	// not load-bearing and GORM's alphabetical Updates(map) order is safe;
	// see the retired check-set-order.sh / setOrderIsLoadBearing (removed in
	// d22ba1d6c).
	if fullname != "" {
		db.Table("users").Where("id = ? AND (fullname IS NULL OR fullname = '')", userID).
			Updates(map[string]interface{}{
				"firstname": firstname,
				"lastname":  lastname,
				"fullname":  fullname,
			})
	}

	return userID, nil
}
