import { test } from 'node:test'
import assert from 'node:assert/strict'
import { mkdtempSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { DatabaseSync } from 'node:sqlite'
import { getKv, openDb, prune, setKv, tx } from '../src/db.mjs'

function addPost(db, n, createdAt) {
  const { lastInsertRowid } = db.prepare("INSERT INTO post (post_id, topic_id, post_number, author, created_at, text, disposition) VALUES (?, 1, ?, 'a', ?, 'words', 'context')").run(n, n, createdAt)
  db.prepare('INSERT INTO post_fts (rowid, title, body) VALUES (?, ?, ?)').run(lastInsertRowid, 't', 'words')
}

test('every table has an id', () => {
  const db = openDb(':memory:')
  for (const name of ['kv', 'post', 'post_fts', 'suggestion', 'usage', 'kb', 'kb_fts']) {
    // The two full-text tables are keyed by rowid, which is the id of the row they index.
    if (name.endsWith('_fts')) continue
    const cols = db.prepare(`PRAGMA table_info(${name})`).all()
    if (!cols.some((c) => c.name === 'id' && c.pk === 1)) assert.fail(`${name} has no id`)
  }
})

test('kv keeps JSON and tx rolls back on error', () => {
  const db = openDb(':memory:')
  setKv(db, 'cursor', { n: 5 })
  assert.deepEqual(getKv(db, 'cursor'), { n: 5 })
  assert.equal(getKv(db, 'missing', 'x'), 'x')
  assert.throws(() => tx(db, () => { setKv(db, 'cursor', 9); throw new Error('boom') }), /boom/)
  assert.deepEqual(getKv(db, 'cursor'), { n: 5 })
})

test('prune removes old posts with their search rows, suggestions and usage, and keeps the rest', () => {
  const db = openDb(':memory:')
  addPost(db, 1, '2026-10-01T00:00:00Z')
  addPost(db, 2, '2026-12-01T00:00:00Z')
  const sug = (post, at) => db.prepare("INSERT INTO suggestion (post_id, topic_id, post_number, last_post_number, kind, body, payload, state, created_at) VALUES (?, 1, 1, 1, 'Answer', 'b', '{}', 'held', ?)").run(post, at)
  sug(1, '2026-10-01T00:00:00Z')
  sug(2, '2026-12-01T00:00:00Z')
  const use = (at) => db.prepare("INSERT INTO usage (at, model, input_tokens, cache_read, cache_write, output_tokens) VALUES (?, 'm', 1, 0, 0, 1)").run(at)
  use('2026-10-01T00:00:00Z')
  use('2026-12-01T00:00:00Z')
  assert.deepEqual(prune(db, '2026-11-01T00:00:00Z'), { posts: 1, suggestions: 1, usage: 1 })
  assert.equal(db.prepare('SELECT COUNT(*) AS n FROM post').get().n, 1)
  assert.equal(db.prepare('SELECT COUNT(*) AS n FROM post_fts').get().n, 1)
  assert.equal(db.prepare('SELECT COUNT(*) AS n FROM suggestion').get().n, 1)
  assert.equal(db.prepare('SELECT COUNT(*) AS n FROM usage').get().n, 1)
})

test('a database from the earlier version is refused with a plain message', () => {
  const path = join(mkdtempSync(join(tmpdir(), 'frontline-db-')), 'old.db')
  const old = new DatabaseSync(path)
  old.exec('CREATE TABLE "case" (id INTEGER PRIMARY KEY)')
  old.close()
  assert.throws(() => openDb(path), /earlier version.*new, empty directory/)
})

test('opening twice keeps the data', () => {
  const path = join(mkdtempSync(join(tmpdir(), 'frontline-db-')), 'sub', 'a.db')
  const a = openDb(path)
  setKv(a, 'k', 1)
  a.close()
  assert.equal(getKv(openDb(path), 'k'), 1)
})
