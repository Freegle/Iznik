-- Production idempotent SQL for 2026_12_23_000001_drop_superseded_keyword_tables.php: drop the two keyword tables
-- that concern_keywords replaced. Run it AFTER the batch deploy, because the code before it still reads
-- spam_keywords. Save a copy of both tables first. Safe to run twice.
SET SESSION lock_wait_timeout = 5;

DROP TABLE IF EXISTS spam_keywords;
DROP TABLE IF EXISTS worrywords;
