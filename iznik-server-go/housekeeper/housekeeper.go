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

// loadCronJobs reads what the SysAdmin Cron Jobs tab lists. Batch rebuilds cron_job_registry
// from its schedule (cron:publish-tab, at container start and hourly): every scheduled command
// carries its tab name and category in the OnCronJobsTab trait, and the jobs that are not
// scheduled commands (host maintenance, patch freshness, Code Deployed) are in
// iznik-batch/config/cron_tab.php. So a newly scheduled job shows here without a change to this
// file, and the schedule and overdue interval are the real ones.
//
// An empty or unreadable registry (Go deployed before batch has published, or before the
// table exists) must not look like a healthy tab with nothing on it, so it is replaced by the
// publisher itself. Its row in cron_job_status then shows never run or failed, and the badge
// counts it.
func loadCronJobs(db *gorm.DB) []CronJob {
	var jobs []CronJob
	err := db.Table("cron_job_registry").
		Select("command, name, description, schedule, interval_minutes, category, active").
		Order("position, command").
		Scan(&jobs).Error
	if err != nil {
		log.Printf("[Housekeeper] cron_job_registry query error: %v", err)
	}
	if err != nil {
		unreadable := unpublishedCronTab
		unreadable.Description = "The list of jobs could not be read from the database (cron_job_registry): see the API log. Until it can, nothing else on this tab is checked"
		return []CronJob{unreadable}
	}
	if len(jobs) == 0 {
		return []CronJob{unpublishedCronTab}
	}
	return jobs
}

// unpublishedCronTab stands in for the whole registry when batch has not published it.
var unpublishedCronTab = CronJob{
	Command:         "cron:publish-tab",
	Name:            "Cron Jobs Tab",
	Description:     "No jobs have been published to this tab. Batch publishes them when it starts and hourly: check that the batch container is running, then run php artisan cron:publish-tab in it",
	Schedule:        "Hourly",
	IntervalMinutes: 60,
	Category:        "System",
	Active:          true,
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
func countCronJobsNeedingAttention(jobs []CronJob, statuses []cronJobStatus, now time.Time) int64 {
	var n int64
	for _, job := range jobs {
		if CronJobNeedsAttention(job, pickCronJobStatus(job.Command, statuses), now) {
			n++
		}
	}
	return n
}

// CountCronJobsNeedingAttention is the SysAdmin Cron Jobs badge: registry
// entries whose last run failed, that have never run, or that are overdue.
func CountCronJobsNeedingAttention() int64 {
	jobs := loadCronJobs(database.DBConn)
	var statuses []cronJobStatus
	if err := database.DBConn.Table("cron_job_status").Scan(&statuses).Error; err != nil {
		log.Printf("[Housekeeper] CountCronJobsNeedingAttention cron_job_status query error: %v", err)
		return 0
	}
	return countCronJobsNeedingAttention(jobs, statuses, time.Now())
}

// ListCronJobs returns the registry batch publishes (cron_job_registry) enriched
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

	jobs := loadCronJobs(db)

	var statuses []cronJobStatus
	statusResult := db.Table("cron_job_status").Scan(&statuses)

	if statusResult.Error != nil {
		log.Printf("[Housekeeper] ListCronJobs cron_job_status query error: %v", statusResult.Error)
	}

	// Build result by merging static metadata with DB status.
	result := make([]CronJob, len(jobs))
	for i, job := range jobs {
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
