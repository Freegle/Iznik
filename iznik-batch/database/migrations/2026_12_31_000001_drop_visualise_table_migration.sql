-- Idempotent production SQL for 2026_12_31_000001_drop_visualise_table.php
--
-- Drops visualise, which held who gave each item to whom for a homepage map that is no longer
-- shown. Run once on production AFTER deploying the Go API and iznik-batch code that no longer use it.
-- Its foreign keys go with it. lock_wait_timeout makes it fail fast rather than queue behind a long
-- transaction.
SET SESSION lock_wait_timeout = 5;

DROP TABLE IF EXISTS visualise;
