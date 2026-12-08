-- Production idempotent SQL: cron_job_registry, what the SysAdmin Cron Jobs tab lists, rebuilt by
-- cron:publish-tab. A new, empty table; nothing alters an existing table. Run it before the deploy.
CREATE TABLE IF NOT EXISTS cron_job_registry (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  command VARCHAR(191) NOT NULL,
  name VARCHAR(191) NOT NULL,
  description TEXT NOT NULL,
  schedule VARCHAR(191) NOT NULL,
  interval_minutes INT UNSIGNED NOT NULL,
  category VARCHAR(64) NOT NULL,
  active TINYINT(1) NOT NULL DEFAULT 1,
  position INT UNSIGNED NOT NULL DEFAULT 0,
  updated_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  PRIMARY KEY (id),
  UNIQUE KEY cron_job_registry_command_unique (command)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
