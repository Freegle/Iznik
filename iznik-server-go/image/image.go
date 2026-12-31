package image

import (
	"encoding/json"
	"fmt"
	stdlog "log"
	"os"
	"strconv"
	"strings"

	"github.com/freegle/iznik-server-go/auth"
	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/lockdown"
	"github.com/freegle/iznik-server-go/misc"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
)

// imageTypeConfig maps imgtype names to their database table and parent ID column.
type imageTypeConfig struct {
	Table    string
	IDColumn string
	// TrustStoredContentType says whether a row's stored contenttype can be
	// believed when serving a legacy `data` blob. It is NOT "does this table
	// have the column" - all ten do, NOT NULL with no default - and it does NOT
	// control whether doCreate writes contenttype, which it always does. Message
	// is false because historic messages_attachments rows were written without it
	// (see below), so their stored value is blank and must not be served as a
	// Content-Type.
	TrustStoredContentType bool
}

var typeConfigs = map[string]imageTypeConfig{
	"Message":        {Table: "messages_attachments", IDColumn: "msgid", TrustStoredContentType: false},
	"Group":          {Table: "groups_images", IDColumn: "groupid", TrustStoredContentType: true},
	"Newsletter":     {Table: "newsletters_images", IDColumn: "articleid", TrustStoredContentType: true},
	"CommunityEvent": {Table: "communityevents_images", IDColumn: "eventid", TrustStoredContentType: true},
	"Volunteering":   {Table: "volunteering_images", IDColumn: "opportunityid", TrustStoredContentType: true},
	"ChatMessage":    {Table: "chat_images", IDColumn: "chatmsgid", TrustStoredContentType: true},
	"User":           {Table: "users_images", IDColumn: "userid", TrustStoredContentType: true},
	"Newsfeed":       {Table: "newsfeed_images", IDColumn: "newsfeedid", TrustStoredContentType: true},
	"Story":          {Table: "users_stories_images", IDColumn: "storyid", TrustStoredContentType: true},
}

// PostRequest handles all POST /image operations.
// The operation is determined by which fields are present:
// - externaluid present → create new attachment
// - id + rotate present → rotate existing attachment
type PostRequest struct {
	// Create fields
	ExternalUID  string          `json:"externaluid"`
	ExternalMods json.RawMessage `json:"externalmods"`
	Hash         string          `json:"hash"`

	// Rotate fields
	ID     uint64 `json:"id"`
	Rotate *int   `json:"rotate"`

	// Type resolution: either imgtype string or boolean flags
	ImgType        string `json:"imgtype"`
	Type           string `json:"type"` // Alternative field name for imgtype
	MsgID          uint64 `json:"msgid"`
	GroupID        uint64 `json:"groupid"`
	CommunityEvent any    `json:"communityevent"` // Can be uint64 (parent ID) or bool (type flag)
	Volunteering   any    `json:"volunteering"`   // Can be uint64 (parent ID) or bool (type flag)
	ChatMessage    uint64 `json:"chatmessage"`
	UserID         any    `json:"user"` // Can be uint64 (parent ID) or bool (type flag)
	Newsfeed       uint64 `json:"newsfeed"`
	Story          any    `json:"story"` // Can be bool (type flag)
	Newsletter     uint64 `json:"newsletter"`
}

// resolveType determines the image type from the various possible request formats.
func (req *PostRequest) resolveType() string {
	if req.ImgType != "" {
		return req.ImgType
	}
	if req.Type != "" {
		return req.Type
	}
	// Check boolean flags used by rotation calls.
	if isTruthy(req.CommunityEvent) {
		return "CommunityEvent"
	}
	if isTruthy(req.Volunteering) {
		return "Volunteering"
	}
	if isTruthy(req.UserID) {
		return "User"
	}
	if isTruthy(req.Story) {
		return "Story"
	}
	return "Message"
}

// resolveParentID determines the parent entity ID from the request.
func (req *PostRequest) resolveParentID() uint64 {
	switch req.resolveType() {
	case "Message":
		return req.MsgID
	case "Group":
		return req.GroupID
	case "Newsletter":
		return req.Newsletter
	case "CommunityEvent":
		return toUint64(req.CommunityEvent)
	case "Volunteering":
		return toUint64(req.Volunteering)
	case "ChatMessage":
		return req.ChatMessage
	case "User":
		return toUint64(req.UserID)
	case "Newsfeed":
		return req.Newsfeed
	case "Story":
		return toUint64(req.Story)
	default:
		return req.MsgID
	}
}

// Post handles POST /image for both creating attachments and rotating images.
//
// @Summary Create or update image attachment
// @Tags Image
// @Accept json
// @Produce json
// @Success 200 {object} map[string]interface{}
// @Router /api/image [post]
func Post(c *fiber.Ctx) error {
	// No auth required: image attachments are created during the give/post flow
	// before the user has signed up or logged in. The attachment is linked to
	// the user's message later when the draft is submitted.

	// Handle raterecognise before body parsing - this uses query params.
	raterecognise := c.Query("raterecognise", "")
	id := c.Query("id", "")
	if raterecognise != "" && id != "" {
		idNum, _ := strconv.ParseUint(id, 10, 64)
		db := database.DBConn
		db.Table("messages_attachments_recognise").Where("attid = ?", idNum).Update("rating", raterecognise)
		return c.JSON(fiber.Map{"ret": 0, "status": "Success"})
	}

	var req PostRequest
	if err := c.BodyParser(&req); err != nil {
		return fiber.NewError(fiber.StatusBadRequest, "Invalid request body")
	}

	// Determine operation: rotate if id + rotate present, otherwise create.
	if req.ID > 0 && req.Rotate != nil {
		return doRotate(c, &req)
	}

	return doCreate(c, &req)
}

// ownsImageParent reports whether myid may attach or modify an image on the given parent
// entity. A system-role moderator may act on any content; otherwise the caller must own the
// specific parent. This is what stops anyone attaching or rotating images on another user's
// existing posts, groups, events, avatars, etc.
func ownsImageParent(myid uint64, imgType string, parentID uint64) bool {
	if myid == 0 || parentID == 0 {
		return false
	}
	if auth.IsSystemMod(myid) {
		return true
	}
	if imgType == "User" {
		return parentID == myid
	}
	var ownerCol, table string
	switch imgType {
	case "Message":
		ownerCol, table = "fromuser", "messages"
	case "ChatMessage":
		ownerCol, table = "userid", "chat_messages"
	case "CommunityEvent":
		ownerCol, table = "userid", "communityevents"
	case "Volunteering":
		ownerCol, table = "userid", "volunteering"
	case "Story":
		ownerCol, table = "userid", "users_stories"
	case "Newsfeed":
		ownerCol, table = "userid", "newsfeed"
	default:
		// Group, Newsletter: mod-managed content. Non-mods have no ownership
		// claim (system mods are already allowed above), so deny.
		return false
	}
	db := database.DBConn
	var owner uint64
	// ownerCol/table
	// come from the switch above, which has exactly 6 reachable cases
	// (Message, ChatMessage, CommunityEvent, Volunteering, Story, Newsfeed -
	// "User" and the default branch return before reaching this query), so
	// this statement has exactly 6 possible rendered forms. All 6 are
	// proven by the retired ormharness (shapes.json /
	// TestShapesPilot_bc2f944bfbb7, removed in d22ba1d6c).
	db.Table("`"+table+"`").Select("`"+ownerCol+"`").Where("id = ?", parentID).Scan(&owner)
	return owner != 0 && owner == myid
}

// heldSurfaceForImgType maps an image's parent content type to the lockdown surface
// that gates an edit of that content (section 11.3 of the lockdown plan; review
// finding 5). Attaching a new image to an existing parent is a direct write to
// content that is already live - a different table from the parent's own gated PATCH
// edit path, so without this it reached a held post/event/opportunity/story/
// chitchat item regardless of the surface's hold. Group, Newsletter,
// ChatMessage and User have no surface of their own here: Group/Newsletter images are
// mod-managed outside any member-facing surface, ChatMessage images ride the chat
// surface's own gate elsewhere, and User (avatar) uploads are never held.
func heldSurfaceForImgType(imgType string) string {
	switch imgType {
	case "Message":
		return "posts"
	case "CommunityEvent", "Volunteering", "Story":
		return "events"
	case "Newsfeed":
		return "chitchat"
	default:
		return ""
	}
}

func doCreate(c *fiber.Ctx, req *PostRequest) error {
	if req.ExternalUID == "" {
		return fiber.NewError(fiber.StatusBadRequest, "externaluid is required")
	}
	if !misc.IsOurUploadID(req.ExternalUID) {
		return fiber.NewError(fiber.StatusBadRequest, "externaluid is not one of our uploads")
	}

	imgType := req.resolveType()

	cfg, ok := typeConfigs[imgType]
	if !ok {
		return fiber.NewError(fiber.StatusBadRequest, "Invalid imgtype: "+imgType)
	}

	parentID := req.resolveParentID()

	// Avatar uploads (imgtype='User') always require authentication, even for an unlinked upload.
	if imgType == "User" {
		if auth.WhoAmI(c) == 0 {
			return fiber.NewError(fiber.StatusUnauthorized, "Authentication required to upload a user avatar")
		}
	}

	// SECURITY: attaching an image to an EXISTING parent entity (non-zero id) requires the caller
	// to own that entity (or be a system moderator). Anonymous unlinked uploads (parentID == 0)
	// stay open: the pre-signup give/post flow uploads images first and links them to the freshly
	// created draft on submit, so a legitimate upload has no parent yet. Without this, anyone could
	// attach an arbitrary image to another user's live post, group, event, avatar, etc.
	if parentID != 0 {
		myid := auth.WhoAmI(c)
		if myid == 0 {
			return fiber.NewError(fiber.StatusUnauthorized, "Authentication required to attach an image to existing content")
		}
		if !ownsImageParent(myid, imgType, parentID) {
			return fiber.NewError(fiber.StatusForbidden, "Cannot attach an image to content you do not own")
		}
		if surface := heldSurfaceForImgType(imgType); surface != "" {
			if lockdown.GateMember(c, myid, surface) {
				return nil
			}
		}
		// A photo goes on a live post through PATCH /message, which applies the community's
		// edit rules and records the edit for review. Here only a moderator of the post may add
		// one, or the owner while the post is still a draft.
		if imgType == "Message" && messageIsLive(parentID) && !modOfMessage(myid, parentID) {
			return fiber.NewError(fiber.StatusForbidden, "Add photos to a live post by editing it")
		}
	}

	// Use NULL instead of 0 for parent ID - FK constraints require valid references or NULL.
	var parentIDParam interface{}
	if parentID == 0 {
		parentIDParam = nil
	} else {
		parentIDParam = parentID
	}

	modsStr := misc.ClientModsJSON(req.ExternalMods)

	db := database.DBConn

	// Always write contenttype. Every one of the ten tables declares it NOT NULL
	// with no default, so omitting it is only survivable when the server is not
	// in strict mode: MySQL then substitutes '' and the row is written with a
	// meaningless content type. Under STRICT_TRANS_TABLES the same INSERT fails
	// outright with Error 1364 and the caller sees a 500.
	//
	// Both happen in practice. Production's sql_mode has no STRICT_TRANS_TABLES,
	// which is why this never surfaced as an outage - but of the most recent
	// 200,000 messages_attachments rows, 54,057 carry contenttype='' against
	// 3,544 with 'image/jpeg'. In CI the mode is not even constant within a run:
	// scripts/setup-test-database.sh issues SET GLOBAL sql_mode partway through,
	// and a connection opened before that still sees strict, so the same upload
	// could 500 early in a run and succeed later (Playwright's HEIC mobile give
	// flow, intermittently).
	//
	// A single unconditional write removes the dependency on server mode
	// entirely, which is the only version that is correct in both. Every
	// uploaded image is normalised to JPEG before it reaches here.
	row := map[string]interface{}{
		cfg.IDColumn:   parentIDParam,
		"externaluid":  req.ExternalUID,
		"externalmods": modsStr,
		"hash":         utils.NilIfEmpty(req.Hash),
		"contenttype":  gorm.Expr("'image/jpeg'"),
	}

	// ORM migration site 1571f00a4ce8, now covering all 10 typeConfigs
	// entries (previously split 9/1 against site b0445c89f59e, which omitted
	// contenttype for Message - a bug, not a schema difference; see
	// imageTypeConfig.TrustStoredContentType). cfg.Table/cfg.IDColumn are
	// runtime-varying but bounded to exactly 10 combinations; proven by the
	// retired ormharness (shapes.json / TestTier3Shapes_1571f00a4ce8, removed
	// in d22ba1d6c). Table()+map-Create reads the generated id
	// back from the same sql.Result the INSERT returned, under the map key
	// "@id" - no separate connection-scoped SELECT LAST_INSERT_ID() query.
	// This is a plain INSERT (no ON DUPLICATE KEY UPDATE), so RowsAffected
	// is always 1 and GORM never skips the id writeback.
	if err := db.Table("`" + cfg.Table + "`").Create(row).Error; err != nil {
		// Log the real cause. Returning only the generic message made a genuine
		// server-side fault indistinguishable from any other, and cost real
		// diagnosis time: a NOT NULL violation on this INSERT surfaced in CI as a
		// bare 500 with nothing in any log naming the column, so the failure had
		// to be reproduced by hand against the schema to find out what it was.
		// The client still gets the generic message - the detail goes to the log,
		// not the response.
		stdlog.Printf("image doCreate: INSERT into %s failed for imgtype %s (parent %v, uid %s): %v",
			cfg.Table, imgType, parentIDParam, req.ExternalUID, err)
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to create image attachment")
	}

	var id uint64
	if lastID, ok := row["@id"].(int64); ok && lastID > 0 {
		id = uint64(lastID)
	}

	return c.JSON(fiber.Map{
		"ret":    0,
		"status": "Success",
		"id":     id,
		"uid":    req.ExternalUID,
	})
}

// messageIsLive reports whether a post has been submitted to a community, rather than
// being a draft.
func messageIsLive(msgid uint64) bool {
	var n int64
	database.DBConn.Table("messages_groups").Where("msgid = ?", msgid).Count(&n)
	return n > 0
}

// modOfMessage reports whether myid is Support or Admin, a system moderator, or a
// moderator or owner of a community the post is on.
func modOfMessage(myid, msgid uint64) bool {
	if auth.IsSystemMod(myid) {
		return true
	}
	var n int64
	database.DBConn.Table("messages_groups mg").
		Joins("JOIN memberships m ON m.groupid = mg.groupid").
		Where("mg.msgid = ? AND m.userid = ? AND m.role IN (?, ?)", msgid, myid, utils.ROLE_MODERATOR, utils.ROLE_OWNER).
		Count(&n)
	return n > 0
}

// ParentOf returns the id of the entity an image row belongs to, and whether the row exists.
// The parent is 0 while a photo is not yet linked: a post photo uploaded during the give flow
// has a NULL msgid until the draft is submitted. Scanning that NULL straight into a uint64
// fails ("converting NULL to uint64 is unsupported"), so the column is read through COALESCE.
func ParentOf(imgType string, id uint64) (uint64, bool, error) {
	cfg, ok := typeConfigs[imgType]
	if !ok {
		return 0, false, fmt.Errorf("invalid imgtype %q", imgType)
	}

	var rows []struct{ Parent uint64 }
	// cfg.IDColumn/
	// cfg.Table come from typeConfigs, which has exactly 10 entries, all
	// reachable here - one rendered form per entry, proven by the retired
	// ormharness (shapes.json / TestTier3Shapes_6f9c3996f035, removed in
	// d22ba1d6c).
	err := database.DBConn.Table("`"+cfg.Table+"`").
		Select("COALESCE(`"+cfg.IDColumn+"`, 0) AS parent").
		Where("id = ?", id).
		Limit(1).
		Scan(&rows).Error
	if err != nil || len(rows) == 0 {
		return 0, false, err
	}

	// A ChitChat post names its photo in newsfeed.imageid. Older photo rows were never given
	// the post's id, so a photo a post uses counts as that post's.
	if imgType == "Newsfeed" && rows[0].Parent == 0 {
		var posts []struct{ ID uint64 }
		if err := database.DBConn.Table("newsfeed").Select("id").Where("imageid = ?", id).Limit(1).Scan(&posts).Error; err != nil {
			return 0, false, err
		}
		if len(posts) > 0 {
			return posts[0].ID, true, nil
		}
	}

	return rows[0].Parent, true, nil
}

func doRotate(c *fiber.Ctx, req *PostRequest) error {
	imgType := req.resolveType()

	cfg, ok := typeConfigs[imgType]
	if !ok {
		return fiber.NewError(fiber.StatusBadRequest, "Invalid imgtype")
	}

	// SECURITY: rotating mutates an existing image row. Once the row belongs to a parent
	// entity the caller must own it (or be a system moderator); otherwise anyone could rotate
	// (deface) any user's avatar, post photo, group image, etc. by iterating image ids.
	//
	// A row with no parent yet is a photo on a post still being written: the give flow uploads
	// photos first and links them when the draft is submitted. Rotating it is allowed on the
	// same terms as uploading it (doCreate), since until it is linked it is shown nowhere.
	// Refusing it lost every rotation made while posting.
	myid := auth.WhoAmI(c)
	db := database.DBConn
	rotateParentID, exists, err := ParentOf(imgType, req.ID)
	if err != nil {
		stdlog.Printf("image doRotate: parent lookup %s id %d failed: %v", cfg.Table, req.ID, err)
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to rotate image")
	}
	if !exists {
		return fiber.NewError(fiber.StatusNotFound, "Image not found")
	}
	unattached := rotateParentID == 0 && imgType != "User"
	if !unattached {
		if myid == 0 {
			return fiber.NewError(fiber.StatusUnauthorized, "Authentication required to rotate an image")
		}
		if !ownsImageParent(myid, imgType, rotateParentID) {
			return fiber.NewError(fiber.StatusForbidden, "Cannot rotate an image you do not own")
		}
	}

	// The turn is laid over what is stored, so a crop (an auto-split item photo) turns with
	// the photo and the AI flag is kept; see misc.MergeClientMods.
	if *req.Rotate%90 != 0 {
		return fiber.NewError(fiber.StatusBadRequest, "Invalid rotation")
	}
	var current string
	db.Table("`"+cfg.Table+"`").Select("COALESCE(externalmods, '')").Where("id = ?", req.ID).Scan(&current)
	modsJSON := *misc.MergeClientMods(current, []byte(`{"rotate":`+strconv.Itoa(*req.Rotate)+`}`))

	// Same
	// typeConfigs-driven table name as 6f9c3996f035 above - 10 possible
	// rendered forms, proven by the retired ormharness (shapes.json /
	// TestTier3Shapes_2ad46344c8b2, removed in d22ba1d6c).
	result := db.Table("`"+cfg.Table+"`").Where("id = ?", req.ID).Update("externalmods", modsJSON)

	if result.Error != nil {
		stdlog.Printf("image doRotate: UPDATE %s id %d failed: %v", cfg.Table, req.ID, result.Error)
		return fiber.NewError(fiber.StatusInternalServerError, "Failed to rotate image")
	}

	return c.JSON(fiber.Map{
		"ret":    0,
		"status": "Success",
	})
}

// Legacy GET /image support. The images.ilovefreegle.org vhost rewrites the
// old *img_N.jpg URL forms (still referenced by old emails and external
// links) into /api/image?id=N[&w=..&h=..][&<type>=1], which V1 answered with
// a 302. This endpoint replaces that last live V1 code so app1 can retire
// (front-end migration plan Stage 4).

// getFlagTypes maps the legacy query flags to image types, mirroring V1
// image.php's flag checks and the vhost rewrite forms (gimg_→group,
// nimg_→newsletter, cimg_→communityevent, oimg_→volunteering, simg_→story,
// fimg_→newsfeed, mimg_→chatmessage, uimg_→user; plain
// img_ is a message attachment).
var getFlagTypes = []struct {
	flag    string
	imgType string
}{
	{"group", "Group"},
	{"newsletter", "Newsletter"},
	{"communityevent", "CommunityEvent"},
	{"volunteering", "Volunteering"},
	{"story", "Story"},
	{"newsfeed", "Newsfeed"},
	{"chatmessage", "ChatMessage"},
	{"user", "User"},
}

// archivePrefixes: the only types V1 ever archived to Azure (the switch in
// Attachment::canRedirect); other types never have archived set, so an
// archived flag on them falls through to the default.
var archivePrefixes = map[string]string{
	"Message":        "img",
	"ChatMessage":    "mimg",
	"Newsfeed":       "fimg",
	"CommunityEvent": "cimg",
}

type legacyAttachment struct {
	Externaluid  string
	Externalmods string
	Externalurl  string
	Archived     int
}

// siteURL returns the public user-facing site root, e.g. https://www.ilovefreegle.org,
// with any trailing slash removed.
func siteURL() string {
	site := os.Getenv("USER_SITE")

	if site == "" {
		site = "https://www.ilovefreegle.org"
	}

	if !strings.HasPrefix(site, "http") {
		site = "https://" + site
	}

	return strings.TrimSuffix(site, "/")
}

// defaultImageURL is the fallback served when an image can't be resolved (unknown id,
// missing row, or legacy data-column bytes we no longer serve). Group images fall back to
// the Freegle logo: the person silhouette (/defaultprofile.png) wrongly implies the
// community is a person and leaves communities whose icon is missing looking broken on the
// explore list. Every other type keeps V1's default profile image.
func defaultImageURL(imgType string) string {
	if imgType == "Group" {
		return siteURL() + "/icon.png"
	}

	return siteURL() + "/defaultprofile.png"
}

// Get handles GET /image - resolves a legacy image reference to a redirect.
//
// @Summary Resolve a legacy image URL to a redirect
// @Tags Image
// @Produce json
// @Success 302
// @Router /api/image [get]
func Get(c *fiber.Ctx) error {
	// No auth: these are public image URLs embedded in old emails and pages.
	id, _ := strconv.ParseUint(c.Query("id"), 10, 64)
	w, _ := strconv.Atoi(c.Query("w"))
	h, _ := strconv.Atoi(c.Query("h"))

	imgType := "Message"
	for _, ft := range getFlagTypes {
		if isTruthy(c.Query(ft.flag)) {
			imgType = ft.imgType
			break
		}
	}

	cfg, ok := typeConfigs[imgType]
	if id == 0 || !ok {
		// Seen in the wild (e.g. gimg_0.jpg); V1 sent the default profile image.
		return c.Redirect(defaultImageURL(imgType), fiber.StatusFound)
	}

	// Every image table has externaluid/externalmods/archived; only
	// messages_attachments has externalurl.
	cols := "COALESCE(externaluid, '') AS externaluid, COALESCE(externalmods, '') AS externalmods, COALESCE(archived, 0) AS archived"
	if imgType == "Message" {
		cols += ", COALESCE(externalurl, '') AS externalurl"
	}

	db := database.DBConn
	var rows []legacyAttachment
	// cfg.Table comes
	// from typeConfigs, which has exactly 10 entries, all reachable here (the
	// default imgType "Message" plus the 9 getFlagTypes flags); cols is
	// determined by imgType too (only Message adds externalurl), so there is
	// exactly one rendered form per typeConfigs entry, not a cross product -
	// 10 possible shapes total. All 10 are proven by the retired ormharness
	// (shapes.json / TestShapesPilot_1be407fe0a15, removed in d22ba1d6c).
	db.Table("`"+cfg.Table+"`").Select(cols).Where("id = ?", id).Scan(&rows)

	if len(rows) > 0 && imgType == "Message" {
		// A photo of a post held for safeguarding is not shown until the post is approved, as the
		// post itself is not. This route has no signed-in user; the poster and moderators see the
		// photo through the post.
		var held int64
		db.Table("messages_attachments").
			Where("id = ? AND msgid IS NOT NULL AND "+utils.HeldForSafeguardingSQL("messages_attachments.msgid"), id).
			Count(&held)
		if held > 0 {
			rows = nil
		}
	}

	if len(rows) == 0 {
		return c.Redirect(defaultImageURL(imgType), fiber.StatusFound)
	}
	row := rows[0]

	// Resolution order mirrors V1 Attachment::canRedirect.
	if row.Externaluid != "" {
		// Uploaded via tusd: serve through the caching delivery proxy. V1
		// ignores w/h here - the proxy serves a browser-scalable image.
		return c.Redirect(misc.GetImageDeliveryUrl(row.Externaluid, row.Externalmods), fiber.StatusFound)
	}

	if row.Externalurl != "" {
		// Hosted elsewhere (e.g. TrashNothing): deliver via the proxy.
		return c.Redirect(misc.GetExternalImageDeliveryUrl(row.Externalurl, row.Externalmods), fiber.StatusFound)
	}

	if row.Archived > 0 {
		if prefix, found := archivePrefixes[imgType]; found {
			return c.Redirect(misc.GetArchivedImageDeliveryUrl(prefix, id, w, h), fiber.StatusFound)
		}
	}

	// Pre-tusd rows whose bytes live in the legacy `data` column. V1's image.php
	// served these straight from the DB. Retiring image.php (e24b58833) dropped
	// that path, which left ~85% of group logos - still stored as blobs and never
	// migrated to tusd - falling back to the default (Discourse: group profile
	// images all showing the Freegle logo). Serve the blob bytes so those images
	// work again. We fetch `data` only HERE, not in the main SELECT above, so the
	// common external/archived path never loads a longblob.
	blobCols := "data"
	if cfg.TrustStoredContentType {
		blobCols += ", COALESCE(NULLIF(contenttype, ''), 'image/jpeg') AS contenttype"
	} else {
		blobCols += ", 'image/jpeg' AS contenttype"
	}
	var blob struct {
		Data        []byte
		Contenttype string
	}
	// Same reasoning as
	// 1be407fe0a15 above: blobCols is determined by cfg.TrustStoredContentType,
	// which is itself a function of imgType (false only for Message), so this
	// is again exactly one rendered form per typeConfigs entry - 10 shapes, all
	// proven by the retired ormharness (shapes.json /
	// TestShapesPilot_1606033fd8f7, removed in d22ba1d6c).
	db.Table("`"+cfg.Table+"`").Select(blobCols).Where("id = ?", id).Scan(&blob)
	if len(blob.Data) > 0 {
		ct := blob.Contenttype
		if ct == "" {
			ct = "image/jpeg"
		}
		c.Set("Content-Type", ct)
		// Immutable for a given id - let the CDN/browser cache it hard.
		c.Set("Cache-Control", "public, max-age=86400")
		return c.Send(blob.Data)
	}

	// No usable bytes anywhere (missing/ancient row) - fall back to the default.
	return c.Redirect(defaultImageURL(imgType), fiber.StatusFound)
}

// isTruthy checks if a value from JSON is truthy (bool true or non-zero number).
func isTruthy(v any) bool {
	if v == nil {
		return false
	}
	switch val := v.(type) {
	case bool:
		return val
	case float64:
		return val != 0
	case string:
		return val != "" && val != "0" && val != "false"
	}
	return false
}

// toUint64 extracts a uint64 from a value that might be a number or bool.
func toUint64(v any) uint64 {
	if v == nil {
		return 0
	}
	switch val := v.(type) {
	case float64:
		return uint64(val)
	case bool:
		return 0
	}
	return 0
}
