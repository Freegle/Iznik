package user

import (
	"encoding/json"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/misc"
	"github.com/freegle/iznik-server-go/utils"
)

type UserProfile struct {
	ID           uint64          `json:"id" gorm:"primary_key"`
	Userid       uint64          `json:"-"`
	Path         string          `json:"path"`
	Paththumb    string          `json:"paththumb"`
	Ours         bool            `json:"ours"`
	Externaluid  string          `json:"externaluid"`
	Ouruid       string          `json:"ouruid"`
	Externalmods json.RawMessage `json:"externalmods"`
}

func ProfileSetPath(profileid uint64, url string, externaluid string, externalmods json.RawMessage, archived int, profile *UserProfile) {
	profile.ID = profileid

	if len(url) > 0 {
		// External.
		profile.Path = url
		profile.Paththumb = url
		profile.Ours = false
	} else if len(externaluid) > 0 {
		// Uploadcare is retired; every uid in circulation is a freegletusd- one. Ouruid is still
		// returned alongside the path for client code that reads it.
		if strings.Contains(externaluid, "freegletusd-") {
			profile.Ouruid = externaluid
			profile.Externalmods = externalmods
			profile.Path = misc.GetImageDeliveryUrl(externaluid, string(externalmods))
			profile.Paththumb = misc.GetImageDeliveryUrl(externaluid, string(externalmods))
		}
	} else if archived > 0 {
		// Archived.
		profile.Path, profile.Paththumb = misc.ArchivedImageUrls("uimg", profileid)
		profile.Ours = true
	} else {
		// Still in DB.
		profile.Path = "https://" + os.Getenv("IMAGE_DOMAIN") + "/uimg_" + strconv.FormatUint(profileid, 10) + ".jpg"
		profile.Paththumb = "https://" + os.Getenv("IMAGE_DOMAIN") + "/tuimg_" + strconv.FormatUint(profileid, 10) + ".jpg"
		profile.Ours = true
	}
}

// MailAvatarURL is the picture shown for a member in mail and in AMP chat. It is their profile
// photo when they show it and the account is not deleted, otherwise the avatar the site draws from
// the name it shows for them. It is never a Gravatar address, which would give a hash of their
// email address to whoever sees the picture. Some stored profile rows are themselves Gravatar
// addresses, so those members get the drawn avatar too.
func MailAvatarURL(id uint64) string {
	db := database.DBConn
	var row struct {
		ID      uint64
		Deleted *time.Time
		Name    string
	}
	db.Table("users").
		Select("id, deleted, COALESCE(NULLIF(fullname, ''), TRIM(CONCAT(COALESCE(firstname, ''), ' ', COALESCE(lastname, '')))) AS name").
		Where("id = ?", id).
		Scan(&row)

	name := "Deleted User #" + strconv.FormatUint(id, 10)

	if row.ID != 0 && row.Deleted == nil {
		record := GetProfileRecord(id)
		if record.Profileid > 0 && record.Useprofile {
			var profile UserProfile
			ProfileSetPath(record.Profileid, record.Url, record.Externaluid, record.Externalmods, record.Archived, &profile)
			if profile.Paththumb != "" && !strings.Contains(profile.Paththumb, "gravatar.com") {
				return profile.Paththumb
			}
		}

		name = utils.TidyName(row.Name)
		if isSuspiciousName(name) {
			name = SanitizeDisplayName(name, IsNameExempt(db, id))
		}
	}

	return avatarServer() + "/" + url.PathEscape(name) + ".png"
}

// avatarServer is where the avatar route (avatar.GetAvatar) is reached from outside. The batch
// reads the same setting for the avatars it puts in mail.
func avatarServer() string {
	if base := os.Getenv("FREEGLE_AVATAR_SERVER_URL"); base != "" {
		return strings.TrimRight(base, "/")
	}
	return "https://api.ilovefreegle.org/avatar"
}
