package utils

import "encoding/json"

// ContentCheckSafeguarding is the concern_keywords category, and the category stored in a
// messages_groups.contentcheck_reasons entry, for a post that may show where somebody escaping
// abuse lives.
const ContentCheckSafeguarding = "safeguarding"

// ReasonsIncludeSafeguarding reports whether a contentcheck_reasons value records a safeguarding
// matter. Anything that is not a JSON list of objects records none.
func ReasonsIncludeSafeguarding(raw []byte) bool {
	var reasons []struct {
		Category *string `json:"category"`
	}

	if json.Unmarshal(raw, &reasons) != nil {
		return false
	}

	for _, r := range reasons {
		if r.Category != nil && *r.Category == ContentCheckSafeguarding {
			return true
		}
	}

	return false
}

// HeldForSafeguardingSQL is a SQL condition, true when the post whose id is msgidExpr has no
// Approved copy and the content check recorded a safeguarding matter on one of its copies. It
// is the same rule as reading the post by id (message.heldForSafeguarding). Both subqueries use
// the msgid index of messages_groups.
func HeldForSafeguardingSQL(msgidExpr string) string {
	return "(EXISTS (SELECT 1 FROM messages_groups sgf WHERE sgf.msgid = " + msgidExpr + " " +
		"AND CASE WHEN JSON_VALID(sgf.contentcheck_reasons) " +
		"THEN JSON_CONTAINS(sgf.contentcheck_reasons, '{\"category\":\"" + ContentCheckSafeguarding + "\"}') ELSE 0 END) " +
		"AND NOT EXISTS (SELECT 1 FROM messages_groups sga WHERE sga.msgid = " + msgidExpr + " " +
		"AND sga.collection = '" + COLLECTION_APPROVED + "'))"
}
