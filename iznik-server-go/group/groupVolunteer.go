package group

import (
	"encoding/json"
	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/user"
	"github.com/freegle/iznik-server-go/utils"
)

func (GroupVolunteer) TableName() string { return "groupvolunteers" }

type GroupVolunteer struct {
	ID           uint64           `json:"id" gorm:"primary_key"`
	Userid       uint64           `json:"userid"`
	Firstname    string           `json:"firstname"`
	Lastname     string           `json:"lastname"`
	Fullname     string           `json:"fullname"`
	Displayname  string           `json:"displayname"`
	Lastaccess   *string          `json:"lastaccess,omitempty"`
	Added        *string          `json:"added,omitempty"`
	Role         string           `json:"role,omitempty"`
	Profileid    uint64           `json:"-"`
	Url          string           `json:"-"`
	Archived     int              `json:"-"`
	Profile      user.UserProfile `json:"profile" gorm:"-"`
	Showmod      bool             `json:"-"`
	Externaluid  string           `json:"externaluid"`
	Ouruid       string           `json:"ouruid"`
	Externalmods json.RawMessage  `json:"externalmods"`
}

func GetGroupVolunteers(id uint64) []GroupVolunteer {
	var ret []GroupVolunteer
	var all []GroupVolunteer

	db := database.DBConn

	// This list is public, so it carries only what the community page shows: no address and no
	// membership settings.
	//
	// Get most recent profile.
	//
	// showmod setting defaults true.
	db.Table("memberships").
		Select("memberships.userid AS id, ui.id AS profileid, ui.url AS url, ui.archived, ui.externaluid, ui.externalmods, "+
			"CASE WHEN users.fullname IS NOT NULL THEN users.fullname ELSE CONCAT(users.firstname, ' ', users.lastname) END AS displayname, "+
			"CASE WHEN JSON_EXTRACT(users.settings, '$.showmod') IS NULL THEN 1 ELSE JSON_EXTRACT(users.settings, '$.showmod') END AS showmod, "+
			"users.lastaccess, memberships.added, memberships.role").
		Joins("LEFT JOIN users_images ui ON ui.id = ( SELECT MAX(ui2.id) minid FROM users_images ui2 WHERE ui2.userid = memberships.userid )").
		Joins("INNER JOIN users ON users.id = memberships.userid").
		Where("groupid = ? AND role IN (?, ?)", id, utils.ROLE_MODERATOR, utils.ROLE_OWNER).
		Scan(&all)

	for ix, r := range all {
		if r.Showmod {
			thisone := all[ix]
			user.ProfileSetPath(r.Profileid, r.Url, r.Externaluid, r.Externalmods, r.Archived, &thisone.Profile)
			ret = append(ret, thisone)
		}
	}

	return ret
}
