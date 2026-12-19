---
last_reviewed: 2026-12-19
owner: Freegle dev team
covers:
  - iznik-batch/app/Console/Commands/Message/FamiliarPostsCommand.php
  - iznik-batch/app/Services/FamiliarPostsService.php
  - iznik-batch/app/Mail/Message/FamiliarPosts.php
  - iznik-batch/app/Mail/Traits/PostThumbnail.php
  - iznik-batch/resources/views/emails/mjml/message/familiar-posts.blade.php
  - iznik-batch/database/migrations/2026_12_19_000001_create_messages_familiar_notified_table.php
  - iznik-batch/tests/Feature/Message/FamiliarPostsCommandTest.php
---

# New posts from people you have chatted with

When someone posts a new OFFER or WANTED, members who have chatted with them recently, and not badly, are
told about it by email, because a member is more likely to reply to a post when they know the person who
posted it.

That was the email experiment `familiar-poster`, which ran from 7 December 2026 and was adopted on 14
December: 0.8% of the 5,463 members emailed replied to the post within 48 hours, against 0.5% of the 5,337 not
emailed (probability 98%), and unsubscribes did not rise. The figures stay on its page in the Experiments
section of the SysAdmin UX tab.

## Who is told

`FamiliarPostsService`. A member is told about a new post when all of these hold:

- **They know the poster.** The two have a chat in which each wrote within the last 90 days
  (`lookback_days`).
- **It did not go badly.** Neither has rated the other down, and nobody blocked the chat. A rating up is not
  needed.
- **They could reply.** They are an approved member of a community the post is approved on, and have not
  already replied to it.
- **They want this kind of mail.** `users.relevantallowed` is 1, the consent the matched-posts mail uses,
  and `sendOurMails()` is true (not deleted, inactive, bouncing, on holiday or with mail off).

A new post is an OFFER or WANTED whose home community copy (not rippled in, never reposted) was approved in
the run's window, or arrived then when no approval time is recorded, and which is still open: no outcome and
nothing promised.

## Not too many

The limits are settings in `freegle.familiar_posts`, each with an environment variable (see
[deployment-switches.md](deployment-switches.md)):

| Setting | Default | Meaning |
|---|---|---|
| `enabled` | true | off, the command sends nothing |
| `max_recipients_per_post` | 20 | members told about one post, those chatted with most recently first |
| `max_posts_per_email` | 3 | posts in one email |
| `min_gap_hours` | 24 | a member is reached at most once in this many hours |
| `max_days_per_week` | 2 | and on at most this many of the last seven days |
| `lookback_days` | 90 | how recent the chat must be |
| `window_hours` | 6 | a run never reads posts older than this |

The member limits are counted from `messages_familiar_notified`, one row per post a member was told about,
with the time.

## The run

`messages:familiar-posts`, hourly at 43 minutes past, unless `enabled` is off. It reads the posts since the last
run (config row `familiar_posts_cursor`), groups them by member, and for each member:

- writes a `messages_familiar_notified` row for each post, before the send; a post already recorded for that
  member is left out, so nobody hears about the same post twice;
- sends one `FamiliarPosts` email naming the posts that were new to them.

A failed send takes its rows back. Rows older than 14 days are deleted at the end of each run: the limits look back
seven days and a run reads at most `window_hours`.

## The email

`FamiliarPosts`, email type `FamiliarPosts`. One post: "Jane is offering: Sofa", with the heading "Jane has a
new post". Several: "New posts from people you have chatted with". Each card shows the photo, OFFER or
WANTED, the item, "From Jane" and a Reply button that opens the post with the reply pane open. The line above
the footer says how often it can come and links to the one-click opt-out that the matched-posts mail uses
(`relevantoff`, turning off relevant mail only). The footer is the usual one. It is in the relevant
unsubscribe category.

## Deploying

Run `iznik-batch/database/migrations/2026_12_19_000001_create_messages_familiar_notified_table_migration.sql` on
production before the batch deploy, and again straight after it. It creates the table and copies the last week of
the experiment's notify-arm exposures into it, so the limits carry on across the change; the second run picks up
the emails the old code sent in between. Both statements are safe to run twice.
