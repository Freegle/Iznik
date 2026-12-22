-- Hand-written test fixtures, loaded straight after scripts/test-fixtures.sql (by
-- scripts/setup-test-database.sh and the status container's Playwright DB reset).
--
-- test-fixtures.sql is a dump from the retired V1 seeders and is replaced wholesale when it
-- is regenerated, so anything added by hand belongs here instead. Every statement must be
-- idempotent (explicit ids, INSERT IGNORE): this runs on fresh and populated databases alike.

-- The Freegle account, which asks members questions in chat (firstreply.SystemUserID).
INSERT IGNORE INTO users (id, firstname, lastname, fullname, added, systemrole)
VALUES (990001, 'Freegle', NULL, 'Freegle', NOW(), 'User');
INSERT IGNORE INTO users_emails (userid, email, preferred, added)
VALUES (990001, 'freegle@ilovefreegle.org', 1, NOW());

-- A child car seat offered by the PW_replytochat moderator, so a reply to it is held while
-- the replier is asked to check the seat and whether they still want it
-- (test-reply-to-chat.spec.js). A copy of fixture offer 150 with its own id, so the other reply
-- tests never meet the question.
INSERT IGNORE INTO messages (id, arrival, date, source, fromip, message, fromuser, fromname, fromaddr,
                             subject, type, textbody, lat, lng, locationid, availableinitially, availablenow,
                             deliverypossible)
SELECT 990101, arrival, date, source, fromip, 'Child car seat, group 1. Some wear on the straps.', fromuser,
       fromname, fromaddr, 'OFFER: Child car seat (EX1 1SR)', 'Offer', 'Child car seat, group 1. Some wear on the straps.',
       lat, lng, locationid, 1, 1, 0
FROM messages WHERE id = 150;

INSERT IGNORE INTO messages_groups (msgid, groupid, arrival, collection, autoreposts)
SELECT 990101, groupid, arrival, 'Approved', 0 FROM messages_groups WHERE msgid = 150;

INSERT IGNORE INTO messages_spatial (msgid, point, successful, groupid, arrival, msgtype)
SELECT 990101, point, 1, groupid, arrival, 'Offer' FROM messages_spatial WHERE msgid = 150;

-- A database loaded before this offer was a car seat still has the armchair.
UPDATE messages SET subject = 'OFFER: Child car seat (EX1 1SR)',
                    message = 'Child car seat, group 1. Some wear on the straps.',
                    textbody = 'Child car seat, group 1. Some wear on the straps.'
WHERE id = 990101;

-- interested-button and confirm-reply have ended and their switches are gone from the code; a database loaded
-- before then still has their fixture rows, and its config row still names interested-button.
DELETE FROM ux_experiments WHERE name = 'interested-button' AND title = 'Fixture: offer the button to everyone';
DELETE FROM ux_experiments WHERE name = 'confirm-reply' AND title = 'Fixture: ask every replier';
UPDATE config SET value = '{}' WHERE `key` = 'ux_experiments' AND value = '{"interested-button":{"arms":{"button":[0,99]},"adopted":true}}';
