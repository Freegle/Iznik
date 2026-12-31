'use strict'

// Every column whose name looks like a secret must be either in guard.js's SECRETS map or in the list of
// names known to be harmless below. A new table or column with such a name fails this test until somebody
// decides which it is, so db_query cannot start returning it by accident.

const { test } = require('node:test')
const assert = require('node:assert')
const fs = require('node:fs')
const path = require('node:path')
const { SECRETS } = require('./guard')

const MIGRATIONS = path.join(__dirname, '..', 'iznik-batch', 'database', 'migrations')

const LOOKS_SECRET = /key|token|secret|passw|salt|credential|hash|link|url|uid|sso|sig|jwt|series|nonce|otp|cookie|auth|subscription/

// Columns that match LOOKS_SECRET but hold nothing that lets anyone act as somebody else.
const HARMLESS = new Set([
  'abtest.uid', 'admins.ctalink', 'admins.modguidance', 'ai_images.externaluid', 'ai_images.imagehash',
  'ai_images.pending_externaluid', 'amp_write_tokens.nonce', 'authorities.area_code', 'chat_images.hash',
  'chat_images.externaluid', 'community_news_items.url', 'communityevents.contacturl', 'communityevents_images.hash',
  'communityevents_images.externaluid', 'concern_keywords.keyword', 'config.key', 'email_tracking.links_clicked',
  'email_tracking_clicks.link_position', 'failed_jobs.uuid', 'forum_reply_suggestions.author',
  'forum_reply_suggestions.authorteam', 'forum_reply_suggestions.authorid', 'groups_facebook.uid',
  'groups_facebook.authdate', 'groups_facebook_shares.uid', 'groups_images.hash', 'groups_images.externaluid',
  'groups_sponsorship.linkurl', 'groups_sponsorship.imageurl', 'groups_twitter.authdate', 'housekeeper_tasks.task_key',
  'jobs.url', 'jobs.bodyhash', 'jobs_keywords.keyword', 'link_previews.url', 'logs_events.datahash', 'logs_jobs.link',
  'mail_suppressed_counts.lastkey',
  'messages_attachments.hash', 'messages_attachments.externaluid', 'messages_attachments.externalurl',
  'messages_bulk_items.photourl', 'messages_bulk_outreach.activity_url', 'messages_cleaned_items.itemkey',
  'newsfeed.key', 'newsfeed_images.hash', 'newsfeed_images.externaluid', 'newsletters_images.hash',
  'newsletters_images.externaluid', 'noticeboards_images.hash', 'noticeboards_images.externaluid',
  'partnerships.authorityid', 'partnerships.linkurl', 'partnerships.imageurl', 'partnerships_statsfiles.authorityid',
  'partnerships_statsjobs.authorityids', 'prerender.url', 'rippling_live_metrics.stratum_key',
  'rippling_reach.polygon_hash', 'rippling_reach.max_polygon_hash', 'shortlinks.url', 'shortlink_clicks.shortlinkid',
  'simulation_message_isochrones_users.user_hash', 'spatial_ref_sys.auth_name', 'spatial_ref_sys.auth_srid',
  'support_ai_runs.input_tokens', 'support_ai_runs.output_tokens', 'support_ai_runs.cache_creation_tokens',
  'support_ai_runs.cache_read_tokens', 'messages_autosplit.tokensin', 'messages_autosplit.tokensout', 'teams.wikiurl',
  'trysts.ics1uid', 'trysts.ics2uid', 'users_chatlists.key', 'users_dashboard.key', 'users_emails.md5hash',
  'users_images.url', 'users_images.hash', 'users_images.externaluid', 'users_notifications.url',
  'users_stories_images.url', 'users_stories_images.hash', 'users_stories_images.externaluid', 'ux_experiments.pr_url',
  'ux_experiments.cleanup_pr_url', 'ux_experiments.design', 'ux_flow_signal_daily.signal', 'ux_regret_daily.signal',
  'ux_sample_sessions.signal', 'volunteering.contacturl', 'volunteering_images.hash', 'volunteering_images.externaluid',
  'worrywords.keyword',
])

const SQL_TYPE = '(?:var)?(?:char|int|bigint|tinyint|smallint|mediumint|text|longtext|mediumtext|json|blob|longblob|datetime|timestamp|date|decimal|double|float|enum|binary|varbinary|geometry|point|polygon|bit|time)'

// table -> Set of column names, from Schema::create/table blocks, CREATE/ALTER TABLE statements, and
// column => 'TYPE' arrays (added to every table the file names).
function columnsFromMigrations() {
  const tables = {}
  const add = (t, c) => (tables[t] = tables[t] || new Set()).add(c.toLowerCase())
  const marker = /Schema::(?:create|table)\(\s*'(\w+)'|(?:CREATE|ALTER)\s+TABLE\s+(?:IF\s+NOT\s+EXISTS\s+)?`?(\w+)`?/gi
  for (const file of fs.readdirSync(MIGRATIONS).filter((f) => /\.(php|sql)$/.test(f))) {
    const src = fs.readFileSync(path.join(MIGRATIONS, file), 'utf8')
    const marks = [...src.matchAll(marker)].map((m) => ({ at: m.index, table: (m[1] || m[2]).toLowerCase() }))
    marks.forEach((m, k) => {
      const seg = src.slice(m.at, k + 1 < marks.length ? marks[k + 1].at : src.length)
      for (const c of seg.matchAll(/\$\w+->(?!index|unique|primary|foreign|drop\w*|rename\w*|comment)\w+\(\s*'(\w+)'/g)) add(m.table, c[1])
      for (const c of seg.matchAll(new RegExp('(?:^|[\\s(,])`(\\w+)`\\s+' + SQL_TYPE, 'gim'))) add(m.table, c[1])
      for (const c of seg.matchAll(/ADD\s+(?:COLUMN\s+)?(?!(?:KEY|INDEX|CONSTRAINT|UNIQUE|PRIMARY|FOREIGN|FULLTEXT|SPATIAL)\b)`?(\w+)`?\s+\w/g)) add(m.table, c[1])
    })
    const arrayCols = [...src.matchAll(new RegExp("'(\\w+)'\\s*=>\\s*'" + SQL_TYPE, 'gi'))].map((m) => m[1])
    for (const t of new Set(marks.map((m) => m.table))) arrayCols.forEach((c) => add(t, c))
  }
  return tables
}

test('the migrations can be read', () => {
  const tables = columnsFromMigrations()
  assert.ok(tables.users_emails?.has('validatekey'), 'users_emails.validatekey not found: has the migrations reader broken?')
  assert.ok(tables.merges?.has('secret'), 'merges.secret not found: has the migrations reader broken?')
  assert.ok(Object.keys(tables).length > 100)
})

test('every column that looks like a secret is either secret in guard.js or known to be harmless', () => {
  const unknown = []
  for (const [table, cols] of Object.entries(columnsFromMigrations())) {
    for (const col of cols) {
      if (!LOOKS_SECRET.test(col)) continue
      const secret = SECRETS[table] === true || (Array.isArray(SECRETS[table]) && SECRETS[table].includes(col))
      if (!secret && !HARMLESS.has(`${table}.${col}`)) unknown.push(`${table}.${col}`)
    }
  }
  assert.deepStrictEqual(
    unknown,
    [],
    'Add each to SECRETS in guard.js if it lets anyone act as somebody else, or to HARMLESS here if not'
  )
})

test('every secret column in the map is a real column', () => {
  const tables = columnsFromMigrations()
  for (const [table, cols] of Object.entries(SECRETS)) {
    if (cols === true) continue
    for (const c of cols) assert.ok(tables[table]?.has(c), `${table}.${c} is in SECRETS but not in the migrations`)
  }
})
