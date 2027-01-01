-- Idempotent production SQL for 2026_12_31_000002_add_unproven_to_sessions.php
--
-- Adds sessions.unproven, set to 1 on a session made by posting without signing in. Nullable, so every
-- existing session is an ordinary one. ALGORITHM=INSTANT, so metadata-only: no table rebuild and no long
-- lock. lock_wait_timeout makes it fail fast rather than queue behind a long transaction.
-- Run once on production BEFORE deploying the Go API that writes it.
SET SESSION lock_wait_timeout = 5;

SET @col_exists := (
    SELECT COUNT(*) FROM information_schema.columns
    WHERE table_schema = DATABASE() AND table_name = 'sessions' AND column_name = 'unproven'
);
SET @ddl := IF(@col_exists = 0,
    'ALTER TABLE sessions ADD COLUMN unproven TINYINT UNSIGNED NULL DEFAULT NULL, ALGORITHM=INSTANT',
    'SELECT 1');
PREPARE stmt FROM @ddl;
EXECUTE stmt;
DEALLOCATE PREPARE stmt;
