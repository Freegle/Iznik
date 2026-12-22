package message

import (
	"encoding/json"
	"time"

	"github.com/freegle/iznik-server-go/utils"
)

type Tabler interface {
	TableName() string
}

func (MessageGroup) TableName() string {
	return "messages_groups"
}

type MessageGroup struct {
	Groupid     uint64    `json:"groupid"`
	Msgid       uint64    `json:"msgid"`
	Arrival     time.Time `json:"arrival"`
	Collection  string    `json:"collection"`
	Autoreposts uint      `json:"autoreposts"`

	// There's a slight privacy issue in returning the approval id.  Potentially we might not want users to know that
	// their messages are moderated, and we might not want to reveal the id of the moderator.  However it's a useful
	// thing to be able to show mods themselves.
	Approvedby            uint64           `json:"approvedby"`
	Heldby                *uint64          `json:"heldby,omitempty"`
	Spamtype              *string          `json:"spamtype,omitempty"`
	Spamreason            *string          `json:"spamreason,omitempty"`
	ContentcheckCheckedAt *time.Time       `json:"contentcheck_checked_at,omitempty"`
	ContentcheckReasons   *json.RawMessage `json:"contentcheck_reasons,omitempty"`

	// RippledIn is set when this messages_groups row was created by the rippling engine
	// (the post originated on another group and rippled in here). The moderation UI uses
	// it to show the "rippled out / rippled in" banner authoritatively rather than guessing
	// from arrival times, which the approve path (arrival=NOW()) can scramble. (9808/303)
	RippledIn uint8 `json:"rippled_in"`

	// RippleProximityP/Q are the human place names for the P/Q "quicker to get to" moderator
	// note (see ExpandService::recordRippleProximity), set only when quicker=true. Absent
	// (omitempty) means either this copy was not rippled-in, or it was not quicker, or the
	// routing/KNN calls failed at ripple-in time — the frontend shows nothing in all three cases.
	RippleProximityP *string `json:"ripple_proximity_p,omitempty"`
	RippleProximityQ *string `json:"ripple_proximity_q,omitempty"`

	// ModMessagingAllowed is whether mods on this group may message the poster of this
	// message directly. Defaults true for ordinary Freegle posts; TN API ingestion sets
	// it false unless TN told us the poster consented for this group (see
	// PostSyncer::processPost / GroupPostIngestionService in iznik-batch).
	ModMessagingAllowed bool `json:"mod_messaging_allowed"`

	// CanMessagePoster is whether this community's moderators may write to the poster about
	// this post: always on a community it was posted on, and on one it rippled into only
	// when the poster is an ordinary member there (PosterMessagingGroups). Moderators only.
	CanMessagePoster *bool `json:"canmessageposter,omitempty" gorm:"-"`

	// LockedByHome is stored 1 on a rippled-in copy pulled back by a moderator of the post's
	// home community. In the payload it is the EFFECTIVE lock (effectiveHomeLocks): still 1
	// only while the home copy exists and is not Approved, so ModTools can say the home
	// community is reviewing the post and that this copy cannot be approved yet.
	LockedByHome uint8 `json:"locked_by_home"`

	// QualitySample is set by AutoApproveCleanService when a clean post is held back
	// for a manual quality check. Scanned for the autoapproveat estimate; not serialised.
	QualitySample int `json:"-" gorm:"column:quality_sample"`

	// NeedsModerator is set on a copy a moderator's Back to pending pulled back, and
	// cleared when a moderator approves that copy. While set, no automatic path (content
	// check, auto-approve) may approve the copy - scanned for the autoapproveat estimate;
	// not serialised.
	NeedsModerator bool `json:"-" gorm:"column:needs_moderator"`

	// AutoapproveHoldUntil is the server-side extend-only hold set when the Pending
	// queue is viewed (see ListMessagesMT). Scanned but not serialised — the frontend
	// uses the computed Autoapproveat below.
	AutoapproveHoldUntil *time.Time `json:"-" gorm:"column:autoapprove_hold_until"`

	// Autoapproveat is the earliest time this post may be auto-approved, exposed only
	// on Pending messages viewed by a group moderator. nil = no auto-approval expected
	// (held / spam / danger-signalled, or not on any auto-approve path).
	Autoapproveat *time.Time `json:"autoapproveat,omitempty" gorm:"-"`
	// Automod is the flowchart's stored decision for this group, inlined only for a
	// moderator of this specific group on an automod group (see utils.AutomodGroup and
	// populateAutomodDecisions in autoapproveat.go). nil for everyone else, and for a
	// group with no messages_automod row yet (not run, or not on an automod path).
	Automod *AutomodDecision `json:"automod,omitempty" gorm:"-"`
}

// AutomodDecision is the automod flowchart's stored decision for one (msgid, groupid),
// mirroring messages_automod. Path is the node-by-node record (question, answer,
// confidence, evidence per node) the ModAutomodModal renders.
type AutomodDecision struct {
	Verdict string          `json:"verdict"`
	Reason  *string         `json:"reason,omitempty"`
	End     string          `json:"end"`
	Mode    string          `json:"mode"`
	Version string          `json:"version"`
	Path    json.RawMessage `json:"path"`
	Created time.Time       `json:"created"`
	// Feedback lists the node ids this moderator has already marked as wrong on this
	// decision (POST /modtools/automod/feedback), so ModTools can show that after a reload.
	Feedback []string `json:"feedback,omitempty"`
	// QualitySample: the chart approved this copy but the batch held it back as part of the
	// quality-check sample, so it waits for a moderator with no countdown. Said here so the
	// card can explain why an approved decision is not counting down.
	QualitySample bool `json:"qualitysample,omitempty"`
}

// effectiveHomeLocks clears LockedByHome on every row that is not actually blocked: a lock
// only holds while an undeleted home row (rippled_in = 0) exists and is not Approved. Once
// the home copy is approved, or gone, the stored flag is a leftover and means nothing.
// Rows are expected to be a post's undeleted messages_groups rows.
func effectiveHomeLocks(groups []MessageGroup) {
	homePending := false
	for _, g := range groups {
		if g.RippledIn == 0 && g.Collection != "Approved" {
			homePending = true
			break
		}
	}

	for i := range groups {
		if groups[i].LockedByHome == 1 && (!homePending || groups[i].RippledIn == 0) {
			groups[i].LockedByHome = 0
		}
	}
}

// modMessagingAllowed reduces a post's group rows to the one message-level answer the
// moderation UI needs: may this post's poster be talked to at all?
//
// Only the ORIGIN row (rippled_in = 0) carries the answer. The rippling engine inserts its
// copies without the column, so they take the table default (allowed) and would mask an
// unaddressed origin. A post with no origin row among the rows supplied reads as allowed -
// the safe direction, since everything this gates removes moderator abilities.
func modMessagingAllowed(groups []MessageGroup) bool {
	for _, g := range groups {
		if g.RippledIn == 0 && !g.ModMessagingAllowed {
			return false
		}
	}

	return true
}

// onlyRejectedOrSpam is true when a post has group rows and every one of them is Rejected or
// Spam. Such a post is moderation state, not a public post: only its poster and the moderators
// of its communities may read it. A post waiting for approval is different, and stays readable
// by link so that a shared link works before a moderator has seen it.
func onlyRejectedOrSpam(groups []MessageGroup) bool {
	if len(groups) == 0 {
		return false
	}

	for _, g := range groups {
		if g.Collection != utils.COLLECTION_REJECTED && g.Collection != utils.COLLECTION_SPAM {
			return false
		}
	}

	return true
}
