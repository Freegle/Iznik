package housekeeper

import (
	"log"
	"strings"
	"time"

	"github.com/freegle/iznik-server-go/auth"
	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/queue"
	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// TaskHousekeeperNotify is the background_tasks type for housekeeping notifications.
const TaskHousekeeperNotify = "housekeeper_notify"

// TaskInfo describes a single task from the extension's registry.
type TaskInfo struct {
	TaskKey       string `json:"task_key"`
	Name          string `json:"name"`
	Description   string `json:"description"`
	IntervalHours int    `json:"interval_hours"`
	Enabled       bool   `json:"enabled"`
	Placeholder   bool   `json:"placeholder"`
}

// NotifyRequest is the JSON body sent by the Chrome extension.
type NotifyRequest struct {
	Task      string      `json:"task"`
	Status    string      `json:"status"`
	Summary   string      `json:"summary"`
	Timestamp string      `json:"timestamp"`
	Email     string      `json:"email"`
	Data      interface{} `json:"data"`
	Registry  []TaskInfo  `json:"registry"`
}

// HousekeeperTask is the DB row returned by ListTasks.
type HousekeeperTask struct {
	ID            uint64     `json:"id"`
	TaskKey       string     `json:"task_key"`
	Name          string     `json:"name"`
	Description   string     `json:"description"`
	IntervalHours int        `json:"interval_hours"`
	StartDate     *string    `json:"start_date"`
	Enabled       bool       `json:"enabled"`
	Placeholder   bool       `json:"placeholder"`
	LastRunAt     *time.Time `json:"last_run_at"`
	LastStatus    *string    `json:"last_status"`
	LastSummary   *string    `json:"last_summary"`
	LastLog       *string    `json:"last_log"`
	UpdatedAt     time.Time  `json:"updated_at"`
	Overdue       bool       `json:"overdue"`
}

// Notify receives housekeeping task results from the Chrome extension and
// queues a background task for Laravel to process.
//
// Requires system admin authentication via JWT.
func Notify(c *fiber.Ctx) error {
	myid := auth.WhoAmI(c)

	if myid == 0 {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "Not logged in"})
	}

	if !auth.IsAdminOrSupport(myid) {
		return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"error": "Admin or support required"})
	}

	var req NotifyRequest
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid JSON"})
	}

	if req.Task == "" || req.Status == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "task and status are required"})
	}

	log.Printf("[Housekeeper] User %d submitted %s result: %s — %s", myid, req.Task, req.Status, req.Summary)

	// Queue for Laravel processing.
	err := queue.QueueTask(TaskHousekeeperNotify, map[string]interface{}{
		"task":      req.Task,
		"status":    req.Status,
		"summary":   req.Summary,
		"timestamp": req.Timestamp,
		"email":     req.Email,
		"data":      req.Data,
	})

	if err != nil {
		log.Printf("[Housekeeper] Failed to queue task: %v", err)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to queue"})
	}

	// Upsert registry entries if provided.
	if len(req.Registry) > 0 {
		upsertRegistry(req.Registry)
	}

	// Update last_run for the current task.
	upsertLastRun(req.Task, req.Status, req.Summary)

	return c.JSON(fiber.Map{"queued": true})
}

// upsertRegistry inserts or updates housekeeper_tasks rows from the extension's registry.
func upsertRegistry(registry []TaskInfo) {
	db := database.DBConn

	for _, t := range registry {
		if t.TaskKey == "" {
			continue
		}

		db.Table("housekeeper_tasks").Clauses(clause.OnConflict{
			DoUpdates: clause.Set{
				{Column: clause.Column{Name: "name"}, Value: clause.Column{Table: "excluded", Name: "name"}},
				{Column: clause.Column{Name: "description"}, Value: clause.Column{Table: "excluded", Name: "description"}},
				{Column: clause.Column{Name: "interval_hours"}, Value: clause.Column{Table: "excluded", Name: "interval_hours"}},
				{Column: clause.Column{Name: "enabled"}, Value: clause.Column{Table: "excluded", Name: "enabled"}},
				{Column: clause.Column{Name: "placeholder"}, Value: clause.Column{Table: "excluded", Name: "placeholder"}},
				{Column: clause.Column{Name: "updated_at"}, Value: gorm.Expr("NOW()")},
			},
		}).Create(map[string]interface{}{
			"task_key":       t.TaskKey,
			"name":           t.Name,
			"description":    t.Description,
			"interval_hours": t.IntervalHours,
			"enabled":        t.Enabled,
			"placeholder":    t.Placeholder,
			"updated_at":     gorm.Expr("NOW()"),
		})
	}
}

// upsertLastRun updates the last_run_at, last_status, and last_summary for a task.
func upsertLastRun(taskKey, status, summary string) {
	db := database.DBConn

	db.Table("housekeeper_tasks").Clauses(clause.OnConflict{
		DoUpdates: clause.Set{
			{Column: clause.Column{Name: "last_run_at"}, Value: gorm.Expr("NOW()")},
			{Column: clause.Column{Name: "last_status"}, Value: clause.Column{Table: "excluded", Name: "last_status"}},
			{Column: clause.Column{Name: "last_summary"}, Value: clause.Column{Table: "excluded", Name: "last_summary"}},
			{Column: clause.Column{Name: "updated_at"}, Value: gorm.Expr("NOW()")},
		},
	}).Create(map[string]interface{}{
		"task_key":     taskKey,
		"name":         taskKey,
		"last_run_at":  gorm.Expr("NOW()"),
		"last_status":  status,
		"last_summary": summary,
		"updated_at":   gorm.Expr("NOW()"),
	})
}

// CompleteTask marks a placeholder (manual) housekeeping task as done.
//
// Requires support or admin authentication via JWT.
func CompleteTask(c *fiber.Ctx) error {
	myid := auth.WhoAmI(c)

	if myid == 0 {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "Not logged in"})
	}

	if !auth.IsAdminOrSupport(myid) {
		return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"error": "Support or admin required"})
	}

	taskKey := c.Params("key")
	if taskKey == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "task key is required"})
	}

	db := database.DBConn

	result := db.Table("housekeeper_tasks").Where("task_key = ? AND placeholder = 1", taskKey).
		Updates(map[string]interface{}{
			"last_run_at":  gorm.Expr("NOW()"),
			"last_status":  gorm.Expr("'success'"),
			"last_summary": gorm.Expr("'Marked done manually'"),
			"updated_at":   gorm.Expr("NOW()"),
		})

	if result.Error != nil {
		log.Printf("[Housekeeper] CompleteTask error: %v", result.Error)
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to update"})
	}

	if result.RowsAffected == 0 {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Task not found or not a manual task"})
	}

	log.Printf("[Housekeeper] User %d marked %s as done", myid, taskKey)

	return c.JSON(fiber.Map{"completed": true})
}

// ListTasks returns all housekeeper tasks with an overdue flag.
//
// Requires support or admin authentication via JWT.
func ListTasks(c *fiber.Ctx) error {
	myid := auth.WhoAmI(c)

	if myid == 0 {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "Not logged in"})
	}

	if !auth.IsAdminOrSupport(myid) {
		return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"error": "Support or admin required"})
	}

	db := database.DBConn

	var tasks []HousekeeperTask
	result := db.Table("housekeeper_tasks").Order("task_key").Scan(&tasks)

	if result.Error != nil {
		log.Printf("[Housekeeper] ListTasks query error: %v", result.Error)
		return c.JSON([]HousekeeperTask{})
	}

	if tasks == nil {
		tasks = []HousekeeperTask{}
	}

	// Compute overdue flag.
	now := time.Now()
	for i := range tasks {
		if tasks[i].LastRunAt == nil {
			// If there's a start_date, only overdue if we're past the first occurrence.
			if tasks[i].StartDate != nil {
				sd, err := time.Parse("2006-01-02", *tasks[i].StartDate)
				if err == nil {
					tasks[i].Overdue = now.After(sd)
				} else {
					tasks[i].Overdue = true
				}
			} else {
				tasks[i].Overdue = true
			}
		} else {
			deadline := tasks[i].LastRunAt.Add(time.Duration(tasks[i].IntervalHours) * time.Hour)
			tasks[i].Overdue = now.After(deadline)
		}
	}

	return c.JSON(tasks)
}

// CronJob describes a scheduled Laravel command for display in the SysAdmin dashboard.
type CronJob struct {
	Command         string     `json:"command"`
	Name            string     `json:"name"`
	Description     string     `json:"description"`
	Schedule        string     `json:"schedule"`
	IntervalMinutes int        `json:"interval_minutes"`
	Category        string     `json:"category"`
	Active          bool       `json:"active"`
	LastRunAt       *time.Time `json:"last_run_at"`
	LastFinishedAt  *time.Time `json:"last_finished_at"`
	LastExitCode    *int       `json:"last_exit_code"`
	LastOutput      *string    `json:"last_output"`
}

// cronJobStatus is the DB row from cron_job_status.
type cronJobStatus struct {
	Command        string     `json:"command"`
	LastRunAt      *time.Time `json:"last_run_at"`
	LastFinishedAt *time.Time `json:"last_finished_at"`
	LastExitCode   *int       `json:"last_exit_code"`
	LastOutput     *string    `json:"last_output"`
}

// cronJobs is the static registry of all Laravel scheduled commands, and of the
// host maintenance jobs that report through `artisan cron:record` (at the end).
//
// To keep the Laravel entries in sync with the live scheduler, run:
//   docker exec freegledocker-batch-prod php artisan schedule:list
// and update the entries below to match.
var cronJobs = []CronJob{
	// System
	{Command: "deploy:green-master", Name: "Code Deployed", Description: "Overdue when a commit that passed CI on master has not been deployed within 7 days; deploy:check-lag works this out hourly from the production branch", Schedule: "Checked hourly", IntervalMinutes: 10080, Category: "System", Active: true},
	{Command: "queue:background-tasks", Name: "Background Task Queue", Description: "Processes tasks queued by Go API (push notifications, emails)", Schedule: "Every minute", IntervalMinutes: 1, Category: "System", Active: true},

	// Email — Chat Notifications
	{Command: "mail:chat:user2user", Name: "Chat: User to User", Description: "Sends email notifications for user-to-user chat messages", Schedule: "Every minute", IntervalMinutes: 1, Category: "Email — Chat", Active: true},
	{Command: "mail:chat:mod2mod", Name: "Chat: Mod to Mod", Description: "Sends email notifications for moderator-to-moderator chat messages", Schedule: "Every minute", IntervalMinutes: 1, Category: "Email — Chat", Active: true},
	{Command: "mail:chat:user2mod", Name: "Chat: User to Mod", Description: "Sends email notifications for user-to-moderator chat messages", Schedule: "Every minute", IntervalMinutes: 1, Category: "Email — Chat", Active: true},

	// Email — Member Engagement
	{Command: "mail:welcome:send", Name: "Welcome Emails", Description: "Sends welcome emails to new members", Schedule: "Every minute", IntervalMinutes: 1, Category: "Email — Engagement", Active: true},
	{Command: "mail:notifications:chaseup", Name: "Notification Chase-up", Description: "Sends emails for unseen, unmailed site notifications", Schedule: "Every 5 minutes", IntervalMinutes: 5, Category: "Email — Engagement", Active: true},

	// Email — Admin
	{Command: "mail:admin:copy", Name: "Admin Copy", Description: "Creates per-group copies of suggested admin emails for moderator approval", Schedule: "Every minute", IntervalMinutes: 1, Category: "Email — Admin", Active: true},
	{Command: "mail:admin:send", Name: "Admin Send", Description: "Sends approved admin emails to group members", Schedule: "Every minute", IntervalMinutes: 1, Category: "Email — Admin", Active: true},
	{Command: "mail:admin:chase", Name: "Admin Chase", Description: "Reminds moderators about pending suggested admin emails (after 48h)", Schedule: "Hourly", IntervalMinutes: 60, Category: "Email — Admin", Active: true},

	// Email — Bounces
	{Command: "mail:bounced", Name: "Bounce Processing", Description: "Processes bounced emails and marks addresses as invalid", Schedule: "Hourly", IntervalMinutes: 60, Category: "Email — Bounces", Active: true},

	// Messages — Lifecycle
	{Command: "messages:auto-approve", Name: "Auto-Approve", Description: "Auto-approves pending messages after 48 hours", Schedule: "Hourly", IntervalMinutes: 60, Category: "Messages — Lifecycle", Active: true},
	{Command: "messages:auto-repost", Name: "Auto-Repost", Description: "Reposts messages based on group repost settings", Schedule: "Hourly", IntervalMinutes: 60, Category: "Messages — Lifecycle", Active: true},
	{Command: "messages:chase-up", Name: "Chase Up", Description: "Chases up messages with replies but no outcome", Schedule: "Hourly", IntervalMinutes: 60, Category: "Messages — Lifecycle", Active: true},
	{Command: "messages:process-expired --spatial", Name: "Process Expired", Description: "Marks deadline-expired messages as expired and cleans up the spatial index entries for already-expired messages", Schedule: "Daily at 3am", IntervalMinutes: 1440, Category: "Messages — Lifecycle", Active: true},
	{Command: "messages:remap-subjects", Name: "Remap Subjects", Description: "Updates message subjects when associated location names have changed", Schedule: "Every 5 minutes", IntervalMinutes: 5, Category: "Messages — Lifecycle", Active: true},

	// Messages — Index & Search
	// (Retired: messages:update-index / messages:deindex — the keyword search
	// index is gone; search is served from vector embeddings below.)
	{Command: "messages:update-spatial-index", Name: "Spatial Index", Description: "Updates messages_spatial: upserts recent messages, applies outcomes, removes deleted/old/non-approved entries", Schedule: "Every 5 minutes", IntervalMinutes: 5, Category: "Messages — Index", Active: true},
	{Command: "embeddings:generate", Name: "Vector Embeddings", Description: "Generates vector embeddings for new messages (semantic search)", Schedule: "Every 5 minutes", IntervalMinutes: 5, Category: "Messages — Index", Active: true},

	// Cleanup & Purges
	{Command: "mail:spool:process --cleanup --cleanup-days=7", Name: "Spool Cleanup", Description: "Cleans up sent emails older than 7 days from spool directory", Schedule: "Daily at 4am", IntervalMinutes: 1440, Category: "Cleanup", Active: true},
	{Command: "mail:cleanup-archive", Name: "Email Archive Cleanup", Description: "Removes incoming email archives older than 48 hours", Schedule: "Hourly", IntervalMinutes: 60, Category: "Cleanup", Active: true},
	{Command: "cleanup:search-duplicates", Name: "Search Dedup", Description: "Deduplicates consecutive searches", Schedule: "Hourly", IntervalMinutes: 60, Category: "Cleanup", Active: true},
	{Command: "cleanup:chat-duplicates", Name: "Chat Dedup", Description: "Deduplicates consecutive chat messages", Schedule: "Every 2 hours", IntervalMinutes: 120, Category: "Cleanup", Active: true},
	{Command: "cleanup:sessions", Name: "Session Cleanup", Description: "Cleans up old sessions and login links", Schedule: "Daily at 3am", IntervalMinutes: 1440, Category: "Cleanup", Active: true},
	// NB: the V1 "WhatJobs Spam" cleanup (bodyhash>50 deletion) was deliberately NOT
	// ported to Laravel. Click analysis (email_tracking_clicks) shows those nationwide
	// duplicate roles are the top click/revenue driver, so they are deduped to the
	// nearest copy in the spatial-knn jobs query (jobsDedupKey on bodyhash), not deleted.
	{Command: "purge:chats", Name: "Purge Chats", Description: "Daily purge of spam chat messages, empty rooms, orphaned chat images", Schedule: "Daily at 2am", IntervalMinutes: 1440, Category: "Cleanup", Active: true},
	{Command: "purge:logs", Name: "Purge Logs", Description: "Daily log/bounce/likes purge across 16 log tables", Schedule: "Daily at 3:30am", IntervalMinutes: 1440, Category: "Cleanup", Active: true},
	{Command: "purge:messages", Name: "Purge Messages", Description: "Purges messages_history, pending/draft/non-Freegle/deleted/stranded messages, HTML body, message source, orphans", Schedule: "Daily at 2:30am", IntervalMinutes: 1440, Category: "Cleanup", Active: true},

	// Data & Integrations
	{Command: "data:update-cpi", Name: "CPI Data Update", Description: "Fetches UK CPI inflation data from ONS for reuse benefit calculations", Schedule: "Monthly", IntervalMinutes: 43200, Category: "Data", Active: true},
	{Command: "data:fetch-app-versions", Name: "App Versions Fetch", Description: "Fetches latest iOS and Android app versions from app stores. Fails when a store cannot be read, so a broken fetch is not mistaken for a stalled release", Schedule: "Every 6 hours", IntervalMinutes: 360, Category: "Data", Active: true},
	{Command: "data:check-app-releases", Name: "App Store Releases", Description: "Fails when Freegle or ModTools has had no public App Store or Google Play release for more than 14 days: the weekly promotion is stuck (emulator tests failing, or Apple refusing the version). Turns this tab red", Schedule: "Hourly", IntervalMinutes: 60, Category: "Data", Active: true},
	{Command: "domains:update-common", Name: "Common Domains", Description: "Updates domains_common table with email domains used by > 1000 users", Schedule: "Weekly (Fri 7am)", IntervalMinutes: 10080, Category: "Data", Active: true},
	{Command: "integrations:sync-lovejunk", Name: "LoveJunk Sync", Description: "Syncs Freegle Offer messages with the LoveJunk partner API", Schedule: "Every minute", IntervalMinutes: 1, Category: "Data", Active: true},
	{Command: "donations:update-ads-target", Name: "Ads-off Target", Description: "Updates the ads-off donation target based on recent donations", Schedule: "Every minute", IntervalMinutes: 1, Category: "Data", Active: true},

	// Monitoring
	{Command: "monitor:email-health", Name: "Email Health", Description: "Alerts if incoming/outgoing email flow drops below thresholds", Schedule: "Every 15 minutes", IntervalMinutes: 15, Category: "Monitoring", Active: true},
	{Command: "emails:validate", Name: "Validate Emails", Description: "Daily syntactic email validation for newly-added addresses (last 30 days)", Schedule: "Daily at 5:20am UTC", IntervalMinutes: 1440, Category: "Monitoring", Active: true},

	// AI & Analytics
	{Command: "ai:usage-counts:update", Name: "AI Usage Counts", Description: "Updates usage counts for AI-generated images across posts", Schedule: "Hourly", IntervalMinutes: 60, Category: "AI & Analytics", Active: true},
	{Command: "messages:generate-illustrations", Name: "AI Illustrations: Messages", Description: "Generates AI illustrations for messages with no photos (via pollinations.ai)", Schedule: "Every minute", IntervalMinutes: 1, Category: "AI & Analytics", Active: true},
	{Command: "jobs:generate-illustrations", Name: "AI Illustrations: Jobs", Description: "Generates AI illustrations for canonical job categories (pre-caching)", Schedule: "Every 30 minutes", IntervalMinutes: 30, Category: "AI & Analytics", Active: true},
	{Command: "microvolunteering:score", Name: "Microvolunteering Score", Description: "Scores microvolunteering actions by quorum verdict and promotes accurate users from Basic to Moderate trust", Schedule: "Daily at 11pm", IntervalMinutes: 1440, Category: "AI & Analytics", Active: true},
	{Command: "data:git-summary", Name: "Git Summary", Description: "Sends AI-powered summary of weekly code changes to Discourse", Schedule: "Weekly (Wed 6pm)", IntervalMinutes: 10080, Category: "AI & Analytics", Active: true},

	// Groups & Chats
	{Command: "groups:update-counts", Name: "Group Member Counts", Description: "Hourly group member/mod count refresh", Schedule: "Hourly", IntervalMinutes: 60, Category: "Groups & Chats", Active: true},
	{Command: "groups:update-stats", Name: "Group Stats", Description: "Daily group stats: repost settings, polyindex, activity/funding, mod counts, stats_outcomes", Schedule: "Daily at 2am", IntervalMinutes: 1440, Category: "Groups & Chats", Active: true},
	{Command: "chats:update-counts", Name: "Chat Counts", Description: "Hourly chat-room message count refresh + reopens closed User2Mod chats with unseen mod replies", Schedule: "Hourly", IntervalMinutes: 60, Category: "Groups & Chats", Active: true},
	{Command: "chats:update-expected", Name: "Chat Reply Expected", Description: "Updates chat reply-expectation tracking and per-user reply-time metrics", Schedule: "Every 5 minutes", IntervalMinutes: 5, Category: "Groups & Chats", Active: true},
	{Command: "chats:process-incoming", Name: "Process Incoming Chats", Description: "Processes pending chat messages (processingrequired=1) — spam checks, roster update, reopen closed chats", Schedule: "Every minute", IntervalMinutes: 1, Category: "Groups & Chats", Active: true},
	{Command: "memberships:process", Name: "Process Memberships", Description: "Processes pending membership history entries — sends per-group welcome emails, flags reviewed members", Schedule: "Every minute", IntervalMinutes: 1, Category: "Groups & Chats", Active: true},

	// Locations
	{Command: "locations:fix-skewed", Name: "Fix Skewed Locations", Description: "Fixes locations where latitude and longitude are swapped (and updates referenced messages)", Schedule: "Daily at 5am", IntervalMinutes: 1440, Category: "Locations", Active: true},

	// User Management
	{Command: "users:update-ratings", Name: "Rating Visibility", Description: "Updates rating visibility based on whether the rater and ratee actually had chat interaction", Schedule: "Every 10 minutes", IntervalMinutes: 10, Category: "User Management", Active: true},
	{Command: "users:update-support-roles", Name: "Support Roles", Description: "Grants or removes Support Tools access based on team membership (never downgrades Admin users)", Schedule: "Hourly", IntervalMinutes: 60, Category: "User Management", Active: true},
	{Command: "users:update-lastaccess", Name: "Last Access", Description: "Hourly fallback users.lastaccess update from chat / membership activity", Schedule: "Hourly", IntervalMinutes: 60, Category: "User Management", Active: true},
	{Command: "users:update-modmails", Name: "Mod Mails Sync", Description: "Syncs recent mod actions into users_modmails (rejected/deleted/replied) and prunes old entries", Schedule: "Every 5 minutes", IntervalMinutes: 5, Category: "User Management", Active: true},
	{Command: "users:remap-locations", Name: "Remap Locations", Description: "Updates cached location names in user settings when the canonical name has changed", Schedule: "Daily at 5am", IntervalMinutes: 1440, Category: "User Management", Active: true},
	{Command: "users:process-exports", Name: "GDPR Exports", Description: "Processes pending GDPR data export requests; purges export data older than 7 days", Schedule: "Every minute", IntervalMinutes: 1, Category: "User Management", Active: true},
	{Command: "users:update-engagement", Name: "Engagement Classification", Description: "Updates user engagement classifications (New / Occasional / Frequent / Obsessed / Inactive / Dormant) based on recent activity", Schedule: "Daily at 3am", IntervalMinutes: 1440, Category: "User Management", Active: true},
	// Worth watching: this is the only writer of users_approxlocs, and the rippling reach query
	// drives off that table, so a silently-stopped run makes new members invisible to reach
	// without anything else going red. That is exactly what happened between V1's removal and
	// the Laravel port.
	{Command: "users:update-approx-locs", Name: "Approx Locations", Description: "Refreshes users_approxlocs, the ~400m-blurred point cloud of recently-active members that drives the rippling reach query; prunes members inactive for 6 months", Schedule: "Daily at 4:45am", IntervalMinutes: 1440, Category: "User Management", Active: true},
	{Command: "users:cleanup", Name: "User Cleanup", Description: "Cleans up Yahoo Groups users, inactive users, GDPR forgets, and fully forgotten users", Schedule: "Daily (6am)", IntervalMinutes: 1440, Category: "User Management", Active: true},
	{Command: "users:fix-tn-names", Name: "Fix TN Names", Description: "Extracts display names from TrashNothing email addresses (firstname-groupid@trashnothing.com) for users with no first/last name", Schedule: "Daily at 6:30am", IntervalMinutes: 1440, Category: "User Management", Active: true},

	// Cleanup additions
	{Command: "cleanup:archive-profile-images", Name: "Archive Profile Images", Description: "Removes older duplicate profile images (keeps most recent per user) and orphan rows where userid IS NULL", Schedule: "Daily at 10:30pm", IntervalMinutes: 1440, Category: "Cleanup", Active: true},

	// Messages — Index additions
	{Command: "messages:update-visualise", Name: "Update Visualise", Description: "Records taken-OFFER messages into the visualise table for the map view (one row per from→to within 30 km)", Schedule: "Every 5 minutes", IntervalMinutes: 5, Category: "Messages — Index", Active: true},

	// Groups & Chats additions
	{Command: "groups:check-boundaries", Name: "Boundary Geometry Check", Description: "Validates each Freegle group's CGA/DPA polygon intersection against authority 74579; emails geeks on error", Schedule: "Every 5 minutes", IntervalMinutes: 5, Category: "Groups & Chats", Active: true},
	{Command: "groups:check-mod-welfare", Name: "Mod Welfare Check", Description: "Detects inactive moderators (no activity for 6 months); emails group owners or mentors", Schedule: "Weekly (Mon 3pm)", IntervalMinutes: 10080, Category: "Groups & Chats", Active: true},
	{Command: "groups:welcome-review", Name: "Welcome Mail Review", Description: "Sends each group's welcome email to its mods once a year for review (dedupes via groups.welcomereview)", Schedule: "Daily at 3pm", IntervalMinutes: 1440, Category: "Groups & Chats", Active: true},
	{Command: "groups:remind-customisation", Name: "Customisation Reminder", Description: "Reminds mods about missing group profile/tagline/welcome customisation", Schedule: "Retired 2026-06-02", IntervalMinutes: 43200, Category: "Groups & Chats", Active: false}, // RETIRED: schedule commented out in console.php; Active:false so it can't false-alarm.
	{Command: "groups:alert-no-messages", Name: "Stale Group Alert", Description: "Alerts mentors about active groups that haven't received messages in 7+ days (excludes test groups)", Schedule: "Daily at 7am", IntervalMinutes: 1440, Category: "Groups & Chats", Active: true},
	{Command: "chats:chaseup-mods", Name: "Chase Up Mods on Chats", Description: "Notifies group mods about User2Mod chats where the member has had no reply for 6.55+ days", Schedule: "Daily at 3:30pm", IntervalMinutes: 1440, Category: "Groups & Chats", Active: true},

	// Newsfeed additions
	{Command: "newsfeed:generate-link-previews", Name: "Newsfeed Link Previews", Description: "Fetches and caches link previews for URLs in newsfeed posts from the last 2 days", Schedule: "Every minute", IntervalMinutes: 1, Category: "Newsfeed", Active: true},
	{Command: "mail:newsfeed-mod-notif", Name: "Newsfeed Mod Notify", Description: "Notifies group mods about new chitchat (newsfeed) posts from their members since they last looked", Schedule: "Daily at 1:30pm", IntervalMinutes: 1440, Category: "Newsfeed", Active: true},

	// Stories
	{Command: "stories:send-to-central", Name: "Stories → Central", Description: "Sends reviewed unsent stories to the central team for newsletter voting", Schedule: "Weekly (Fri 2pm)", IntervalMinutes: 10080, Category: "Stories", Active: true},
	{Command: "stories:ask", Name: "Ask for Stories", Description: "Asks eligible users with outcomes/offers to share their Freegle story", Schedule: "Weekly (Sat 11am)", IntervalMinutes: 10080, Category: "Stories", Active: true},

	// Data & Integrations additions
	// Runs `0 */3 * * *` in [08:00,22:00] UTC plus a daily 05:00 UK run ahead of the
	// digest — NOT hourly. The 05:00 run bridges the overnight gap, so the largest
	// legitimate gap between runs is ~7h (21:00 → 04:00 UTC); IntervalMinutes=480
	// (8h) tolerates that + a slow cold sync without false "overdue". Real failures
	// are caught by the batch-side 24h outcome monitor (ScheduledOutcomeRegistry).
	{Command: "integrations:sync-whatjobs", Name: "WhatJobs Sync", Description: "Imports WhatJobs XML job feeds, geocodes locations, filters spam, scores clickability", Schedule: "Every 3h, 8am–10pm", IntervalMinutes: 480, Category: "Data", Active: true},
	{Command: "integrations:check-whatjobs-freshness", Name: "WhatJobs Feed Freshness", Description: "Fails when the newest job from WhatJobs is more than 48 hours old: the feed has stopped updating, or the sync has stopped. Turns this tab red, so a stale feed is noticed within two days rather than when every job looks old", Schedule: "Hourly", IntervalMinutes: 60, Category: "Data", Active: true},
	{Command: "integrations:sync-restartproject", Name: "Restart Project Sync", Description: "Imports upcoming Restart Project repair café events into community events", Schedule: "Daily at 11pm", IntervalMinutes: 1440, Category: "Data", Active: true},
	{Command: "integrations:sync-repaircafewales", Name: "Repair Cafe Wales Sync", Description: "Imports upcoming Repair Cafe Wales iCal events into community events", Schedule: "Daily at 11pm", IntervalMinutes: 1440, Category: "Data", Active: true},

	// Email — Engagement additions
	{Command: "birthday:send-emails", Name: "Birthday Emails", Description: "Sends birthday celebration emails to members of groups founded on today's date", Schedule: "Daily at noon", IntervalMinutes: 1440, Category: "Email — Engagement", Active: true},
	{Command: "mail:engage", Name: "Engage Emails", Description: "Sends engagement emails to at-risk (about to be inactive) and inactive users", Schedule: "Daily at 4pm", IntervalMinutes: 1440, Category: "Email — Engagement", Active: true},
	{Command: "mail:donations:summary", Name: "Donation Summary", Description: "Sends a running summary of today's donations to the fundraising address", Schedule: "Hourly 6am–10pm", IntervalMinutes: 480, Category: "Email — Engagement", Active: true}, // interval covers the ~8h overnight gap (hourly 06:00-22:00 -> nothing until 06:00) so it doesn't false-alarm each night.
	{Command: "lovejunk:send-tn-invoice", Name: "LoveJunk → TN Invoice", Description: "Calculates the previous month's LoveJunk/TrashNothing split and emails the invoice to TN", Schedule: "Monthly (1st 3pm)", IntervalMinutes: 43200, Category: "Email — Engagement", Active: true},

	// AI & Analytics additions
	{Command: "microvolunteering:notify", Name: "Microvolunteering Notify", Description: "On-site notifications asking active members to review pending/approved messages; per-group eligibility pool + already-notified-today dedup", Schedule: "Every 5 minutes", IntervalMinutes: 5, Category: "AI & Analytics", Active: true},

	// Spam / abuse
	{Command: "users:remove-spammers", Name: "Remove Spam Members", Description: "Removes spam-marked users from groups (bans them, deletes memberships, soft-deletes their messages, rejects pending chat messages, clears their newsfeed/notifications/expected/sessions)", Schedule: "Every 5 minutes", IntervalMinutes: 5, Category: "Spam / Abuse", Active: true},
	{Command: "chats:process-spam", Name: "Chat Spam Processing", Description: "Warns innocent users who chatted with spammers; auto-rejects pending chat messages from probable spammers (>5 rejects/31 days, no approved messages, not a mod)", Schedule: "Every 5 minutes", IntervalMinutes: 5, Category: "Spam / Abuse", Active: true},

	// Email — Admin / Engagement
	{Command: "mail:mod-notifs", Name: "Mod Notifications", Description: "Hourly digest of pending mod work to each moderator (08:00-21:00 only); dedup against last summary or 24h gap", Schedule: "Hourly", IntervalMinutes: 60, Category: "Email — Admin", Active: true},

	// Data & Integrations additions
	{Command: "donations:update-giftaid", Name: "Gift Aid Update", Description: "Identifies postcodes/house numbers on giftaid records, marks eligible donations as giftaidconsent, and sends one-off chase-up emails to donors 2-30 days post-donation", Schedule: "Every 10 minutes", IntervalMinutes: 10, Category: "Data", Active: true},

	// Final V1 crontab migrations
	{Command: "notifications:exhort", Name: "Exhort Active Users", Description: "On-site notification nudge (default \"Tell us your Freegle story!\") to recently-active established users; 90-day per-user cooldown", Schedule: "Every 5 minutes", IntervalMinutes: 5, Category: "Email — Engagement", Active: true},
	{Command: "locations:update-postcodes", Name: "Postcode Refresh", Description: "Downloads the ONS Postcode Directory and adds new postcodes / refreshes moved lat/lng in the locations table", Schedule: "Daily at 3am", IntervalMinutes: 1440, Category: "Locations", Active: true},
	{Command: "donations:paypal-download", Name: "PayPal Download (fallback)", Description: "Fallback: scans the last 30 days of PayPal NVP TransactionSearch results and upserts donations the IPN missed", Schedule: "Every 4 hours (:30)", IntervalMinutes: 240, Category: "Data", Active: true},
	{Command: "discourse:not-signed-up", Name: "Discourse Coverage Check", Description: "Reports Freegle groups with no active mod on Discourse, active mods not signed up, and TrashNothing accounts holding a mod role", Schedule: "Daily at 3:23am", IntervalMinutes: 1440, Category: "Discourse", Active: true},

	// Reconciliation 2026-07-21: tracked scheduler commands that had no registry
	// entry (so they never appeared on the dashboard). IntervalMinutes >= each
	// job's real max gap between runs (incl. ->between windows) so none false-alarm.
	// Core member-facing flow
	{Command: "matches:notify", Name: "Matched-Posts Email", Description: "\"Any of these take your fancy?\" — emails members open Offers/Wanteds near them that vector-match their own posts", Schedule: "Every 10 minutes", IntervalMinutes: 10, Category: "Email — Engagement", Active: true},
	{Command: "mail:digest:unified", Name: "Unified Digest", Description: "The digest engine (daily/immediate/reach modes, sharded); immediate+reach shards run every minute", Schedule: "Continuous, sharded", IntervalMinutes: 15, Category: "Email — Digests", Active: true},
	{Command: "mail:digest:mark-seen", Name: "Digest Mark-Seen", Description: "Marks digested messages as seen for recipients", Schedule: "Hourly", IntervalMinutes: 60, Category: "Email — Digests", Active: true},
	{Command: "mail:tracking:fold", Name: "Email Tracking Fold", Description: "Applies the email tracking journal (image loads and pixel opens) to email_tracking and email_tracking_images, then marks digest posts seen for the opens it applied", Schedule: "Daily at 1:35am", IntervalMinutes: 1440, Category: "Email — Engagement", Active: true},
	{Command: "mail:volunteering-digest", Name: "Volunteering Digest", Description: "Weekly digest of nearby volunteering opportunities", Schedule: "Weekly (Mon 11pm)", IntervalMinutes: 10080, Category: "Email — Digests", Active: true},
	{Command: "mail:events-digest", Name: "Community Events Digest", Description: "Weekly digest of nearby community events", Schedule: "Weekly (Thu 11pm)", IntervalMinutes: 10080, Category: "Email — Digests", Active: true},
	{Command: "push:daily-posts", Name: "Daily Posts Push", Description: "Daily app push of new nearby posts; every 30 min in a 7:30am-12pm window with a once-per-day guard", Schedule: "Daily push (7:30am–12pm)", IntervalMinutes: 1440, Category: "Push", Active: true},
	{Command: "messages:contentcheck", Name: "Content Check", Description: "Runs content checks on pending messages, auto-approving clean ones and flagging the rest to mods", Schedule: "Every minute", IntervalMinutes: 2, Category: "Messages — Lifecycle", Active: true},
	{Command: "tn:sync", Name: "TrashNothing Sync", Description: "Syncs posts, members and chats with TrashNothing", Schedule: "Every minute", IntervalMinutes: 2, Category: "Data", Active: true},
	{Command: "chats:send-tryst-reminders", Name: "Handover Reminders", Description: "Sends calendar invites and reminders for arranged handovers (trysts)", Schedule: "Every minute", IntervalMinutes: 2, Category: "Groups & Chats", Active: true},
	{Command: "chats:review-pending", Name: "Chat Review Chase", Description: "Auto-rejects stuck user-to-mod chat reviews and notifies mods of the backlog", Schedule: "Daily at 9am", IntervalMinutes: 1440, Category: "Groups & Chats", Active: true},

	// Email — donations & engagement
	{Command: "mail:donations:thank", Name: "Donation Thanks", Description: "Thanks recent donors", Schedule: "Daily at 9am", IntervalMinutes: 1440, Category: "Email — Engagement", Active: true},
	{Command: "mail:donations:ask", Name: "Donation Ask", Description: "Emails eligible members asking for a donation", Schedule: "Daily at 5pm", IntervalMinutes: 1440, Category: "Email — Engagement", Active: true},
	{Command: "mail:donations:thank-prep", Name: "Donation Thank-Prep", Description: "Prepares the coordinated daily donor-thanking digest", Schedule: "Daily at 8:30pm", IntervalMinutes: 1440, Category: "Email — Engagement", Active: true},
	{Command: "mail:alerts:send", Name: "Alert Sender", Description: "Sends queued admin/system alert emails to members", Schedule: "Every 10 minutes", IntervalMinutes: 10, Category: "Email — Engagement", Active: true},
	{Command: "charity:notify-signups", Name: "Charity Signup Notify", Description: "Notifies about new charity signups", Schedule: "Hourly", IntervalMinutes: 60, Category: "Email — Engagement", Active: true},
	{Command: "stories:newsletter", Name: "Stories Newsletter", Description: "Monthly member-stories newsletter", Schedule: "Monthly (12th 11pm)", IntervalMinutes: 43200, Category: "Email — Engagement", Active: true},

	// Donations / data / groups
	{Command: "donations:lapse-optouts", Name: "Donation Opt-out Lapse", Description: "Dates undated \"don't ask me to donate\" opt-outs a year ahead and switches off the ones that have lapsed", Schedule: "Daily at 3:15am", IntervalMinutes: 1440, Category: "Data", Active: true},
	{Command: "donations:correct-userids", Name: "Donation Userid Reconcile", Description: "Re-links unmatched/stranded donations to live accounts (safety net)", Schedule: "Weekly (Tue 2:20am)", IntervalMinutes: 10080, Category: "Data", Active: true},
	{Command: "stats:generate-daily", Name: "Daily Stats", Description: "Generates per-group daily stats", Schedule: "Daily at 2:30am", IntervalMinutes: 1440, Category: "Data", Active: true},
	{Command: "volunteering:maintain", Name: "Volunteering Maintenance", Description: "Maintains volunteering opportunities (expiry/renewal upkeep)", Schedule: "Daily at 10pm", IntervalMinutes: 1440, Category: "Data", Active: true},
	{Command: "integrations:sync-reachvolunteering", Name: "Reach Volunteering Sync", Description: "Imports Reach volunteering opportunities", Schedule: "Daily at 9pm", IntervalMinutes: 1440, Category: "Data", Active: true},
	{Command: "eee:sync-mv-labels", Name: "EEE MV Label Sync", Description: "Syncs microvolunteering item-type labels for the EEE classifier", Schedule: "Every 10 minutes", IntervalMinutes: 10, Category: "AI & Analytics", Active: true},
	{Command: "groups:remind-closed", Name: "Closed-Group Reminder", Description: "Reminds owners of groups closed to new members", Schedule: "Weekly (Mon 9am)", IntervalMinutes: 10080, Category: "Groups & Chats", Active: true},
	{Command: "locations:remap-postcodes", Name: "Postcode Remap", Description: "Remaps messages/users to their nearest current postcode", Schedule: "Daily at 1am", IntervalMinutes: 1440, Category: "Locations", Active: true},
	{Command: "paf:import-run", Name: "PAF Address Import", Description: "Downloads and applies a Royal Mail address data release requested from the PAF update on SysAdmin Housekeeping; does nothing until one is requested", Schedule: "Every minute", IntervalMinutes: 1, Category: "Locations", Active: true},
	{Command: "paf:check-latest", Name: "PAF Latest Release", Description: "Records which Royal Mail address data release is on the AFD site, for the PAF update on SysAdmin Housekeeping to show", Schedule: "Hourly", IntervalMinutes: 60, Category: "Locations", Active: true},

	// System / monitoring / infra
	{Command: "deploy:record-commit", Name: "Record Deployed Commit", Description: "Records the live Laravel commit so /api/version reports the running build", Schedule: "Every 15 minutes", IntervalMinutes: 15, Category: "System", Active: true},
	{Command: "logs:rotate", Name: "Log Rotation", Description: "Rotates application log files", Schedule: "Daily at 12:30am", IntervalMinutes: 1440, Category: "System", Active: true},
	{Command: "monitor:scheduled-outcomes", Name: "Scheduled-Outcome Monitor", Description: "Outcome-based monitor: asserts each scheduled job's side effects happened within its freshness window", Schedule: "Every 10 minutes", IntervalMinutes: 10, Category: "Monitoring", Active: true},
	{Command: "servers:sample", Name: "Server Readings", Description: "Records load, processor time, memory and disk for each monitored host, for the weekly sizing report", Schedule: "Every 15 minutes", IntervalMinutes: 15, Category: "Monitoring", Active: true},
	{Command: "servers:rightsize-report", Name: "Server Sizing Report", Description: "Mails the weekly report on whether each rented server is the right size and which disks are filling", Schedule: "Weekly (Mon 7:50am)", IntervalMinutes: 10080, Category: "Monitoring", Active: true},
	{Command: "monitor:deprecated-endpoints", Name: "Deprecated Endpoint Monitor", Description: "Reports usage of deprecated API endpoints", Schedule: "Daily at 6:20am", IntervalMinutes: 1440, Category: "Monitoring", Active: true},
	{Command: "spatial:update-data", Name: "Spatial Data Update", Description: "Downloads the OSM extracts for the UK, Ireland and the Crown Dependencies, checks every region has roads, and rebuilds the deprivation quintiles", Schedule: "Weekly (Wed 3am UTC)", IntervalMinutes: 10080, Category: "Data", Active: true},
	{Command: "spam:refresh-mobile-cidrs", Name: "Mobile CIDR Refresh", Description: "Refreshes UK mobile-carrier IP ranges into the spam IP whitelist", Schedule: "Monthly", IntervalMinutes: 43200, Category: "Spam / Abuse", Active: true},

	// Rippling — only scheduled while the feature is switched on; Active:false so
	// they can't false-alarm while the engine is dark. Flip to true at launch.
	{Command: "ripple:expand", Name: "Rippling Expand", Description: "Maintains rippling-out reach for active posts (gated by ripple.enabled / within_groups)", Schedule: "Every minute (when rippling on)", IntervalMinutes: 1, Category: "Rippling", Active: false},
	{Command: "ripple:release-replies", Name: "Rippling Release Replies", Description: "Releases/expires held external replies as posts ripple out", Schedule: "Every minute (when rippling on)", IntervalMinutes: 1, Category: "Rippling", Active: false},
	{Command: "ripple:proximity-notes", Name: "Rippling Proximity Notes", Description: "Computes \"quicker to get to\" mod notes for rippled-in posts (gated by ripple.proximity_notes)", Schedule: "Every 5 minutes (when on)", IntervalMinutes: 5, Category: "Rippling", Active: false},

	// Host maintenance - not Laravel: systemd timers on the Docker host run
	// scripts/maintenance/freegle-maint, which records each run here through
	// `artisan cron:record`. A dry run is recorded too, with "Dry run:" first in
	// its output. Runbook: docs/ops/runbooks/automated-host-maintenance.md.
	{Command: "freegle-maint lb", Name: "OS Patching: Load Balancer", Description: "Patches and, when needed, reboots the load balancer (ha)", Schedule: "Weekly (Mon 4am UK time)", IntervalMinutes: 10080, Category: "Host Maintenance", Active: true},
	{Command: "freegle-maint db", Name: "OS Patching: Data Nodes", Description: "Patches and reboots one Galera data node, db2 and db3 in alternate weeks, draining it first", Schedule: "Weekly (Tue 4:40am UTC)", IntervalMinutes: 10080, Category: "Host Maintenance", Active: true},
	{Command: "freegle-maint mail", Name: "OS Patching: Mail Relay", Description: "Patches and, when needed, reboots the mail relay (bulk2)", Schedule: "Weekly (Wed 2:15am UTC)", IntervalMinutes: 10080, Category: "Host Maintenance", Active: true},
	{Command: "freegle-maint docker", Name: "OS Patching: Docker Host", Description: "Patches and, when needed, reboots this Docker host; the run is recorded after the reboot", Schedule: "Weekly (Wed 11:35pm UTC)", IntervalMinutes: 10080, Category: "Host Maintenance", Active: true},
	{Command: "freegle-maint arbitrator", Name: "OS Patching: Arbitrator", Description: "Patches and, when needed, reboots the Galera arbitrator (db1), stopping garbd first", Schedule: "Weekly (Fri 4:40am UTC)", IntervalMinutes: 10080, Category: "Host Maintenance", Active: true},
	{Command: "freegle-maint reach", Name: "Road Map Refresh", Description: "Carries the week's new road map into every routing server: builds the road network and regions, stages every post's notes, switches one server at a time", Schedule: "Weekly (Thu 1am UTC)", IntervalMinutes: 10080, Category: "Host Maintenance", Active: true},
	{Command: "freegle-maint rollout", Name: "OS Patching: Turn On Every Host", Description: "Which hosts are live and which still dry runs; overdue when no host has been made live for 14 days", Schedule: "When the live hosts change", IntervalMinutes: 20160, Category: "Host Maintenance", Active: true},

	// Patch freshness - written by the batch host monitor (HostPatchTracker), not
	// by freegle-maint, so it covers every host whether its maintenance is live or
	// a dry run. A failure means something has been pending too long; overdue
	// means the monitor has stopped probing the host.
	{Command: "host-patch db1", Name: "Patch Freshness: db1", Description: "How long security updates or a reboot have been pending on db1. Red when longer than its maintenance interval plus grace", Schedule: "Probed every 10 minutes", IntervalMinutes: 60, Category: "Host Maintenance", Active: true},
	{Command: "host-patch db2", Name: "Patch Freshness: db2", Description: "How long security updates or a reboot have been pending on db2. Red when longer than its maintenance interval plus grace", Schedule: "Probed every 10 minutes", IntervalMinutes: 60, Category: "Host Maintenance", Active: true},
	{Command: "host-patch db3", Name: "Patch Freshness: db3", Description: "How long security updates or a reboot have been pending on db3. Red when longer than its maintenance interval plus grace", Schedule: "Probed every 10 minutes", IntervalMinutes: 60, Category: "Host Maintenance", Active: true},
	{Command: "host-patch bulk2", Name: "Patch Freshness: bulk2", Description: "How long security updates or a reboot have been pending on bulk2. Red when longer than its maintenance interval plus grace", Schedule: "Probed every 10 minutes", IntervalMinutes: 60, Category: "Host Maintenance", Active: true},
	{Command: "host-patch ha", Name: "Patch Freshness: ha", Description: "How long security updates or a reboot have been pending on ha. Red when longer than its maintenance interval plus grace", Schedule: "Probed every 10 minutes", IntervalMinutes: 60, Category: "Host Maintenance", Active: true},
	{Command: "host-patch docker", Name: "Patch Freshness: Docker Host", Description: "How long security updates or a reboot have been pending on the Docker host. Red when longer than its maintenance interval plus grace", Schedule: "Probed every 10 minutes", IntervalMinutes: 60, Category: "Host Maintenance", Active: true},
}

// ActiveCronJobCount returns the number of active cron jobs in the static registry.
func ActiveCronJobCount() int {
	count := 0
	for _, j := range cronJobs {
		if j.Active {
			count++
		}
	}
	return count
}

// cronJobGraceMinutes is how long past its next nominal run a job may be before it
// counts as overdue: a whole cycle capped at an hour, and at least two minutes of
// scheduler jitter. The scheduler stamps last_run_at when a job starts, so
// comparing against one bare interval would mark every per-minute job overdue
// within a minute. The SysAdmin Cron Jobs tab applies the same rule
// (modtools/composables/useCronJobDue.js).
func cronJobGraceMinutes(intervalMinutes int) int {
	grace := intervalMinutes
	if grace > 60 {
		grace = 60
	}
	if grace < 2 {
		grace = 2
	}
	return grace
}

// cronJobOverdue reports whether a job last started at lastRun has missed its
// next run by more than the grace period. A job that has never run is not
// overdue here; CronJobNeedsAttention counts it separately.
func cronJobOverdue(lastRun *time.Time, intervalMinutes int, now time.Time) bool {
	if lastRun == nil || intervalMinutes <= 0 {
		return false
	}
	deadline := lastRun.Add(time.Duration(intervalMinutes+cronJobGraceMinutes(intervalMinutes)) * time.Minute)
	return now.After(deadline)
}

// CronJobNeedsAttention reports whether a registry entry should show on the
// SysAdmin badge: its last run failed, it has never run, or it is overdue.
// Inactive entries never do.
func CronJobNeedsAttention(job CronJob, s *cronJobStatus, now time.Time) bool {
	if !job.Active {
		return false
	}
	if s == nil || s.LastRunAt == nil {
		return true
	}
	if s.LastExitCode != nil && *s.LastExitCode != 0 {
		return true
	}
	return cronJobOverdue(s.LastRunAt, job.IntervalMinutes, now)
}

// countCronJobsNeedingAttention walks the registry once and counts the entries
// that need attention, so the badge counts what the Cron Jobs tab shows.
func countCronJobsNeedingAttention(statuses []cronJobStatus, now time.Time) int64 {
	var n int64
	for _, job := range cronJobs {
		if CronJobNeedsAttention(job, pickCronJobStatus(job.Command, statuses), now) {
			n++
		}
	}
	return n
}

// CountCronJobsNeedingAttention is the SysAdmin Cron Jobs badge: registry
// entries whose last run failed, that have never run, or that are overdue.
func CountCronJobsNeedingAttention() int64 {
	var statuses []cronJobStatus
	if err := database.DBConn.Table("cron_job_status").Scan(&statuses).Error; err != nil {
		log.Printf("[Housekeeper] CountCronJobsNeedingAttention cron_job_status query error: %v", err)
		return 0
	}
	return countCronJobsNeedingAttention(statuses, time.Now())
}

// ListCronJobs returns the static list of Laravel scheduled commands enriched
// with last-run data from the cron_job_status table.
//
// Requires support or admin authentication.
func ListCronJobs(c *fiber.Ctx) error {
	myid := auth.WhoAmI(c)

	if myid == 0 {
		return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "Not logged in"})
	}

	if !auth.IsAdminOrSupport(myid) {
		return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"error": "Support or admin required"})
	}

	db := database.DBConn

	var statuses []cronJobStatus
	statusResult := db.Table("cron_job_status").Scan(&statuses)

	if statusResult.Error != nil {
		log.Printf("[Housekeeper] ListCronJobs cron_job_status query error: %v", statusResult.Error)
	}

	// Build result by merging static metadata with DB status.
	result := make([]CronJob, len(cronJobs))
	for i, job := range cronJobs {
		result[i] = job
		if s := pickCronJobStatus(job.Command, statuses); s != nil {
			result[i].LastRunAt = s.LastRunAt
			result[i].LastFinishedAt = s.LastFinishedAt
			result[i].LastExitCode = s.LastExitCode
			result[i].LastOutput = s.LastOutput
		}
	}

	return c.JSON(result)
}

// pickCronJobStatus chooses the status row for a registry entry: the row whose
// stored command is the registry command exactly, or the registry command
// followed by arguments (the scheduler records "mail:chat:user2user
// --max-iterations=60 --spool"). Several rows can match one entry - the digest
// has twenty sharded invocations, and a schedule change leaves the old
// argument-less row behind - so the most recently started one wins. The
// previous exact-first, then first-prefix-hit-in-map-order rule let a row
// last written months ago stand for a job that runs every minute, and made
// the answer differ from one request to the next.
func pickCronJobStatus(command string, statuses []cronJobStatus) *cronJobStatus {
	var best *cronJobStatus
	for i := range statuses {
		s := &statuses[i]
		if s.Command != command &&
			!strings.HasPrefix(s.Command, command+" ") &&
			!strings.HasPrefix(s.Command, command+"\t") {
			continue
		}
		if best == nil || startedAfter(s.LastRunAt, best.LastRunAt) {
			best = s
		}
	}
	return best
}

// startedAfter reports whether a is a later start than b; a row that never
// started never beats one that did.
func startedAfter(a, b *time.Time) bool {
	if a == nil {
		return false
	}
	if b == nil {
		return true
	}
	return a.After(*b)
}
