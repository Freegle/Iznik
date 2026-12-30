-- Idempotent production SQL for 2026_12_30_000001_add_agreed_to_merges.php
--
-- Adds merges.agreed (when the first yes to a merge offer came), merges.agreedby (the account that
-- said it, NULL when not known), merges.keepuser (the account to keep), merges.asked (when the
-- other account was emailed to check), merges.referred (when it was passed to a volunteer because the
-- other account can't be emailed) and merges.secret (what each account's own link is made from).
-- All nullable, so every existing offer is "nobody has agreed". ALGORITHM=INSTANT, so metadata-only: no table rebuild and
-- no long lock. lock_wait_timeout makes it fail fast rather than queue behind a long transaction.
-- Run once on production BEFORE deploying the Go API and iznik-batch code that use them.
SET SESSION lock_wait_timeout = 5;

SET @col_exists := (
    SELECT COUNT(*) FROM information_schema.columns
    WHERE table_schema = DATABASE() AND table_name = 'merges' AND column_name = 'agreed'
);
SET @ddl := IF(@col_exists = 0,
    'ALTER TABLE merges ADD COLUMN agreed TIMESTAMP NULL DEFAULT NULL, ALGORITHM=INSTANT',
    'SELECT 1');
PREPARE stmt FROM @ddl;
EXECUTE stmt;
DEALLOCATE PREPARE stmt;

SET @col_exists := (
    SELECT COUNT(*) FROM information_schema.columns
    WHERE table_schema = DATABASE() AND table_name = 'merges' AND column_name = 'agreedby'
);
SET @ddl := IF(@col_exists = 0,
    'ALTER TABLE merges ADD COLUMN agreedby BIGINT UNSIGNED NULL DEFAULT NULL, ALGORITHM=INSTANT',
    'SELECT 1');
PREPARE stmt FROM @ddl;
EXECUTE stmt;
DEALLOCATE PREPARE stmt;

SET @col_exists := (
    SELECT COUNT(*) FROM information_schema.columns
    WHERE table_schema = DATABASE() AND table_name = 'merges' AND column_name = 'keepuser'
);
SET @ddl := IF(@col_exists = 0,
    'ALTER TABLE merges ADD COLUMN keepuser BIGINT UNSIGNED NULL DEFAULT NULL, ALGORITHM=INSTANT',
    'SELECT 1');
PREPARE stmt FROM @ddl;
EXECUTE stmt;
DEALLOCATE PREPARE stmt;

SET @col_exists := (
    SELECT COUNT(*) FROM information_schema.columns
    WHERE table_schema = DATABASE() AND table_name = 'merges' AND column_name = 'secret'
);
SET @ddl := IF(@col_exists = 0,
    'ALTER TABLE merges ADD COLUMN secret VARCHAR(64) NULL DEFAULT NULL, ALGORITHM=INSTANT',
    'SELECT 1');
PREPARE stmt FROM @ddl;
EXECUTE stmt;
DEALLOCATE PREPARE stmt;

SET @col_exists := (
    SELECT COUNT(*) FROM information_schema.columns
    WHERE table_schema = DATABASE() AND table_name = 'merges' AND column_name = 'asked'
);
SET @ddl := IF(@col_exists = 0,
    'ALTER TABLE merges ADD COLUMN asked TIMESTAMP NULL DEFAULT NULL, ALGORITHM=INSTANT',
    'SELECT 1');
PREPARE stmt FROM @ddl;
EXECUTE stmt;
DEALLOCATE PREPARE stmt;

SET @col_exists := (
    SELECT COUNT(*) FROM information_schema.columns
    WHERE table_schema = DATABASE() AND table_name = 'merges' AND column_name = 'referred'
);
SET @ddl := IF(@col_exists = 0,
    'ALTER TABLE merges ADD COLUMN referred TIMESTAMP NULL DEFAULT NULL, ALGORITHM=INSTANT',
    'SELECT 1');
PREPARE stmt FROM @ddl;
EXECUTE stmt;
DEALLOCATE PREPARE stmt;
