package userdump

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

// redactColFor withholds secret-named columns everywhere, plus
// sessions.series specifically (the other half of a session token - not
// name-matched by secretColRe on its own).
func TestRedactColFor(t *testing.T) {
	cases := []struct {
		name  string
		table string
		col   string
		want  bool
	}{
		{"password column matches on any table", "users", "password", true},
		{"passwd variant matches", "users", "passwd", true},
		{"secret substring matches", "some_table", "client_secret", true},
		{"token substring matches", "sessions", "token", true},
		{"credential substring matches", "users", "credential_hash", true},
		{"apikey substring matches", "users", "apikey", true},
		{"api_key substring matches", "users", "api_key", true},
		{"privatekey substring matches", "users", "privatekey", true},
		{"case-insensitive match", "users", "PASSWORD", true},
		{"sessions.series is redacted (session-token half)", "sessions", "series", true},
		{"sessions.series matched case-insensitively on table+col", "Sessions", "SERIES", true},
		{"series column on a DIFFERENT table is not redacted", "other_table", "series", false},
		{"ordinary column on sessions is not redacted", "sessions", "id", false},
		{"ordinary column elsewhere is not redacted", "users", "email", false},
		{"merges.uid is redacted (both accounts' older links carry it)", "merges", "uid", true},
		{"merges.secret is redacted (each account's link key is made from it)", "merges", "secret", true},
		{"uid on another table is not redacted", "users_logins", "uid", false},
		{"users_emails.validatekey is redacted (it confirms the address)", "users_emails", "validatekey", true},
		{"users_logins.salt is redacted with the password it goes with", "users_logins", "salt", true},
		{"users_exports.tag is redacted (it fetches the export)", "users_exports", "tag", true},
		{"validatekey on another table is not redacted", "other_table", "validatekey", false},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			redact := redactColFor(c.table)
			assert.Equal(t, c.want, redact(c.col), c.name)
		})
	}
}

// inClause builds a "(?,?,...)" placeholder group matching the id count, or
// ("", nil) for an empty id set so callers can skip the IN entirely.
func TestInClause(t *testing.T) {
	t.Run("empty ids returns empty placeholder and nil args", func(t *testing.T) {
		ph, args := inClause(nil)
		assert.Equal(t, "", ph)
		assert.Nil(t, args)

		ph2, args2 := inClause([]interface{}{})
		assert.Equal(t, "", ph2)
		assert.Nil(t, args2)
	})

	t.Run("single id", func(t *testing.T) {
		ph, args := inClause([]interface{}{int64(5)})
		assert.Equal(t, "(?)", ph)
		assert.Equal(t, []interface{}{int64(5)}, args)
	})

	t.Run("multiple ids - one placeholder per id, args returned unchanged and in order", func(t *testing.T) {
		ids := []interface{}{int64(1), int64(2), int64(3)}
		ph, args := inClause(ids)
		assert.Equal(t, "(?,?,?)", ph)
		assert.Equal(t, ids, args)
	})
}

// findSpec returns the spec for a table, or nil.
func findSpec(specs []dbSpec, table string) *dbSpec {
	for i := range specs {
		if specs[i].table == table {
			return &specs[i]
		}
	}
	return nil
}

// chat_messages is the one extraction that could not be pulled for every chat a
// member is in. A moderator sits in the roster of every Mod2Mod and User2Mod
// chat on their groups - one real admin is in 18,664 rooms - and pulling all of
// their messages with no date bound could not finish inside the caller's
// timeout, so that member could never be investigated at all. Room membership
// stays complete; only the message bodies are anchored on the rooms that were
// active inside the dump's own ?since= window.
func TestBuildDBSpecs_ChatMessagesAreWindowed(t *testing.T) {
	since := time.Date(2026, 5, 7, 0, 0, 0, 0, time.UTC)
	allChats := []interface{}{int64(1), int64(2), int64(3)}
	recentChats := []interface{}{int64(3)}

	specs := buildDBSpecs(42, allChats, recentChats, nil, nil, since)

	msgs := findSpec(specs, "chat_messages")
	assert.NotNil(t, msgs)
	assert.Equal(t, "chatid IN (?) AND date >= ?", msgs.where,
		"anchored on the recent rooms only, and bounded by the window")
	assert.Equal(t, []interface{}{int64(3), since}, msgs.args)

	// Which conversations someone is in is cheap and support needs all of it.
	rooms := findSpec(specs, "chat_rooms")
	assert.NotNil(t, rooms)
	assert.Equal(t, "id IN (?,?,?)", rooms.where)
	assert.Equal(t, allChats, rooms.args)

	// The roster is the member's own rows everywhere plus everyone's rows in
	// the active rooms - not every member of every old mod chat.
	roster := findSpec(specs, "chat_roster")
	assert.NotNil(t, roster)
	assert.Equal(t, "userid = ? OR chatid IN (?)", roster.where)
	assert.Equal(t, []interface{}{int64(42), int64(3)}, roster.args)

	// Held records are keyed on the member only: chat_messages_held has no
	// chatid column (its msgid references chat_messages.id), so the previous
	// chatid-anchored spec was invalid SQL and 1054'd on every real dump.
	held := findSpec(specs, "chat_messages_held")
	assert.NotNil(t, held)
	assert.Equal(t, "userid = ?", held.where)
}

// A member with rooms but none active in the window gets no chat_messages spec
// at all, rather than an "IN ()" that would be invalid SQL.
func TestBuildDBSpecs_NoRecentChatsMeansNoMessageSpec(t *testing.T) {
	since := time.Date(2026, 5, 7, 0, 0, 0, 0, time.UTC)
	specs := buildDBSpecs(42, []interface{}{int64(1)}, nil, nil, nil, since)

	assert.Nil(t, findSpec(specs, "chat_messages"))
	assert.NotNil(t, findSpec(specs, "chat_rooms"), "membership is still collected")
	roster := findSpec(specs, "chat_roster")
	assert.NotNil(t, roster)
	assert.Equal(t, "userid = ?", roster.where, "the member's own roster rows, no IN ()")
}

// A member with no chats at all still gets their own held messages.
func TestBuildDBSpecs_NoChatsAtAll(t *testing.T) {
	since := time.Date(2026, 5, 7, 0, 0, 0, 0, time.UTC)
	specs := buildDBSpecs(42, nil, nil, nil, nil, since)

	assert.Nil(t, findSpec(specs, "chat_rooms"))
	assert.Nil(t, findSpec(specs, "chat_messages"))
	held := findSpec(specs, "chat_messages_held")
	assert.NotNil(t, held)
	assert.Equal(t, "userid = ?", held.where)
}

// Which experiment arm each send, reply or promise to a member used is theirs, so support's dump of
// the member carries it, keyed on the member alone. The table may not exist on a schema that has not
// had the SQL run; a spec for a table that is absent is skipped quietly when the dump runs.
func TestBuildDBSpecs_ExperimentExposuresAreCollected(t *testing.T) {
	since := time.Date(2026, 5, 7, 0, 0, 0, 0, time.UTC)
	specs := buildDBSpecs(42, nil, nil, nil, nil, since)

	exposures := findSpec(specs, "ux_experiment_exposures")
	assert.NotNil(t, exposures)
	assert.Equal(t, "userid = ?", exposures.where)
	assert.Equal(t, []interface{}{int64(42)}, exposures.args)
	assert.Equal(t, 0, exposures.limit, "all of the member's rows")
}

// The questions Freegle asked a member in a chat (the reply confirmation) and how they answered are theirs, and
// support is asked why a reply did not arrive, so the dump of the member carries them, keyed on the member alone.
func TestBuildDBSpecs_ReplyQuestionsAreCollected(t *testing.T) {
	since := time.Date(2026, 5, 7, 0, 0, 0, 0, time.UTC)
	specs := buildDBSpecs(42, nil, nil, nil, nil, since)

	prompts := findSpec(specs, "chat_prompts")
	assert.NotNil(t, prompts)
	assert.Equal(t, "userid = ?", prompts.where)
	assert.Equal(t, []interface{}{int64(42)}, prompts.args)
	assert.Equal(t, 0, prompts.limit, "all of the member's rows")
}

// What a member answered to the UX questions in microvolunteering, including any free text, is
// theirs: a subject access request has to include it.
func TestBuildDBSpecs_IncludesUxPromptResponses(t *testing.T) {
	specs := buildDBSpecs(42, nil, nil, nil, nil, time.Date(2026, 5, 7, 0, 0, 0, 0, time.UTC))

	ux := findSpec(specs, "ux_prompt_responses")
	assert.NotNil(t, ux)
	assert.Equal(t, "userid = ?", ux.where)
	assert.Equal(t, []interface{}{int64(42)}, ux.args)
}
