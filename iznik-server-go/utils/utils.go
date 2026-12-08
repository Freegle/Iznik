package utils

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"io"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/tidwall/geodesic"
)

// FlexUint64 accepts both numeric and string JSON values, so the server
// handles requests from clients that send IDs as strings or integers.
type FlexUint64 uint64

func (f *FlexUint64) UnmarshalJSON(data []byte) error {
	s := strings.Trim(string(data), "\"")
	if s == "" || s == "null" {
		*f = 0
		return nil
	}
	if s == "true" {
		*f = 1
		return nil
	}
	if s == "false" {
		*f = 0
		return nil
	}
	v, err := strconv.ParseUint(s, 10, 64)
	if err != nil {
		return err
	}
	*f = FlexUint64(v)
	return nil
}

// FlexInt accepts both numeric and string JSON values for signed integer
// fields, so the server handles requests from clients (e.g. Vue v-model on
// <input type="range">) that send numbers as JSON strings.
type FlexInt int

func (f *FlexInt) UnmarshalJSON(data []byte) error {
	s := strings.Trim(string(data), "\"")
	if s == "" || s == "null" {
		*f = 0
		return nil
	}
	if s == "true" {
		*f = 1
		return nil
	}
	if s == "false" {
		*f = 0
		return nil
	}
	v, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return err
	}
	*f = FlexInt(v)
	return nil
}

// FlexFloat64 accepts both numeric and string JSON values for floating-point
// fields, so the server handles requests from clients (e.g. Vue v-model on
// <input type="number">) that send numbers as JSON strings.
type FlexFloat64 float64

func (f *FlexFloat64) UnmarshalJSON(data []byte) error {
	s := strings.Trim(string(data), "\"")
	if s == "" || s == "null" {
		*f = 0
		return nil
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return err
	}
	*f = FlexFloat64(v)
	return nil
}

// We have constants here rather than in the packages you might expect to avoid import loops.
const MESSAGE_INTERESTED = "Interested"
const MESSAGE_LIKES_VIEW = "View"

const OFFER = "Offer"
const WANTED = "Wanted"
const TAKEN = "Taken"
const RECEIVED = "Received"

const COLLECTION_APPROVED = "Approved"
const COLLECTION_PENDING = "Pending"
const COLLECTION_SPAM = "Spam"
const COLLECTION_REJECTED = "Rejected"
const COLLECTION_BANNED = "Banned"
const COLLECTION_DRAFT = "Draft"

// MESSAGE_CHECK_WINDOW_DAYS is how long an auto-published post stays in the
// ModTools Check oversight queue (and its work-count badge). Once a
// post is older than this it simply drops off the queue — no checkedat is written,
// so it is NOT counted as moderator-checked — which bounds the queue without
// inflating the "a mod checked this" moderation-stats metric.
const MESSAGE_CHECK_WINDOW_DAYS = 7

const POSTING_STATUS_MODERATED = "MODERATED"
const POSTING_STATUS_PROHIBITED = "PROHIBITED"
const POSTING_STATUS_DEFAULT = "DEFAULT"

const SPAM_COLLECTION_SPAMMER = "Spammer"
const SPAM_COLLECTION_PENDING_ADD = "PendingAdd"
const SPAM_COLLECTION_PENDING_REMOVE = "PendingRemove"
const SPAM_COLLECTION_WHITELISTED = "Whitelisted"

// `\\b` is the regex engine's word-boundary. A single `\b` in a normal Go
// string literal is the backspace character (0x08), which would never match
// trailing text — leaving email masking inert. Use `\\b` so the regex engine
// receives `\b` and anonymous callers see emails masked as intended.
const EMAIL_REGEXP = "[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\\.[A-Za-z]{2,}\\b"
const PHONE_REGEXP = "[0-9]{4,}"
const TN_REGEXP = "^([\\s\\S]*)-g[0-9]+$"

const OPEN_AGE = 90
const OPEN_AGE_CHITCHAT = 365
const CHAT_ACTIVE_LIMIT = 31
const CHAT_REPLY_GRACE = 30
const NOTIFICATION_AGE = 90

const SUPPORTER_PERIOD = 360
const ADFREE_PERIOD = 31
const ADFREE_GRACE_PERIOD = 10 // Extra days for external (bank transfer) donations

const RATINGS_PERIOD = 182
const RATING_UP = "Up"
const RATING_DOWN = "Down"

const BLUR_NONE = 0
const BLUR_USER = 400
const BLUR_1K = 1000

const SRID = 3857

const CHAT_TYPE_USER2USER = "User2User"
const CHAT_TYPE_USER2MOD = "User2Mod"
const CHAT_TYPE_GROUP = "Group"

const USER_DOMAIN = "users.ilovefreegle.org"
const CHAT_TYPE_MOD2MOD = "Mod2Mod"

const CHAT_MESSAGE_DEFAULT = "Default"
const CHAT_MESSAGE_MODMAIL = "ModMail"
const CHAT_MESSAGE_SYSTEM = "System"
const CHAT_MESSAGE_INTERESTED = "Interested"
const CHAT_MESSAGE_PROMISED = "Promised"
const CHAT_MESSAGE_RENEGED = "Reneged"
const CHAT_MESSAGE_REPORTEDUSER = "ReportedUser"
const CHAT_MESSAGE_COMPLETED = "Completed"
const CHAT_MESSAGE_IMAGE = "Image"
const CHAT_MESSAGE_ADDRESS = "Address"
const CHAT_MESSAGE_NUDGE = "Nudge"
const CHAT_MESSAGE_REFER_TO_SUPPORT = "ReferToSupport"

// CHAT_MESSAGE_PROMPT is a question from Freegle with tappable answers. The
// question text is in chat_messages.message like any other message; the options
// and the answer live in chat_prompts, keyed on the message id.
const CHAT_MESSAGE_PROMPT = "Prompt"

// Prompt kinds. Each says what ANSWERING does - see chat.applyPromptAnswer and
// App\Services\FirstReply\PromptService.
const PROMPT_KIND_DELIVERY = "delivery"
const PROMPT_KIND_DEADLINE = "deadline"
const PROMPT_KIND_VIEWS = "views"
const PROMPT_KIND_PHOTO = "photo"

// PROMPT_KIND_CONFIRM_REPLY asks a replier, and only them, whether they still want an offer
// that looks damaged or too big to carry. Their reply waits for the answer - see
// chat/replyconfirm.go.
const PROMPT_KIND_CONFIRM_REPLY = "confirm_reply"

// ReplyHeldByQuestionSQL is a SQL condition that is true for a chat message, aliased m, that a reply confirmation
// (PROMPT_KIND_CONFIRM_REPLY) is holding or has refused: the reply the question names, and what its sender wrote in that chat
// while the question was open. Such a message is not a reply the poster has, so every count of replies puts NOT in front
// of it. A yes releases them, so only a question still open, or answered other than yes, holds them. The dates bound the
// further messages to the time the question was open, with 2 seconds of slack because MySQL rounds the Go clock up to the
// next second: what the sender writes after a no, or after the three days, is an
// ordinary message. It has no placeholders. The batch has a twin, ChatMessage::heldByQuestionSql; keep the two the same.
func ReplyHeldByQuestionSQL(m string) string {
	state := "(cpr.answered_at IS NULL OR cpr.answer <> 'yes')"

	return "(EXISTS (SELECT 1 FROM chat_prompts cpr WHERE cpr.heldchatmsgid = " + m + ".id AND cpr.kind = '" + PROMPT_KIND_CONFIRM_REPLY + "' AND " + state + ")" +
		" OR EXISTS (SELECT 1 FROM chat_prompts cpr INNER JOIN chat_messages cph ON cph.id = cpr.heldchatmsgid" +
		" WHERE cpr.userid = " + m + ".userid AND cpr.kind = '" + PROMPT_KIND_CONFIRM_REPLY + "' AND cph.chatid = " + m + ".chatid AND cph.id < " + m + ".id AND " + state +
		" AND " + m + ".date <= COALESCE(cpr.answered_at, cpr.expires_at, '9999-01-01 00:00:00') + INTERVAL 2 SECOND))"
}

const NEWSFEED_TYPE_ALERT = "Alert"
const NEWSFEED_TYPE_COMMUNITY_EVENT = "CommunityEvent"
const NEWSFEED_TYPE_VOLUNTEER_OPPORTUNITY = "VolunteerOpportunity"
const NEWSFEED_EVENTS_PER_FEED = 20

// Alerts are capped the same way events are, and for the same reason: Community
// News drip-posts to the feed as type Alert (CommunityNewsChitChatService), so
// without a cap a busy news run would crowd out members' own ChitChat. Only
// PINNED alerts - central Freegle announcements - escape the geographic filter;
// everything else stays local to the poster's area like any other post.
const NEWSFEED_ALERTS_PER_FEED = 5

// How far away an unpinned alert (Community News) can be and still reach a
// member. Community News areas cluster groups onto their nearest town within
// area_cluster_miles (20 miles, CommunityNewsAreaService), and the post sits at
// the area centre - so a member can legitimately be up to ~20 miles from their
// own area's news. A fixed box at that scale is used instead of the feed's
// density-derived radius, which collapses to its 1km floor against a wall of
// co-located historical posts (e.g. the member's own) and then starves them of
// news entirely.
const NEWSFEED_ALERT_RADIUS_KM = 32.0

const NEWSFEED_MODSTATUS_SUPPRESSED = "Suppressed"

// users.chatmodstatus - how a member's outgoing chat is handled.
// 'Fully' holds every User2User message for mod review before delivery
// (a shadow ban); 'Moderated' (the column default) runs the spam/content
// checks; 'Unmoderated' skips them. Enforced in the batch service
// ChatProcessService::process().
const CHATMODSTATUS_MODERATED = "Moderated"
const CHATMODSTATUS_UNMODERATED = "Unmoderated"
const CHATMODSTATUS_FULLY = "Fully"

// users.newsfeedmodstatus - how a member's chitchat posts are handled.
// 'Suppressed' hides them from everyone else; 'Moderated' holds them for review.
const NEWSFEEDMODSTATUS_UNMODERATED = "Unmoderated"
const NEWSFEEDMODSTATUS_MODERATED = "Moderated"
const NEWSFEEDMODSTATUS_SUPPRESSED = "Suppressed"

const NEARBY = 50

const OUTCOME_TAKEN = "Taken"
const OUTCOME_RECEIVED = "Received"
const OUTCOME_WITHDRAWN = "Withdrawn"
const OUTCOME_REPOST = "Repost"
const OUTCOME_EXPIRED = "Expired"
const OUTCOME_PARTIAL = "Partial"

const CHAT_STATUS_ONLINE = "Online"
const CHAT_STATUS_OFFLINE = "Offline"
const CHAT_STATUS_AWAY = "Away"
const CHAT_STATUS_CLOSED = "Closed"
const CHAT_STATUS_BLOCKED = "Blocked"

const ROLE_MEMBER = "Member"
const ROLE_MODERATOR = "Moderator"
const ROLE_OWNER = "Owner"

const GROUP_TYPE_FREEGLE = "Freegle"
const LOCATION_TYPE_POSTCODE = "Postcode"
const LOGIN_TYPE_NATIVE = "Native"
const LOGIN_TYPE_LINK = "Link"
const LOGIN_TYPE_GOOGLE = "Google"
const LOGIN_TYPE_FACEBOOK = "Facebook"
const LOGIN_TYPE_APPLE = "Apple"

const SYSTEMROLE_USER = "User"
const SYSTEMROLE_MODERATOR = "Moderator"
const SYSTEMROLE_SUPPORT = "Support"
const SYSTEMROLE_ADMIN = "Admin"

const FREQUENCY_NEVER = 0
const FREQUENCY_IMMEDIATE = -1
const FREQUENCY_HOUR1 = 1
const FREQUENCY_HOUR2 = 2
const FREQUENCY_HOUR4 = 4
const FREQUENCY_HOUR8 = 8
const FREQUENCY_DAILY = 24

// RandomHex generates a random hex string of n bytes (2n hex chars).
func RandomHex(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// RandomUint64 generates a non-zero random unsigned integer drawn from
// crypto/rand, constrained to 53 bits so the value round-trips through
// JSON without losing precision. JavaScript's Number.MAX_SAFE_INTEGER is
// 2^53-1; a raw uint64 encoded as a JSON number gets rounded on the
// client, so the persistent token it returns via Authorization2 no
// longer matches sessions.series in the DB and the lookup silently
// fails. Used for numeric columns such as sessions.series (bigint
// unsigned) where passing a hex string caused MySQL to silently coerce
// to 0 or MAX uint64.
func RandomUint64() uint64 {
	return randomUint64From(rand.Reader)
}

// randomUint64From is RandomUint64 with the source of bytes passed in, so that a test can supply the
// bytes that mask to zero.
func randomUint64From(source io.Reader) uint64 {
	var b [8]byte
	io.ReadFull(source, b[:])
	// Mask to 53 bits: values in [0, 2^53-1] survive a JSON round-trip
	// through a JavaScript Number without rounding.
	v := binary.BigEndian.Uint64(b[:]) & ((uint64(1) << 53) - 1)
	if v == 0 {
		v = 1
	}
	return v
}

// NilIfEmpty returns nil if the string is empty, for use in SQL NULL inserts.
func NilIfEmpty(s string) interface{} {
	if s == "" {
		return nil
	}
	return s
}

// NilIfZero returns nil if the value is zero, for use in SQL NULL inserts.
func NilIfZero(v uint64) interface{} {
	if v == 0 {
		return nil
	}
	return v
}

func Blur(lat float64, lng float64, dist float64) (float64, float64) {
	var dlat, dlng float64

	// (0,0) is not a real location - it's what an unset/unresolved lat/lng (e.g. an
	// email post whose subject location couldn't be geocoded, stored NULL and read
	// back as 0) collapses to. Blurring it would step off Null Island to ~(0.004, 0),
	// fabricating a fake location that then reads as "outside the UK" (ModMessage.vue
	// outsideUK bbox check) and hides the "add a postcode" edit prompt. Leave it at
	// (0,0) so downstream can treat it as "no location known" (Discourse #9865).
	if lat == 0 && lng == 0 {
		return 0, 0
	}

	// Some old posts have invalid lat/lng values, which would result in us returning NaN.
	if lat > 90 || lat < -90 || lng > 180 || lng < -180 {
		// Use the center of Britain.  Dunsop Bridge has lovely ducks.
		lat = 53.945
		lng = -2.5209
	}

	var dir = (float64)(((int)(lat*1000) + (int)(lng*1000)) % 360)
	geodesic.WGS84.Direct(lat, lng, dir, dist, &dlat, &dlng, nil)

	// Don"t return pointless precision.
	return math.Round(dlat*1000) / 1000, math.Round(dlng*1000) / 1000
}

// Haversine returns the great-circle distance in miles between two lat/lng points.
func Haversine(lat1, lng1, lat2, lng2 float64) float64 {
	var dist float64
	geodesic.WGS84.Inverse(lat1, lng1, lat2, lng2, &dist, nil, nil)
	return dist / 1609.344 // metres to miles
}

type LatLng struct {
	Lat float32
	Lng float32
}

// CountryName converts a 2-letter ISO 3166-1 alpha-2 country code to a full
// English country name.  Returns the name and true if found, or "" and false
// if the code is unknown.
func CountryName(code string) (string, bool) {
	name, ok := isoCountries[strings.ToUpper(code)]
	return name, ok
}

// isoCountries maps ISO 3166-1 alpha-2 codes to English country names.
// Only European + common codes are included; extend as needed.
var isoCountries = map[string]string{
	"AD": "Andorra", "AE": "United Arab Emirates", "AF": "Afghanistan",
	"AG": "Antigua and Barbuda", "AL": "Albania", "AM": "Armenia",
	"AO": "Angola", "AR": "Argentina", "AT": "Austria", "AU": "Australia",
	"AZ": "Azerbaijan", "BA": "Bosnia and Herzegovina", "BB": "Barbados",
	"BD": "Bangladesh", "BE": "Belgium", "BG": "Bulgaria", "BH": "Bahrain",
	"BN": "Brunei", "BO": "Bolivia", "BR": "Brazil", "BS": "Bahamas",
	"BW": "Botswana", "BY": "Belarus", "BZ": "Belize", "CA": "Canada",
	"CH": "Switzerland", "CL": "Chile", "CM": "Cameroon", "CN": "China",
	"CO": "Colombia", "CR": "Costa Rica", "CU": "Cuba", "CY": "Cyprus",
	"CZ": "Czech Republic", "DE": "Germany", "DK": "Denmark", "DO": "Dominican Republic",
	"DZ": "Algeria", "EC": "Ecuador", "EE": "Estonia", "EG": "Egypt",
	"ES": "Spain", "ET": "Ethiopia", "FI": "Finland", "FJ": "Fiji",
	"FR": "France", "GB": "United Kingdom", "GE": "Georgia", "GH": "Ghana",
	"GR": "Greece", "GT": "Guatemala", "HK": "Hong Kong", "HN": "Honduras",
	"HR": "Croatia", "HU": "Hungary", "ID": "Indonesia", "IE": "Ireland",
	"IL": "Israel", "IN": "India", "IQ": "Iraq", "IR": "Iran",
	"IS": "Iceland", "IT": "Italy", "JM": "Jamaica", "JO": "Jordan",
	"JP": "Japan", "KE": "Kenya", "KG": "Kyrgyzstan", "KH": "Cambodia",
	"KR": "South Korea", "KW": "Kuwait", "KZ": "Kazakhstan", "LA": "Laos",
	"LB": "Lebanon", "LI": "Liechtenstein", "LK": "Sri Lanka", "LT": "Lithuania",
	"LU": "Luxembourg", "LV": "Latvia", "LY": "Libya", "MA": "Morocco",
	"MC": "Monaco", "MD": "Moldova", "ME": "Montenegro", "MG": "Madagascar",
	"MK": "North Macedonia", "ML": "Mali", "MM": "Myanmar", "MN": "Mongolia",
	"MT": "Malta", "MU": "Mauritius", "MV": "Maldives", "MW": "Malawi",
	"MX": "Mexico", "MY": "Malaysia", "MZ": "Mozambique", "NA": "Namibia",
	"NG": "Nigeria", "NI": "Nicaragua", "NL": "Netherlands", "NO": "Norway",
	"NP": "Nepal", "NZ": "New Zealand", "OM": "Oman", "PA": "Panama",
	"PE": "Peru", "PG": "Papua New Guinea", "PH": "Philippines", "PK": "Pakistan",
	"PL": "Poland", "PR": "Puerto Rico", "PS": "Palestine", "PT": "Portugal",
	"PY": "Paraguay", "QA": "Qatar", "RO": "Romania", "RS": "Serbia",
	"RU": "Russia", "RW": "Rwanda", "SA": "Saudi Arabia", "SD": "Sudan",
	"SE": "Sweden", "SG": "Singapore", "SI": "Slovenia", "SK": "Slovakia",
	"SN": "Senegal", "SO": "Somalia", "SV": "El Salvador", "SY": "Syria",
	"TH": "Thailand", "TN": "Tunisia", "TR": "Turkey", "TT": "Trinidad and Tobago",
	"TW": "Taiwan", "TZ": "Tanzania", "UA": "Ukraine", "UG": "Uganda",
	"US": "United States", "UY": "Uruguay", "UZ": "Uzbekistan", "VE": "Venezuela",
	"VN": "Vietnam", "YE": "Yemen", "ZA": "South Africa", "ZM": "Zambia",
	"ZW": "Zimbabwe",
}

// Pre-compiled regexps to avoid recompiling on every TidyName call.
var tnRegexp = regexp.MustCompile(TN_REGEXP)
var tnOnlyRegexp = regexp.MustCompile(`^-g[0-9]+$`)
var yahooIDRegexp = regexp.MustCompile("[A-Za-z].*[0-9]|[0-9].*[A-Za-z]")

func OurDomain(email string) int {
	domains := [...]string{USER_DOMAIN, "groups.ilovefreegle.org", "direct.ilovefreegle.org", "republisher.freegle.in"}

	for _, e := range domains {
		if strings.Contains(email, e) {
			return 1
		}
	}

	return 0
}

func TidyName(name string) string {
	name = strings.TrimSpace(name)

	i := strings.Index(name, "@")

	if i != -1 {
		name = name[0:i]
	}

	if strings.Contains(name, "FBUser") {
		// Very old name.
		name = ""
	}

	if len(name) == 32 {
		// A name derived from a Yahoo ID which is a hex string, which looks silly
		matched := yahooIDRegexp.MatchString(name)

		if matched {
			name = ""
		}
	}

	if len(name) > 32 {
		// Stop silly long names.
		name = name[0:32] + "..."
	}

	if _, err := strconv.Atoi(name); err == nil {
		// Numeric names confuse the client.
		name = name + "."
	}

	// We hide the "-gxxx" part of names, which will almost always be for TN members.
	// Strip before the empty check so a name that is only a TN suffix resolves to "A freegler".
	name = tnRegexp.ReplaceAllString(name, "$1")

	if len(name) == 0 {
		// Fallback display name when no name can be derived.
		name = "A freegler"
	}

	// We hide the "-gxxx" part of names, which will almost always be for TN members.
	// tnRegexp requires ≥1 char before the suffix; a name that IS only a TN suffix
	// (e.g., "-g123456") won't be matched, so clear it explicitly here.
	name = tnRegexp.ReplaceAllString(name, "$1")
	if tnOnlyRegexp.MatchString(name) {
		name = "A freegler"
	}

	if len(name) == 0 {
		name = "A freegler"
	}

	return name
}

// IsClearanceSQL is a SQL condition, true when the post whose id is m (a column or a
// placeholder-free expression) is a clearance. A clearance is an Offer with
// messages_bulk_items rows, but so is a post the auto-splitter turned into an item list,
// and that one is an ordinary member's Offer: it stays in freebie alerts and partner feeds
// and gets none of the clearance extras. So "has bulk items" no longer means "is a
// clearance"; this does. Its batch twin is App\Support\ClearanceSql.
// docs/developers/reference/auto-split.md.
func IsClearanceSQL(m string) string {
	return "(EXISTS (SELECT 1 FROM messages_bulk_items cbi WHERE cbi.msgid = " + m + ")" +
		" AND NOT EXISTS (SELECT 1 FROM messages_autosplit cas WHERE cas.msgid = " + m + " AND cas.state = 'Split'))"
}
