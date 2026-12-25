-- Production idempotent SQL for 2026_12_25_000001_drop_domain_hosting_table.php: drop the table the
-- krystal-hosting-ad experiment used. Run it AFTER the batch and the Go API are deployed, because the code before
-- them still writes and reads it. It holds facts about web domains only, nothing about a member. Safe to run twice.
SET SESSION lock_wait_timeout = 5;

DROP TABLE IF EXISTS domain_hosting;
