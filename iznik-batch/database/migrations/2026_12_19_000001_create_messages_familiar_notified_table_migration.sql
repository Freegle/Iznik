-- Production idempotent SQL for 2026_12_19_000001_create_messages_familiar_notified_table.php: which post the
-- familiar-posts mail has told which member about. A new table, then a copy of the last week of the experiment
-- familiar-poster's notify-arm exposures so the once-a-day and two-days-a-week limits carry on. Nothing alters an
-- existing table. Run it before the batch deploy; both statements are safe to run twice.
SET SESSION lock_wait_timeout = 5;

CREATE TABLE IF NOT EXISTS messages_familiar_notified (
  id BIGINT UNSIGNED NOT NULL AUTO_INCREMENT,
  msgid BIGINT UNSIGNED NOT NULL,
  userid BIGINT UNSIGNED NOT NULL,
  mailed_at TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP,
  PRIMARY KEY (id),
  UNIQUE KEY messages_familiar_notified_msgid_userid_unique (msgid, userid),
  KEY messages_familiar_notified_userid_mailed_at_index (userid, mailed_at),
  CONSTRAINT messages_familiar_notified_msgid_foreign FOREIGN KEY (msgid) REFERENCES messages (id) ON DELETE CASCADE,
  CONSTRAINT messages_familiar_notified_userid_foreign FOREIGN KEY (userid) REFERENCES users (id) ON DELETE CASCADE
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;

INSERT IGNORE INTO messages_familiar_notified (msgid, userid, mailed_at)
SELECT e.subject_id, e.userid, e.exposed_at
FROM ux_experiment_exposures e
JOIN messages m ON m.id = e.subject_id
JOIN users u ON u.id = e.userid
WHERE e.experiment = 'familiar-poster' AND e.arm = 'notify' AND e.subject_type = 'post'
  AND e.exposed_at >= NOW() - INTERVAL 7 DAY;
