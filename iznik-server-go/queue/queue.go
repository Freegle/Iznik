package queue

import (
	"encoding/json"
	"log"

	"github.com/freegle/iznik-server-go/database"
	"gorm.io/gorm"
)

// Task types for the background_tasks queue.
// Go inserts rows with these types; iznik-batch processes them.
const (
	// TaskPushNotifyGroupMods sends FCM push notifications to all moderators of a group.
	TaskPushNotifyGroupMods = "push_notify_group_mods"

	// TaskEmailChitchatReport sends a report email to ChitChat support when a newsfeed post is reported.
	TaskEmailChitchatReport = "email_chitchat_report"

	// TaskEmailCharitySignup sends a notification email to partnerships@ilovefreegle.org when a charity signs up.
	TaskEmailCharitySignup = "email_charity_signup"

	// TaskEmailDonateExternal sends a notification email to info@ilovefreegle.org when an external donation is recorded.
	TaskEmailDonateExternal = "email_donate_external"

	// TaskEmailForgotPassword sends a password reset email with auto-login link.
	TaskEmailForgotPassword = "email_forgot_password"

	// TaskEmailUnsubscribe sends an unsubscribe confirmation email with auto-login link.
	TaskEmailUnsubscribe = "email_unsubscribe"

	// TaskEmailMerge sends merge offer emails to both users involved in a merge.
	TaskEmailMerge = "email_merge"

	// TaskEmailMergeCheck asks the other account of a merge offer whether it agrees, after the first yes.
	TaskEmailMergeCheck = "email_merge_check"

	// TaskEmailMergeDone tells a member that a merge offer has joined their two accounts.
	TaskEmailMergeDone = "email_merge_done"

	// TaskEmailVerify sends a verification email when a user adds a new email address.
	TaskEmailVerify = "email_verify"

	// TaskFreebieAlertsAdd notifies freebiealerts.app about a new Offer post.
	TaskFreebieAlertsAdd = "freebie_alerts_add"

	// TaskFreebieAlertsRemove removes a post from freebiealerts.app when it's taken/received.
	TaskFreebieAlertsRemove = "freebie_alerts_remove"

	// TaskRemapPostcodes triggers postcode-to-area remapping after a location geometry change.
	TaskRemapPostcodes = "remap_postcodes"

	// TaskUserForget immediately wipes a user's personal data (GDPR erasure).
	// Queued by admin/support DELETE /user; processed by iznik-batch UserManagementService::forgetUser().
	TaskUserForget = "user_forget"

	// TaskConcernKeywordBackfill applies a newly created Freegle-wide 'block' concern keyword to the
	// last 24 hours of chat messages and posts, which arrived before the keyword existed.
	// Queued by CreateConcernKeyword; processed by iznik-batch BlockedKeywordBackfillService.
	TaskConcernKeywordBackfill = "concern_keyword_backfill"

	// TaskPushNotifyChatMessage sends the FCM push for one chat message to the members it is for.
	// The reply question (chat/replyconfirm.go) is written already processed, so it never passes through
	// chats:process-incoming, which is what queues the push for an ordinary message.
	TaskPushNotifyChatMessage = "push_notify_chat_message"

	// TaskEmailAdminTest sends a test copy of an ADMIN, built as a member would get it, to one address.
	// Queued by the ModTools ADMIN Test action; processed by iznik-batch ProcessBackgroundTasksCommand.
	TaskEmailAdminTest = "email_admin_test"

	// TaskReferToSupport is a moderator referring a chat to Support. It is not handled by
	// ProcessBackgroundTasksCommand: support:first-pass in iznik-batch takes it, runs the AI first pass
	// and mails Support.
	TaskReferToSupport = "refer_to_support"

	// TaskBulkInterestChanged tells a member, in their chat, that the giver changed what they asked
	// for on a post with a list of items. Queued a minute ahead by message.handleBulkInterest so a
	// run of changes makes one line; processed by iznik-batch ProcessBackgroundTasksCommand.
	TaskBulkInterestChanged = "bulk_interest_changed"
)

// QueueTask inserts a task into the background_tasks table for async processing by iznik-batch.
func QueueTask(taskType string, data map[string]interface{}) error {
	return QueueTaskTx(database.DBConn, taskType, data)
}

// QueueTaskTx is QueueTask on the given connection, so a task can be queued inside a transaction
// and is only queued if the transaction commits.
func QueueTaskTx(db *gorm.DB, taskType string, data map[string]interface{}) error {
	jsonData, err := json.Marshal(data)
	if err != nil {
		log.Printf("Failed to marshal task data for type %s: %v", taskType, err)
		return err
	}

	result := db.Table("background_tasks").Create(map[string]interface{}{
		"task_type": taskType,
		"data":      string(jsonData),
	})

	if result.Error != nil {
		log.Printf("Failed to queue task type %s: %v", taskType, result.Error)
		return result.Error
	}

	return nil
}
