-- Production idempotent SQL for 2026_12_09_000001_create_forum_reply_suggestions_table.php
--
-- One row per reply or fault the forum helper has suggested, for a person to review in ModTools Support.
-- A new, empty table, so no lock on anything existing beyond the brief metadata lock the
-- foreign key takes on users; lock_wait_timeout makes that fail fast rather than queue.
-- Run once on production BEFORE deploying the iznik-server-go code that uses it.
-- CREATE TABLE IF NOT EXISTS, so safe to re-run.
SET SESSION lock_wait_timeout = 5;

CREATE TABLE IF NOT EXISTS `forum_reply_suggestions` (
  `id` bigint unsigned NOT NULL AUTO_INCREMENT,
  `topicid` int unsigned NOT NULL,
  `postid` int unsigned NOT NULL,
  `postnumber` int unsigned NOT NULL,
  `lastpostnumber` int unsigned NOT NULL,
  `topictitle` varchar(255) NOT NULL,
  `category` varchar(80) DEFAULT NULL,
  `author` varchar(80) NOT NULL,
  `authorteam` tinyint(1) NOT NULL DEFAULT 0,
  `authorid` bigint unsigned DEFAULT NULL,
  `excerpt` text NOT NULL,
  `quote` varchar(400) NOT NULL,
  `kind` enum('Answer','Question','Escalate','Fault') NOT NULL,
  `suggestion` text NOT NULL,
  `notes` text,
  `sources` text,
  `warnings` text,
  `status` enum('Pending','Sending','Sent','Discarded','Superseded','Done') NOT NULL DEFAULT 'Pending',
  `statusreason` varchar(255) DEFAULT NULL,
  `reply` text,
  `decidedby` bigint unsigned DEFAULT NULL,
  `decided_at` timestamp NULL DEFAULT NULL,
  `forumpostid` int unsigned DEFAULT NULL,
  `created_at` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP,
  `updated_at` timestamp NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP,
  `isfault` tinyint(1) GENERATED ALWAYS AS (`kind` = 'Fault') STORED,
  PRIMARY KEY (`id`),
  UNIQUE KEY `forum_reply_suggestions_postid_isfault_unique` (`postid`,`isfault`),
  KEY `forum_reply_suggestions_status_created` (`status`,`created_at`),
  KEY `forum_reply_suggestions_topicid` (`topicid`),
  KEY `forum_reply_suggestions_created_at` (`created_at`),
  KEY `forum_reply_suggestions_decidedby_foreign` (`decidedby`),
  CONSTRAINT `forum_reply_suggestions_decidedby_foreign` FOREIGN KEY (`decidedby`) REFERENCES `users` (`id`) ON DELETE SET NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_unicode_ci;
