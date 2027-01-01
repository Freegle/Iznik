-- Production idempotent SQL for 2026_12_29_000001_add_volunteering_live_index.php: an index for finding the live
-- volunteering opportunities. The table has 17,000 rows, so the build takes well under a second and can run as it is
-- on any node. No code depends on it, so it can go before or after a deploy, and running it twice does nothing.
-- Live refuses LOCK=NONE here (error 1845). With LOCK=SHARED it took 76 ms on 30 December 2026.
SET SESSION lock_wait_timeout = 5;

SET @have := (SELECT COUNT(*) FROM information_schema.statistics
  WHERE table_schema = DATABASE() AND table_name = 'volunteering' AND index_name = 'volunteering_live');
SET @sql := IF(@have = 0,
  'ALTER TABLE volunteering ADD INDEX volunteering_live (expired, deleted), ALGORITHM=INPLACE, LOCK=SHARED',
  'SELECT ''volunteering_live is already there''');
PREPARE stmt FROM @sql;
EXECUTE stmt;
DEALLOCATE PREPARE stmt;

-- Check: expect key = volunteering_live and about 250 rows, not 17,000.
EXPLAIN SELECT id FROM volunteering WHERE deleted = 0 AND expired = 0 ORDER BY id DESC;
