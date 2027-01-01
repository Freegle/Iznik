-- Production SQL for 2026_12_29_000002_index_reach_leaves_by_build.php: an index that answers the routing server's
-- "which posts can reach this area" by itself, in place of the one that could not. No code depends on it, so it can go
-- before or after a deploy: production never runs the migration itself (AppServiceProvider refuses).
--
-- The table has 4.7 million rows, so run it one data node at a time under RSU, as
-- docs/ops/reference/database-index-hygiene.md says: the normal way (TOI) holds up writes on the whole cluster while
-- the index builds. Under RSU the node being changed does not take in the other's writes until it is done, so what is
-- read from it is that much out of date, and writes made on it may wait as long.
--   1. Avoid the backup, which starts at 03:50.
--   2. Do the node that only serves reads first, and note how long it took and whether a write on it waited.
--   3. Then the node that takes the site's writes, at a quiet moment if they would wait.
-- Run it as "mysql iznik < this file" on one node, see Synced and "Using index", then go on to the other. Run again on
-- a node that has had it, the ALTER fails with "Duplicate key name" and changes nothing.
-- Run on 30 December 2026: 17 seconds on the node that serves reads, 13 on the one that takes writes. Nothing could be
-- committed on a node while it was being changed. At 05:27 that left at most 14 writes waiting, and none failed.
SET SESSION lock_wait_timeout = 5;
SET SESSION wsrep_OSU_method = 'RSU';
SET SESSION innodb_ddl_buffer_size = 268435456;
ALTER TABLE rippling_reach_leaves
  ADD INDEX leaf_fp_msgid (leaf, fp, msgid), DROP INDEX leaf_msgid, ALGORITHM=INPLACE, LOCK=SHARED;
SET SESSION wsrep_OSU_method = 'TOI';
ANALYZE NO_WRITE_TO_BINLOG TABLE rippling_reach_leaves;
SHOW STATUS WHERE Variable_name IN ('wsrep_local_state_comment', 'wsrep_local_recv_queue');

-- Check, with the leaf and fp of any row. Wanted: key = leaf_fp_msgid and "Using index".
SELECT leaf, fp INTO @leaf, @fp FROM rippling_reach_leaves ORDER BY id DESC LIMIT 1;
EXPLAIN SELECT msgid FROM rippling_reach_leaves WHERE leaf = @leaf AND (fp IS NULL OR fp IN (@fp));
