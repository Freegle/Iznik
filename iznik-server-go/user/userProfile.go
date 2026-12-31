package user

import (
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/misc"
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
// photo when they show it and the account is not deleted, otherwise the default picture. It is
// never built from their email address, as a Gravatar address would be, because that would give
// the address's hash to whoever sees the picture. Some stored profile rows are themselves
// Gravatar addresses, so those get the default picture too.
func MailAvatarURL(id uint64) string {
	var row struct {
		Deleted *time.Time
	}
	database.DBConn.Table("users").Select("deleted").Where("id = ?", id).Scan(&row)

	if row.Deleted == nil {
		record := GetProfileRecord(id)
		if record.Profileid > 0 && record.Useprofile {
			var profile UserProfile
			ProfileSetPath(record.Profileid, record.Url, record.Externaluid, record.Externalmods, record.Archived, &profile)
			if profile.Paththumb != "" && !strings.Contains(profile.Paththumb, "gravatar.com") {
				return profile.Paththumb
			}
		}
	}

	imageDomain := os.Getenv("IMAGE_DOMAIN")
	if imageDomain == "" {
		imageDomain = "images.ilovefreegle.org"
	}
	return "https://" + imageDomain + "/defaultprofile.png"
}
