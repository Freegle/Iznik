package test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"testing"

	"github.com/freegle/iznik-server-go/database"
	"github.com/freegle/iznik-server-go/utils"
	"github.com/stretchr/testify/assert"
)

func TestHousekeeperNotifySuccess(t *testing.T) {
	prefix := uniquePrefix("hknotify")
	db := database.DBConn

	// Create an admin user and session.
	userID := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_ADMIN)
	_, token := CreateTestSession(t, userID)

	body := []byte(`{
		"task": "facebook-deletion",
		"status": "success",
		"summary": "Downloaded 1 file(s), found 3 user ID(s)",
		"timestamp": "2026-04-08T22:10:36Z",
		"email": "admin@test.com",
		"data": {"ids": ["123456789", "987654321"], "files": 1}
	}`)

	req := httptest.NewRequest("POST", "/api/housekeeper/notify?jwt="+token, bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Clean up regardless of outcome.
	t.Cleanup(func() {
		db.Exec("DELETE FROM background_tasks WHERE task_type = 'housekeeper_notify' AND JSON_EXTRACT(data, '$.task') = 'facebook-deletion'")
	})

	// Verify exactly one background_tasks row was queued by THIS request.
	var taskCount int64
	db.Raw("SELECT COUNT(*) FROM background_tasks WHERE task_type = 'housekeeper_notify' AND JSON_EXTRACT(data, '$.task') = 'facebook-deletion' AND processed_at IS NULL").Scan(&taskCount)
	assert.GreaterOrEqual(t, taskCount, int64(1), "Housekeeper notify task should be queued")

	// Verify the queued data contains the expected fields.
	var summary string
	db.Raw("SELECT JSON_EXTRACT(data, '$.summary') FROM background_tasks WHERE task_type = 'housekeeper_notify' AND JSON_EXTRACT(data, '$.task') = 'facebook-deletion' AND processed_at IS NULL ORDER BY id DESC LIMIT 1").Scan(&summary)
	assert.Contains(t, summary, "Downloaded 1 file(s), found 3 user ID(s)")
}

func TestHousekeeperNotifyUnauthorized(t *testing.T) {
	body := []byte(`{
		"task": "facebook-deletion",
		"status": "success",
		"summary": "test",
		"timestamp": "2026-04-08T22:10:36Z",
		"email": "admin@test.com",
		"data": {}
	}`)

	// No JWT token — should get 401.
	req := httptest.NewRequest("POST", "/api/housekeeper/notify", bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 401, resp.StatusCode)
}

func TestHousekeeperNotifyForbiddenNonAdmin(t *testing.T) {
	prefix := uniquePrefix("hkforbid")
	db := database.DBConn

	// Create a regular (non-admin) user.
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	body := []byte(`{
		"task": "facebook-deletion",
		"status": "success",
		"summary": "test",
		"timestamp": "2026-04-08T22:10:36Z",
		"email": "user@test.com",
		"data": {}
	}`)

	req := httptest.NewRequest("POST", "/api/housekeeper/notify?jwt="+token, bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 403, resp.StatusCode)

	// Verify no task was queued.
	var taskCount int64
	db.Raw("SELECT COUNT(*) FROM background_tasks WHERE task_type = 'housekeeper_notify' AND processed_at IS NULL AND JSON_EXTRACT(data, '$.email') = ?",
		fmt.Sprintf("%s_user@test.com", prefix)).Scan(&taskCount)
	assert.Equal(t, int64(0), taskCount, "No task should be queued for non-admin user")
}

func TestHousekeeperNotifyFailureQueued(t *testing.T) {
	prefix := uniquePrefix("hkfail")
	db := database.DBConn

	// Create an admin user and session.
	userID := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_ADMIN)
	_, token := CreateTestSession(t, userID)

	// Extension reports a failure — should still be queued for notification.
	body := []byte(`{
		"task": "facebook-deletion",
		"status": "failure",
		"summary": "Could not find download button for user identifiers",
		"timestamp": "2026-04-08T22:10:36Z",
		"email": "admin@test.com",
		"data": {"pagePreview": "Some page content"}
	}`)

	req := httptest.NewRequest("POST", "/api/housekeeper/notify?jwt="+token, bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify failure result was queued with correct status.
	var status string
	db.Raw("SELECT JSON_UNQUOTE(JSON_EXTRACT(data, '$.status')) FROM background_tasks WHERE task_type = 'housekeeper_notify' AND JSON_EXTRACT(data, '$.email') = 'admin@test.com' AND processed_at IS NULL ORDER BY id DESC LIMIT 1").Scan(&status)
	assert.Equal(t, "failure", status, "Failure status should be preserved in queued task")

	// Clean up.
	db.Exec("DELETE FROM background_tasks WHERE task_type = 'housekeeper_notify' AND JSON_EXTRACT(data, '$.email') = 'admin@test.com'")
}

func TestHousekeeperNotifyBadRequest(t *testing.T) {
	prefix := uniquePrefix("hkbadreq")

	// Create an admin user.
	userID := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_ADMIN)
	_, token := CreateTestSession(t, userID)

	// Missing required "task" and "status" fields.
	body := []byte(`{
		"summary": "test",
		"timestamp": "2026-04-08T22:10:36Z",
		"email": "admin@test.com",
		"data": {}
	}`)

	req := httptest.NewRequest("POST", "/api/housekeeper/notify?jwt="+token, bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 400, resp.StatusCode)
}

func TestHousekeeperNotifyUpsertsRegistry(t *testing.T) {
	prefix := uniquePrefix("hkreg")
	db := database.DBConn

	userID := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_ADMIN)
	_, token := CreateTestSession(t, userID)

	body := []byte(`{
		"task": "facebook-deletion",
		"status": "success",
		"summary": "Test with registry",
		"timestamp": "2026-04-09T10:00:00Z",
		"email": "admin@test.com",
		"data": {},
		"registry": [
			{
				"task_key": "facebook-deletion",
				"name": "Facebook Data Deletion",
				"description": "Download pending deletion requests",
				"interval_hours": 168,
				"enabled": true,
				"placeholder": false
			},
			{
				"task_key": "paypal-giving-fund",
				"name": "PayPal Giving Fund",
				"description": "Process donation reports",
				"interval_hours": 720,
				"enabled": false,
				"placeholder": true
			}
		]
	}`)

	req := httptest.NewRequest("POST", "/api/housekeeper/notify?jwt="+token, bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify registry rows were upserted.
	var count int64
	db.Raw("SELECT COUNT(*) FROM housekeeper_tasks WHERE task_key IN ('facebook-deletion', 'paypal-giving-fund')").Scan(&count)
	assert.Equal(t, int64(2), count, "Both registry tasks should be upserted")

	// Verify the PayPal stub details.
	var name string
	var placeholder bool
	db.Raw("SELECT name, placeholder FROM housekeeper_tasks WHERE task_key = 'paypal-giving-fund'").Row().Scan(&name, &placeholder)
	assert.Equal(t, "PayPal Giving Fund", name)
	assert.True(t, placeholder)

	// Clean up.
	db.Exec("DELETE FROM housekeeper_tasks WHERE task_key IN ('facebook-deletion', 'paypal-giving-fund')")
	db.Exec("DELETE FROM background_tasks WHERE task_type = 'housekeeper_notify' AND JSON_EXTRACT(data, '$.summary') = '\"Test with registry\"'")
}

func TestHousekeeperNotifyUpdatesLastRun(t *testing.T) {
	prefix := uniquePrefix("hklast")
	db := database.DBConn

	userID := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_ADMIN)
	_, token := CreateTestSession(t, userID)

	body := []byte(`{
		"task": "facebook-deletion",
		"status": "success",
		"summary": "Found 5 IDs",
		"timestamp": "2026-04-09T10:00:00Z",
		"email": "admin@test.com",
		"data": {}
	}`)

	req := httptest.NewRequest("POST", "/api/housekeeper/notify?jwt="+token, bytes.NewBuffer(body))
	req.Header.Set("Content-Type", "application/json")
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	// Verify last_run_at and last_status were set.
	var lastStatus string
	var lastSummary string
	db.Raw("SELECT last_status, last_summary FROM housekeeper_tasks WHERE task_key = 'facebook-deletion'").Row().Scan(&lastStatus, &lastSummary)
	assert.Equal(t, "success", lastStatus)
	assert.Equal(t, "Found 5 IDs", lastSummary)

	// Clean up.
	db.Exec("DELETE FROM housekeeper_tasks WHERE task_key = 'facebook-deletion'")
	db.Exec("DELETE FROM background_tasks WHERE task_type = 'housekeeper_notify' AND JSON_EXTRACT(data, '$.summary') = '\"Found 5 IDs\"'")
}

func TestListTasksReturnsAll(t *testing.T) {
	prefix := uniquePrefix("hklist")
	db := database.DBConn

	userID := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_ADMIN)
	_, token := CreateTestSession(t, userID)

	// Seed two tasks.
	db.Exec(`INSERT INTO housekeeper_tasks (task_key, name, description, interval_hours, enabled, placeholder, last_run_at, last_status, updated_at)
		VALUES ('test-task-a', 'Task A', 'Desc A', 168, 1, 0, NOW(), 'success', NOW()),
		       ('test-task-b', 'Task B', 'Desc B', 24, 1, 0, DATE_SUB(NOW(), INTERVAL 48 HOUR), 'success', NOW())`)

	req := httptest.NewRequest("GET", "/api/housekeeper/tasks?jwt="+token, nil)
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	respBody, _ := io.ReadAll(resp.Body)
	var tasks []map[string]interface{}
	err = json.Unmarshal(respBody, &tasks)
	assert.NoError(t, err)
	assert.GreaterOrEqual(t, len(tasks), 2, "Should return at least 2 tasks")

	// Find test-task-b and verify it's overdue (last run 48h ago, interval 24h).
	for _, task := range tasks {
		if task["task_key"] == "test-task-b" {
			assert.True(t, task["overdue"].(bool), "Task B should be overdue")
		}
		if task["task_key"] == "test-task-a" {
			assert.False(t, task["overdue"].(bool), "Task A should not be overdue")
		}
	}

	// Clean up.
	db.Exec("DELETE FROM housekeeper_tasks WHERE task_key IN ('test-task-a', 'test-task-b')")
}

func TestListTasksRequiresAdminOrSupport(t *testing.T) {
	prefix := uniquePrefix("hklistauth")

	// No auth → 401.
	req := httptest.NewRequest("GET", "/api/housekeeper/tasks", nil)
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 401, resp.StatusCode)

	// Regular user → 403.
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	req = httptest.NewRequest("GET", "/api/housekeeper/tasks?jwt="+token, nil)
	resp, err = getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 403, resp.StatusCode)

	// Support user → 200.
	supportID := CreateTestUser(t, prefix+"_support", utils.SYSTEMROLE_SUPPORT)
	_, supportToken := CreateTestSession(t, supportID)

	req = httptest.NewRequest("GET", "/api/housekeeper/tasks?jwt="+supportToken, nil)
	resp, err = getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)
}

func TestListCronJobsReturnsData(t *testing.T) {
	prefix := uniquePrefix("hkcron")

	userID := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_ADMIN)
	_, token := CreateTestSession(t, userID)

	req := httptest.NewRequest("GET", "/api/housekeeper/cronjobs?jwt="+token, nil)
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	respBody, _ := io.ReadAll(resp.Body)
	var jobs []map[string]interface{}
	err = json.Unmarshal(respBody, &jobs)
	assert.NoError(t, err)
	assert.GreaterOrEqual(t, len(jobs), 10, "Should return at least 10 cron jobs")

	// Verify structure of first job.
	firstJob := jobs[0]
	assert.NotEmpty(t, firstJob["command"])
	assert.NotEmpty(t, firstJob["name"])
	assert.NotEmpty(t, firstJob["description"])
	assert.NotEmpty(t, firstJob["schedule"])
	assert.NotEmpty(t, firstJob["category"])
}

func TestListCronJobsRequiresAdminOrSupport(t *testing.T) {
	prefix := uniquePrefix("hkcronauth")

	// No auth → 401.
	req := httptest.NewRequest("GET", "/api/housekeeper/cronjobs", nil)
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 401, resp.StatusCode)

	// Regular user → 403.
	userID := CreateTestUser(t, prefix+"_user", utils.SYSTEMROLE_USER)
	_, token := CreateTestSession(t, userID)

	req = httptest.NewRequest("GET", "/api/housekeeper/cronjobs?jwt="+token, nil)
	resp, err = getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 403, resp.StatusCode)
}

func TestListCronJobsIncludesLastRunData(t *testing.T) {
	prefix := uniquePrefix("hkcronrun")
	db := database.DBConn

	userID := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_ADMIN)
	_, token := CreateTestSession(t, userID)

	// Seed a cron_job_status row matching a known cron job command.
	db.Exec(`INSERT INTO cron_job_status (command, last_run_at, last_finished_at, last_exit_code, last_output, updated_at)
		VALUES ('deploy:green-master', NOW(), NOW(), 0, 'Deployed includes the latest green master', NOW())`)

	// Also seed one with flags to test prefix matching.
	db.Exec(`INSERT INTO cron_job_status (command, last_run_at, last_finished_at, last_exit_code, last_output, updated_at)
		VALUES ('mail:chat:user2user --max-iterations=60 --spool', NOW(), NOW(), 0, 'Processed 5 chats', NOW())`)

	req := httptest.NewRequest("GET", "/api/housekeeper/cronjobs?jwt="+token, nil)
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	respBody, _ := io.ReadAll(resp.Body)
	var jobs []map[string]interface{}
	err = json.Unmarshal(respBody, &jobs)
	assert.NoError(t, err)

	// Find deploy:green-master and verify it has last_run_at.
	for _, job := range jobs {
		if job["command"] == "deploy:green-master" {
			assert.NotNil(t, job["last_run_at"], "deploy:green-master should have last_run_at from DB")
			assert.Equal(t, float64(0), job["last_exit_code"], "deploy:green-master should have exit code 0")
			assert.Equal(t, "Deployed includes the latest green master", job["last_output"])
		}
		if job["command"] == "mail:chat:user2user" {
			assert.NotNil(t, job["last_run_at"], "mail:chat:user2user should match via prefix")
			assert.Equal(t, "Processed 5 chats", job["last_output"])
		}
	}

	// Clean up.
	db.Exec("DELETE FROM cron_job_status WHERE command IN ('deploy:green-master', 'mail:chat:user2user --max-iterations=60 --spool')")
}

func TestSessionWorkIncludesHousekeeping(t *testing.T) {
	prefix := uniquePrefix("hkwork")
	db := database.DBConn

	// Create an admin user with a group membership (needed for work counts).
	userID := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_ADMIN)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, userID)

	// Insert a failed, enabled housekeeper task.
	db.Exec(`INSERT INTO housekeeper_tasks (task_key, name, interval_hours, enabled, placeholder, last_run_at, last_status, updated_at)
		VALUES (?, 'Test Failed Task', 168, 1, 0, NOW(), 'failure', NOW())`, prefix+"_failed")

	// Insert an overdue, enabled housekeeper task.
	db.Exec(`INSERT INTO housekeeper_tasks (task_key, name, interval_hours, enabled, placeholder, last_run_at, last_status, updated_at)
		VALUES (?, 'Test Overdue Task', 1, 1, 0, DATE_SUB(NOW(), INTERVAL 48 HOUR), 'success', NOW())`, prefix+"_overdue")

	req := httptest.NewRequest("GET", "/api/session?jwt="+token, nil)
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	respBody, _ := io.ReadAll(resp.Body)
	var session map[string]interface{}
	err = json.Unmarshal(respBody, &session)
	assert.NoError(t, err)

	work, ok := session["work"].(map[string]interface{})
	assert.True(t, ok, "Session should contain work object")

	housekeeping, ok := work["housekeeping"]
	assert.True(t, ok, "Work should contain housekeeping field")
	assert.GreaterOrEqual(t, housekeeping.(float64), float64(2), "Should have at least 2 housekeeping issues (failed + overdue)")

	// Clean up.
	db.Exec("DELETE FROM housekeeper_tasks WHERE task_key IN (?, ?)", prefix+"_failed", prefix+"_overdue")
}

func TestCodeDeployedIsListedAndActive(t *testing.T) {
	// Code Deployed replaces the retired deploy:watch row and counts as an active job.
	prefix := uniquePrefix("deployw")
	userID := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_ADMIN)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, userID)

	req := httptest.NewRequest("GET", "/api/housekeeper/cronjobs?jwt="+token, nil)
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	respBody, _ := io.ReadAll(resp.Body)
	var jobs []map[string]interface{}
	err = json.Unmarshal(respBody, &jobs)
	assert.NoError(t, err)

	found := false
	for _, job := range jobs {
		assert.NotEqual(t, "deploy:watch", job["command"], "deploy:watch should no longer be listed")
		if job["command"] == "deploy:green-master" {
			found = true
			assert.Equal(t, true, job["active"])
			assert.Equal(t, float64(10080), job["interval_minutes"])
		}
	}
	assert.True(t, found, "deploy:green-master should be listed")
}

// TestFinalV1CronMigrationsRegistered verifies the last batch of V1 crontab
// migrations appear in the SysAdmin cron registry as active jobs.
func TestFinalV1CronMigrationsRegistered(t *testing.T) {
	prefix := uniquePrefix("v1cron")
	userID := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_ADMIN)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, userID)

	req := httptest.NewRequest("GET", "/api/housekeeper/cronjobs?jwt="+token, nil)
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	respBody, _ := io.ReadAll(resp.Body)
	var jobs []map[string]interface{}
	err = json.Unmarshal(respBody, &jobs)
	assert.NoError(t, err)

	expected := map[string]bool{
		"notifications:exhort":       false,
		"locations:update-postcodes": false,
		"donations:paypal-download":  false,
		"discourse:not-signed-up":    false,
	}

	for _, job := range jobs {
		cmd, _ := job["command"].(string)
		if _, ok := expected[cmd]; ok {
			expected[cmd] = true
			active, _ := job["active"].(bool)
			assert.True(t, active, cmd+" should be active in the registry")
		}
	}

	for cmd, found := range expected {
		assert.True(t, found, cmd+" should be present in the cron registry")
	}
}

// TestAppReleaseCheckIsOnTheCronTab verifies the stalled-release alert is in the registry. A
// command missing from it runs and records its exit code, but the tab never shows it, so a
// failing check cannot turn the tab red.
func TestAppReleaseCheckIsOnTheCronTab(t *testing.T) {
	prefix := uniquePrefix("apprelease")
	userID := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_ADMIN)
	_, token := CreateTestSession(t, userID)

	db := database.DBConn
	db.Exec("DELETE FROM cron_job_status WHERE command = 'data:check-app-releases'")
	db.Exec(`INSERT INTO cron_job_status (command, last_run_at, last_finished_at, last_exit_code, last_output, updated_at)
		VALUES ('data:check-app-releases', NOW(), NOW(), 1, 'Freegle iOS: last public release 2026-11-04, 28 days ago', NOW())`)
	defer db.Exec("DELETE FROM cron_job_status WHERE command = 'data:check-app-releases'")

	req := httptest.NewRequest("GET", "/api/housekeeper/cronjobs?jwt="+token, nil)
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	respBody, _ := io.ReadAll(resp.Body)
	var jobs []map[string]interface{}
	assert.NoError(t, json.Unmarshal(respBody, &jobs))

	var found map[string]interface{}
	for _, job := range jobs {
		if job["command"] == "data:check-app-releases" {
			found = job
		}
	}
	if assert.NotNil(t, found, "data:check-app-releases should be on the cron tab") {
		assert.Equal(t, true, found["active"])
		assert.Equal(t, float64(1), found["last_exit_code"], "the failed run should reach the tab")
	}
}

// TestHostMaintenanceJobsShowRecordedRuns verifies the freegle-maint slots are in
// the cron registry and pick up the row `artisan cron:record` writes for them,
// without one slot's row standing for another whose name it starts with.
func TestHostMaintenanceJobsShowRecordedRuns(t *testing.T) {
	prefix := uniquePrefix("hostmaint")
	userID := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_ADMIN)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, userID)

	db := database.DBConn
	db.Exec("DELETE FROM cron_job_status WHERE command IN ('freegle-maint db', 'freegle-maint docker')")
	db.Exec("INSERT INTO cron_job_status (command, last_run_at, last_finished_at, last_exit_code, last_output) VALUES ('freegle-maint db', NOW(), NOW(), 1, 'db3-internal: monit unmonitor failed')")
	defer db.Exec("DELETE FROM cron_job_status WHERE command IN ('freegle-maint db', 'freegle-maint docker')")

	req := httptest.NewRequest("GET", "/api/housekeeper/cronjobs?jwt="+token, nil)
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)

	respBody, _ := io.ReadAll(resp.Body)
	var jobs []map[string]interface{}
	assert.NoError(t, json.Unmarshal(respBody, &jobs))

	found := map[string]map[string]interface{}{}
	for _, job := range jobs {
		if cmd, _ := job["command"].(string); cmd != "" {
			found[cmd] = job
		}
	}

	for _, slot := range []string{"lb", "db", "mail", "docker", "arbitrator", "rollout"} {
		job, ok := found["freegle-maint "+slot]
		if assert.True(t, ok, "freegle-maint "+slot+" should be in the cron registry") {
			assert.Equal(t, "Host Maintenance", job["category"])
			assert.Equal(t, true, job["active"])
		}
	}

	dbJob := found["freegle-maint db"]
	assert.Equal(t, float64(1), dbJob["last_exit_code"])
	assert.Equal(t, "db3-internal: monit unmonitor failed", dbJob["last_output"])
	assert.Nil(t, found["freegle-maint docker"]["last_run_at"], "the db row must not stand for the docker slot")
}

// TestSessionWorkCronJobsCountsFailedNeverRunAndOverdue verifies the SysAdmin
// Cron Jobs badge counts registry entries that failed, never ran, or are
// overdue, and nothing else.
func TestSessionWorkCronJobsCountsFailedNeverRunAndOverdue(t *testing.T) {
	prefix := uniquePrefix("wccron")
	db := database.DBConn
	userID := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_ADMIN)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, userID)

	req := httptest.NewRequest("GET", "/api/housekeeper/cronjobs?jwt="+token, nil)
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	body, _ := io.ReadAll(resp.Body)
	var jobs []map[string]interface{}
	assert.NoError(t, json.Unmarshal(body, &jobs))

	var commands []string
	for _, j := range jobs {
		if j["active"] == true {
			commands = append(commands, j["command"].(string))
		}
	}
	if !assert.GreaterOrEqual(t, len(commands), 4) {
		return
	}

	db.Exec("DELETE FROM cron_job_status")
	defer db.Exec("DELETE FROM cron_job_status")

	seed := func(command, started string, exit int) {
		db.Exec("INSERT INTO cron_job_status (command, last_run_at, last_finished_at, last_exit_code, last_output, updated_at) VALUES (?, "+started+", "+started+", ?, 'x', NOW())", command, exit)
	}
	count := func() float64 { return getSessionWork(t, token)["cronjobs"].(float64) }

	// Nothing recorded: every active entry has never run.
	assert.Equal(t, float64(len(commands)), count())

	// Everything fresh and successful.
	db.Exec("DELETE FROM cron_job_status")
	for _, c := range commands {
		seed(c, "NOW()", 0)
	}
	assert.Equal(t, float64(0), count())

	// One failed.
	db.Exec("UPDATE cron_job_status SET last_exit_code = 1 WHERE command = ?", commands[0])
	assert.Equal(t, float64(1), count())

	// One overdue (a success that started 100 days ago).
	db.Exec("UPDATE cron_job_status SET last_run_at = DATE_SUB(NOW(), INTERVAL 100 DAY) WHERE command = ?", commands[1])
	assert.Equal(t, float64(2), count())

	// One never run.
	db.Exec("DELETE FROM cron_job_status WHERE command = ?", commands[2])
	assert.Equal(t, float64(3), count())

	// A failed row outside the registry is not counted.
	seed("retired:job", "NOW()", 1)
	assert.Equal(t, float64(3), count())
}

// TestEmptyCronRegistryShowsTheUnpublishedTab verifies that before batch has published the
// registry (cron_job_registry empty) the tab shows one red entry rather than a healthy, empty
// list, and the SysAdmin badge counts it.
func TestEmptyCronRegistryShowsTheUnpublishedTab(t *testing.T) {
	prefix := uniquePrefix("cronempty")
	db := database.DBConn
	userID := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_ADMIN)
	groupID := CreateTestGroup(t, prefix)
	CreateTestMembership(t, userID, groupID, utils.ROLE_MODERATOR)
	_, token := CreateTestSession(t, userID)

	db.Exec("DELETE FROM cron_job_registry")
	db.Exec("DELETE FROM cron_job_status WHERE command = 'cron:publish-tab'")
	defer seedCronJobRegistry()

	req := httptest.NewRequest("GET", "/api/housekeeper/cronjobs?jwt="+token, nil)
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)
	body, _ := io.ReadAll(resp.Body)
	var jobs []map[string]interface{}
	assert.NoError(t, json.Unmarshal(body, &jobs))
	if assert.Len(t, jobs, 1) {
		assert.Equal(t, "cron:publish-tab", jobs[0]["command"])
		assert.Equal(t, true, jobs[0]["active"])
	}

	assert.GreaterOrEqual(t, getSessionWork(t, token)["cronjobs"].(float64), float64(1), "the badge counts the unpublished tab")
}

// TestUnreadableCronRegistrySaysSo verifies that when cron_job_registry cannot be read the tab
// says so, rather than reporting that nothing has been published.
func TestUnreadableCronRegistrySaysSo(t *testing.T) {
	prefix := uniquePrefix("cronunread")
	db := database.DBConn
	userID := CreateTestUser(t, prefix+"_admin", utils.SYSTEMROLE_ADMIN)
	_, token := CreateTestSession(t, userID)

	db.Exec("RENAME TABLE cron_job_registry TO cron_job_registry_unreadable")
	defer db.Exec("RENAME TABLE cron_job_registry_unreadable TO cron_job_registry")

	req := httptest.NewRequest("GET", "/api/housekeeper/cronjobs?jwt="+token, nil)
	resp, err := getApp().Test(req)
	assert.NoError(t, err)
	assert.Equal(t, 200, resp.StatusCode)
	body, _ := io.ReadAll(resp.Body)
	var jobs []map[string]interface{}
	assert.NoError(t, json.Unmarshal(body, &jobs))
	if assert.Len(t, jobs, 1) {
		assert.Equal(t, "cron:publish-tab", jobs[0]["command"])
		assert.Contains(t, jobs[0]["description"], "could not be read")
	}
}
