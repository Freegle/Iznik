// The service's own record: one SQLite file.
//
// Node's built-in SQLite is used so that nothing has to be compiled on install. It
// carries FTS5, which is the whole search engine here: the wiki, the docs and the
// last month of posts are each a full-text table ranked by BM25.

import { DatabaseSync } from 'node:sqlite'
import { mkdirSync } from 'node:fs'
import { dirname } from 'node:path'

const SCHEMA = `
-- Small values: the cursor, the last lap, the allowed categories, who is an insider.
CREATE TABLE IF NOT EXISTS kv (
  id INTEGER PRIMARY KEY,
  k TEXT NOT NULL UNIQUE,
  v TEXT NOT NULL
);

-- The last month of forum posts the service has read: context for what it says next.
-- note is why the model chose to stay quiet about a post, when it did.
CREATE TABLE IF NOT EXISTS post (
  id INTEGER PRIMARY KEY,
  post_id INTEGER NOT NULL UNIQUE,
  topic_id INTEGER NOT NULL,
  post_number INTEGER NOT NULL,
  reply_to INTEGER,
  author TEXT NOT NULL,
  user_id INTEGER,
  forum_staff INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL,
  version INTEGER NOT NULL DEFAULT 1,
  topic_title TEXT,
  text TEXT NOT NULL,
  -- What the post quotes: a JSON list of {author, post, topic, text}.
  quoted TEXT NOT NULL DEFAULT '[]',
  has_image INTEGER NOT NULL DEFAULT 0,
  category_id INTEGER,
  -- context | own | waiting | merged | none | suggested | dropped:<why> | capped | error
  disposition TEXT NOT NULL,
  attempts INTEGER NOT NULL DEFAULT 0,
  note TEXT
);
CREATE INDEX IF NOT EXISTS post_topic ON post(topic_id, post_number);
CREATE INDEX IF NOT EXISTS post_created ON post(created_at);

-- Full-text index of the posts above, rowid = post.id.
CREATE VIRTUAL TABLE IF NOT EXISTS post_fts USING fts5(title, body, tokenize='porter unicode61');

-- What the service suggested, and what became of it. payload is exactly what was deposited.
-- fault is 0 for a reply and 1 for a fault to look into. A topic may have one of each open.
CREATE TABLE IF NOT EXISTS suggestion (
  id INTEGER PRIMARY KEY,
  post_id INTEGER NOT NULL,
  fault INTEGER NOT NULL DEFAULT 0,
  topic_id INTEGER NOT NULL,
  post_number INTEGER NOT NULL,
  last_post_number INTEGER NOT NULL,
  kind TEXT NOT NULL,
  body TEXT NOT NULL,
  notes TEXT NOT NULL DEFAULT '',
  sources TEXT NOT NULL DEFAULT '[]',
  warnings TEXT NOT NULL DEFAULT '[]',
  payload TEXT NOT NULL,
  -- held (not at Freegle yet) | deposited | closing (to be withdrawn, the API could not be
  -- reached) | withdrawn | replaced | refused (the API will never take it)
  state TEXT NOT NULL,
  -- Why it is closing or refused.
  reason TEXT,
  remote_id INTEGER,
  remote_state TEXT,
  created_at TEXT NOT NULL,
  UNIQUE (post_id, fault)
);
CREATE INDEX IF NOT EXISTS suggestion_topic ON suggestion(topic_id, state);

-- One row per model call, so cost is counted and not guessed.
CREATE TABLE IF NOT EXISTS usage (
  id INTEGER PRIMARY KEY,
  at TEXT NOT NULL,
  post_id INTEGER,
  model TEXT NOT NULL,
  input_tokens INTEGER NOT NULL,
  cache_read INTEGER NOT NULL,
  cache_write INTEGER NOT NULL,
  output_tokens INTEGER NOT NULL,
  turns INTEGER NOT NULL DEFAULT 1
);

-- The wiki and the docs, cut into sections.
CREATE TABLE IF NOT EXISTS kb (
  id INTEGER PRIMARY KEY,
  source TEXT NOT NULL,
  title TEXT NOT NULL,
  heading TEXT NOT NULL DEFAULT '',
  url TEXT NOT NULL,
  body TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS kb_source ON kb(source);
CREATE VIRTUAL TABLE IF NOT EXISTS kb_fts USING fts5(title, heading, body, tokenize='porter unicode61');
`

export function openDb(path) {
  if (path !== ':memory:') mkdirSync(dirname(path), { recursive: true })
  const db = new DatabaseSync(path)
  db.exec('PRAGMA journal_mode = WAL; PRAGMA foreign_keys = ON;')
  // The earlier version of this service kept cases here. Nothing reads them now and
  // nothing converts them, so a clear message beats a half-working store.
  if (db.prepare("SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = 'case'").get()) {
    db.close()
    throw new Error(`${path} was made by an earlier version of this service and is not migrated: point FRONTLINE_STATE_DIR at a new, empty directory`)
  }
  const columns = (table) => db.prepare(`PRAGMA table_info(${table})`).all().map((c) => c.name)
  // A store made before fault cards allowed one suggestion a post. The table is made again and refilled.
  const before = columns('suggestion')
  const rebuild = before.length > 0 && !before.includes('fault')
  if (rebuild) db.exec('BEGIN IMMEDIATE; DROP INDEX IF EXISTS suggestion_topic; ALTER TABLE suggestion RENAME TO suggestion_before')
  db.exec(SCHEMA)
  if (rebuild) db.exec(`INSERT INTO suggestion (${before.join(', ')}) SELECT ${before.join(', ')} FROM suggestion_before; DROP TABLE suggestion_before; COMMIT`)
  // A store made before suggestions carried a reason gets the column.
  if (!columns('suggestion').includes('reason')) db.exec('ALTER TABLE suggestion ADD COLUMN reason TEXT')
  // A store made before posts carried the model's reason for staying quiet gets the column.
  if (!columns('post').includes('note')) db.exec('ALTER TABLE post ADD COLUMN note TEXT')
  // And one made before posts kept what they quote.
  if (!columns('post').includes('quoted')) db.exec("ALTER TABLE post ADD COLUMN quoted TEXT NOT NULL DEFAULT '[]'")
  return db
}

/**
 * Delete everything older than the cutoff (an ISO time): posts with their search rows,
 * suggestions and usage. Returns how many of each went.
 */
export function prune(db, cutoffIso) {
  return tx(db, () => {
    db.prepare('DELETE FROM post_fts WHERE rowid IN (SELECT id FROM post WHERE created_at < ?)').run(cutoffIso)
    const posts = db.prepare('DELETE FROM post WHERE created_at < ?').run(cutoffIso).changes
    const suggestions = db.prepare('DELETE FROM suggestion WHERE created_at < ?').run(cutoffIso).changes
    const usage = db.prepare('DELETE FROM usage WHERE at < ?').run(cutoffIso).changes
    return { posts: Number(posts), suggestions: Number(suggestions), usage: Number(usage) }
  })
}

export function getKv(db, k, fallback = null) {
  const row = db.prepare('SELECT v FROM kv WHERE k = ?').get(k)
  return row ? JSON.parse(row.v) : fallback
}

export function setKv(db, k, v) {
  db.prepare('INSERT INTO kv (k, v) VALUES (?, ?) ON CONFLICT(k) DO UPDATE SET v = excluded.v').run(k, JSON.stringify(v))
}

/** Run fn inside one transaction. Either all of it is stored or none of it. */
export function tx(db, fn) {
  db.exec('BEGIN IMMEDIATE')
  try {
    const out = fn()
    db.exec('COMMIT')
    return out
  } catch (e) {
    db.exec('ROLLBACK')
    throw e
  }
}

// Words that say nothing about what a post is about. Left in, they make every
// query match every document a little.
const STOP = new Set(('a an and are as at be been but by can could did do does for from had has have he her his how i if in into is it its just me my no not of on or our she so some than that the their them then there these they this to too up us was we were what when where which who why will with would you your am im ive dont cant doesnt isnt wont get got getting one any all also now very really please thanks thank hi hello').split(' '))

/** The distinct words in a passage that say what it is about. */
export function contentTerms(text, maxTerms = 24) {
  const seen = new Set()
  for (const w of text.toLowerCase().match(/[a-z][a-z0-9']{2,}/g) ?? []) {
    const t = w.replace(/'/g, '')
    if (!STOP.has(t)) seen.add(t)
    if (seen.size >= maxTerms) break
  }
  return [...seen]
}

/**
 * A free-text passage as an FTS5 query: its content words, OR-ed, each quoted so
 * nothing in forum text can be read as query syntax.
 */
export function ftsQuery(text, maxTerms = 24) {
  return contentTerms(text, maxTerms).map((t) => `"${t}"`).join(' OR ')
}
