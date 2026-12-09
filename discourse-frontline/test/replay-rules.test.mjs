// A replay keeps the same rules as the live service: no category, no store; restricted, no store.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { openDb } from '../src/db.mjs'
import { archiveForum, replay } from '../eval/replay.mjs'
import { NO_REPLY, fakeModel, testConfig } from './helpers.mjs'

const row = (id, post, user, raw, at, extra = {}) => ({ id, topic: 1, post, title: 'Help', cat: 3, user, at, raw, ...extra })
const ask = 'Does anybody know how to change the email address that ModTools sends my moderator emails to?'
const stored = (db) => db.prepare('SELECT post_id, disposition FROM post ORDER BY post_id').all().map((r) => [r.post_id, r.disposition])

test('a row with no category is skipped, whether it is replayed or seeded', async () => {
  const db = openDb(':memory:')
  const rows = [
    row(1, 1, 'ann', 'Seeded, but no category at all.', '2026-01-04T09:00:00Z', { cat: null }),
    row(2, 1, 'ann', 'Seeded in a readable category.', '2026-01-04T09:01:00Z', { topic: 2 }),
    row(3, 1, 'bob', ask, '2026-01-05T09:00:00Z'),
    row(4, 1, 'cat', 'Replayed, but no category at all.', '2026-01-05T09:01:00Z', { topic: 3, cat: null }),
  ]
  const r = await replay({ db, cfg: testConfig(), model: fakeModel([NO_REPLY]), rows, from: '2026-01-05' })
  assert.equal(r.posts, 1)
  assert.deepEqual(stored(db).map(([id]) => id), [2, 3])
})

test('a category the archive marks restricted is never stored, from the seed or from the run', async () => {
  const db = openDb(':memory:')
  const rows = [
    row(1, 1, 'ann', 'Seeded staff chatter about a member.', '2026-01-04T09:00:00Z', { cat: 4, topic: 2 }),
    row(2, 1, 'ann', 'Seeded public chatter about the site.', '2026-01-04T09:01:00Z', { topic: 3 }),
    row(3, 1, 'bob', ask, '2026-01-05T09:00:00Z'),
    row(4, 1, 'cat', 'Replayed staff chatter about a member.', '2026-01-05T09:01:00Z', { cat: 4, topic: 4 }),
  ]
  const categories = [{ id: 3, name: 'Public' }, { id: 4, name: 'Staff', restricted: true }]
  const model = fakeModel([NO_REPLY])
  const r = await replay({ db, cfg: testConfig(), model, rows, categories, from: '2026-01-05' })
  assert.deepEqual(stored(db).map(([id]) => id), [2, 3])
  assert.equal(r.modelCalls, 1)
  assert.equal(model.overruns, 0)
  assert.doesNotMatch(model.calls[0].user, /staff chatter/i)
})

test('seeded whispers, hidden posts and posts in a skipped category go through the same rules', async () => {
  const db = openDb(':memory:')
  const rows = [
    row(1, 1, 'ann', 'A whisper for staff only.', '2026-01-04T09:00:00Z', { type: 4, topic: 2 }),
    row(2, 1, 'ann', 'A hidden post that was deleted.', '2026-01-04T09:01:00Z', { hidden: true, topic: 3 }),
    row(3, 1, 'ann', 'A post in a category skipped by name.', '2026-01-04T09:02:00Z', { cat: 9, topic: 4 }),
    row(4, 1, 'helper', 'An earlier reply from the helper account.', '2026-01-04T09:03:00Z', { topic: 5 }),
    row(5, 1, 'bob', ask, '2026-01-05T09:00:00Z'),
  ]
  await replay({ db, cfg: testConfig(), model: fakeModel([NO_REPLY]), rows, categories: [{ id: 3, name: 'Public' }, { id: 9, name: 'Skipped' }], from: '2026-01-05' })
  assert.deepEqual(stored(db), [[4, 'own'], [5, 'none']])
})

test('the archive forum lists a restricted category as restricted and answers an unknown post with a 404', async () => {
  const rows = [row(1, 1, 'ann', 'x', '2026-01-04T09:00:00Z', { cat: 4 }), row(2, 1, 'ann', 'y', '2026-01-04T09:01:00Z')]
  const forum = archiveForum(rows, () => new Date('2026-02-01'), [{ id: 4, name: 'Staff', restricted: true }])
  assert.deepEqual((await forum.categories()).map((c) => [c.id, c.restricted]), [[4, true], [3, false]])
  await assert.rejects(forum.post(99), (e) => e.status === 404)
  assert.equal((await forum.post(2)).postId, 2)
})
