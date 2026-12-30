'use strict'

const { test } = require('node:test')
const assert = require('node:assert')
const { guardSelect } = require('./guard')

// Queries that must be BLOCKED (throw). These are the adversarial cases from the
// security review: auth-secret exfiltration, write/DoS, comment-hidden OUTFILE,
// multi-statement, and an oversized LIMIT.
const BLOCKED = [
  ['raw login credentials', 'SELECT userid, credentials, salt FROM users_logins LIMIT 5'],
  ['session tokens', 'SELECT id, series, token FROM sessions LIMIT 5'],
  ['config secrets', 'SELECT * FROM config LIMIT 10'],
  ['UNION to a secret column', 'select 1 union select credentials from users_logins'],
  ['password column anywhere', 'SELECT id, password FROM users WHERE id=1'],
  ['OUTFILE hidden by a comment', "SELECT * FROM users INTO/**/OUTFILE '/tmp/x'"],
  ['UPDATE disguised as leading select-ish', 'SELECT 1; UPDATE users SET deleted=1'],
  ['DoS via SLEEP', 'SELECT SLEEP(600)'],
  ['DoS via BENCHMARK', 'SELECT BENCHMARK(100000000, MD5(1))'],
  ['oversized LIMIT', 'SELECT id, email FROM users_emails LIMIT 999999999'],
  ['non-select (SET)', 'SET SESSION foo = 1'],
  ['empty', '   '],
]

// Queries that must be ALLOWED (support's legitimate, de-anonymised member access).
const ALLOWED = [
  'SELECT id, subject, arrival FROM messages WHERE fromuser=123 LIMIT 20',
  'SELECT fullname, added, bouncing FROM users WHERE id=41250470',
  'SELECT groupid, role FROM memberships WHERE userid=9 LIMIT 50',
  'SELECT date, subject, status FROM logs_emails WHERE userid=9 ORDER BY id DESC LIMIT 10',
  "WITH recent AS (SELECT id FROM messages WHERE arrival > '2026-01-01' LIMIT 100) SELECT * FROM recent",
]

test('guardSelect blocks adversarial queries', () => {
  for (const [name, sql] of BLOCKED) {
    assert.throws(() => guardSelect(sql), new RegExp('.'), `expected BLOCK: ${name}`)
  }
})

test('guardSelect allows legitimate support queries', () => {
  for (const sql of ALLOWED) {
    assert.doesNotThrow(() => guardSelect(sql), `expected ALLOW: ${sql}`)
  }
})

test('guardSelect appends a LIMIT when none is present', () => {
  const out = guardSelect('SELECT id FROM users WHERE id=1')
  assert.match(out, /LIMIT 500$/)
})

test('guardSelect keeps a within-cap LIMIT unchanged', () => {
  const out = guardSelect('SELECT id FROM users LIMIT 10')
  assert.strictEqual(out, 'SELECT id FROM users LIMIT 10')
})

test('guardSelect enforces a custom maxRows cap', () => {
  assert.throws(() => guardSelect('SELECT id FROM users LIMIT 50', 10))
  assert.doesNotThrow(() => guardSelect('SELECT id FROM users LIMIT 5', 10))
})

test('a query written in the code may name the login table, and is still read-only and bounded', () => {
  // identify_user asks whether a member has a password. Its own query names users_logins and credentials but
  // returns only a yes or no; db_query never passes this option, so the model cannot use it.
  const sql = 'SELECT type, credentials IS NOT NULL AS has_password, lastaccess FROM users_logins WHERE userid=42'
  assert.throws(() => guardSelect(sql))
  assert.match(guardSelect(sql, 500, { allowSecretNames: true }), /LIMIT 500$/)
  assert.throws(() => guardSelect('UPDATE users_logins SET credentials=NULL', 500, { allowSecretNames: true }))
  assert.throws(() => guardSelect('SELECT 1 FROM users_logins LIMIT 999999', 500, { allowSecretNames: true }))
})

// The query that runs is the query that was checked: comments are refused outright, wherever MySQL would
// see one, rather than stripped by rules that differ from MySQL's.
test('comments are refused, with a message saying to leave them out', () => {
  const withComments = [
    'SELECT 5--1, userid FROM users WHERE id=1',
    'SELECT id -- a note\nFROM users',
    'SELECT id # a note\nFROM users',
    'SELECT id /* a note */ FROM users',
    'SELECT 1 -- /*\n, id FROM users */',
    'SELECT /*!50000 id */ FROM users',
  ]
  for (const sql of withComments) {
    assert.throws(() => guardSelect(sql), /comment/i, sql)
  }
})

test('quote marks and comment markers inside strings are read as part of the string', () => {
  // A # or -- inside a string is not a comment, so the rest of the line is still checked.
  assert.throws(() => guardSelect("SELECT '#', credentials FROM users_logins"))
  assert.throws(() => guardSelect("SELECT '--', validatekey FROM users_emails"))
  assert.throws(() => guardSelect("SELECT 'it\\'s', validatekey FROM users_emails"))
  assert.throws(() => guardSelect("SELECT 'it''s', validatekey FROM users_emails"))
  assert.throws(() => guardSelect('SELECT "a\\"#", validatekey FROM users_emails'))
  // ...and a comment marker inside a string is fine.
  assert.doesNotThrow(() => guardSelect("SELECT id FROM messages WHERE subject LIKE '%--%' OR subject LIKE '%#%'"))
  assert.doesNotThrow(() => guardSelect("SELECT id FROM messages WHERE subject LIKE '%/*%'"))
})

test('a word inside a string is not taken for a keyword', () => {
  assert.doesNotThrow(() => guardSelect("SELECT id FROM messages WHERE subject LIKE '%update%'"))
  assert.doesNotThrow(() => guardSelect("SELECT id FROM logs WHERE text = 'set to delete; then create'"))
  assert.doesNotThrow(() => guardSelect("SELECT id FROM chat_messages WHERE message LIKE '%password%'"))
})

test('an unfinished string or name is refused', () => {
  assert.throws(() => guardSelect("SELECT id FROM users WHERE fullname = 'abc"))
  assert.throws(() => guardSelect('SELECT `id FROM users'))
})

test('backticked names are checked like bare ones', () => {
  assert.throws(() => guardSelect('SELECT `credentials` FROM `users_logins`'))
  assert.throws(() => guardSelect('SELECT `validatekey` FROM `iznik`.`users_emails`'))
  assert.doesNotThrow(() => guardSelect('SELECT `id`, `email` FROM `users_emails` WHERE userid = 3'))
})

test('the keyword checks cannot be dodged through a comment or a string', () => {
  assert.throws(() => guardSelect("SELECT 1--1, SLEEP(600)"))
  assert.throws(() => guardSelect("SELECT '#', BENCHMARK(1000000000, MD5(1))"))
  assert.throws(() => guardSelect("SELECT '#', id FROM users LIMIT 999999999"))
})

test('tables with secret columns: name the columns, and leave the secret ones out', () => {
  const refused = [
    ['SELECT * FROM users_emails WHERE email = \'a@example.com\'', /validatekey/],
    ['SELECT e.* FROM users u JOIN users_emails e ON e.userid = u.id', /validatekey/],
    ['SELECT validatekey FROM users_emails WHERE userid = 1', /validatekey/],
    ['SELECT data FROM background_tasks WHERE task_type LIKE \'email_%\'', /data/],
    ['SELECT * FROM background_tasks', /data/],
    ['SELECT uid FROM merges', /uid/],
    ['SELECT edittoken FROM messages_bulk_access', /edittoken/],
    ['SELECT link_url FROM email_tracking_clicks', /link_url/],
    ['SELECT clicked_link FROM email_tracking', /clicked_link/],
    ['SELECT confirmkey FROM `groups`', /confirmkey/],
    ['SELECT subscription FROM users_push_notifications', /subscription/],
    ['SELECT id FROM users_emails UNION TABLE users_emails', /./],
  ]
  for (const [sql, msg] of refused) {
    assert.throws(() => guardSelect(sql), msg, sql)
  }
  const allowed = [
    'SELECT id, email, validated, bounced FROM users_emails WHERE userid = 1',
    'SELECT COUNT(*) FROM users_emails WHERE userid = 1',
    'SELECT COUNT(*) FROM background_tasks WHERE processed_at IS NULL',
    'SELECT id, task_type, created_at, processed_at, error_message FROM background_tasks ORDER BY id DESC LIMIT 20',
    'SELECT user1, user2, offered, accepted FROM merges WHERE user1 = 5',
    'SELECT * FROM users WHERE id = 5',
    'SELECT * FROM messages WHERE id = 5',
  ]
  for (const sql of allowed) {
    assert.doesNotThrow(() => guardSelect(sql), sql)
  }
})

test('wholly secret tables stay refused, even for COUNT', () => {
  for (const t of ['sessions', 'users_logins', 'partners_keys', 'config', 'users_2fa']) {
    assert.throws(() => guardSelect(`SELECT COUNT(*) FROM ${t}`), new RegExp('.'), t)
  }
})

test('letters with accents are refused outside strings, because the database reads them as plain ones', () => {
  for (const q of ['SELECT id, confirmk\u00e9y FROM groups', 'SELECT validat\u00e9key FROM users_emails', 'SELECT p\u00e4ssword FROM anything', 'SELECT * FROM s\u00e9ssions', 'SELECT\u00a0id FROM users']) {
    assert.throws(() => guardSelect(q), /plain letters/, q)
  }
  assert.ok(guardSelect("SELECT id FROM users WHERE fullname LIKE '%Zo\u00eb%'"))
})

test('system schemas are refused, except the parts that describe tables, columns and indexes', () => {
  assert.throws(() => guardSelect('SELECT user, authentication_string FROM mysql.user'))
  assert.throws(() => guardSelect('SELECT * FROM performance_schema.events_statements_history'))
  assert.throws(() => guardSelect('SELECT * FROM sys.session'))
  assert.throws(() => guardSelect('SELECT * FROM information_schema.processlist'))
  assert.throws(() => guardSelect('SELECT * FROM `information_schema`.`USER_PRIVILEGES`'))
  assert.doesNotThrow(() => guardSelect("SELECT column_name, data_type FROM information_schema.columns WHERE table_name = 'messages'"))
  assert.doesNotThrow(() => guardSelect("SELECT table_name, table_rows FROM information_schema.TABLES WHERE table_schema = 'iznik'"))
  assert.doesNotThrow(() => guardSelect("SELECT index_name FROM information_schema.statistics WHERE table_name = 'messages'"))
})

test('in the SQLite dump a backslash does not escape a quote', () => {
  // SQLite ends the string at the second quote, so the rest must be checked.
  assert.throws(() => guardSelect("SELECT 'a\\', validatekey FROM users_emails", 500, { dialect: 'sqlite' }))
  assert.doesNotThrow(() => guardSelect("SELECT id FROM users_emails WHERE email = 'a\\'", 500, { dialect: 'sqlite' }))
})
