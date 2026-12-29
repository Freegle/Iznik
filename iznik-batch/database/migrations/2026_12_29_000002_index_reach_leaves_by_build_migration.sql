-- Production SQL for 2026_12_29_000002_index_reach_leaves_by_build.php: an index that answers the routing server's
-- "which posts can reach this area" by itself. The table has 4.7 million rows, so run it NODE BY NODE under RSU:
-- the normal way (TOI) would hold up writes on the whole cluster while the index builds. Avoid the backup, which
-- starts at 03:50. No code depends on it, so it can go before or after a deploy: production never runs the migration
-- itself (AppServiceProvider refuses). Run again on a node that has had it, each ALTER fails with "Duplicate key name"
-- or "Can't DROP" and changes nothing.
--
-- On each node in turn. Wait until wsrep_local_state_comment says Synced before going on to the next.
SET SESSION lock_wait_timeout = 5;
SET SESSION wsrep_OSU_method = 'RSU';
ALTER TABLE rippling_reach_leaves ADD INDEX leaf_fp_msgid (leaf, fp, msgid), ALGORITHM=INPLACE, LOCK=NONE;
SET SESSION wsrep_OSU_method = 'TOI';
SHOW STATUS LIKE 'wsrep_local_state_comment';

-- Check on each node, with the leaf and fp of any row. Wanted: key = leaf_fp_msgid and "Using index".
SELECT leaf, fp INTO @leaf, @fp FROM rippling_reach_leaves ORDER BY id DESC LIMIT 1;
EXPLAIN SELECT msgid FROM rippling_reach_leaves WHERE leaf = @leaf AND (fp IS NULL OR fp IN (@fp));

-- When every node has it, take the old index away in the same way, node by node. This is quick.
SET SESSION wsrep_OSU_method = 'RSU';
ALTER TABLE rippling_reach_leaves DROP INDEX leaf_msgid, ALGORITHM=INPLACE, LOCK=NONE;
SET SESSION wsrep_OSU_method = 'TOI';
