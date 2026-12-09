import { test } from 'node:test'
import assert from 'node:assert/strict'
import { openDb, setKv } from '../src/db.mjs'
import { buildContext } from '../src/context.mjs'
import { storePost } from '../src/pipeline.mjs'
import { DAY, T0, post, testConfig } from './helpers.mjs'

const cfg = testConfig({ team: ['dana_teamer'] })
const NOW = T0 + 40 * 60000

function store(posts) {
  const db = openDb(':memory:')
  setKv(db, 'categories', { at: new Date(T0).toISOString(), allowed: [{ id: 5, name: 'Tech & ModTools' }] })
  for (const [p, d] of posts) storePost(db, p, d ?? 'context')
  return db
}
const ctx = (db, p, insider = false) => buildContext({ db, cfg, post: p, insider, now: NOW })

test('the thread is the whole stored thread, oldest first, with each post\'s role', () => {
  const asked = post(1)
  const db = store([
    [asked], [post(2, { author: 'Dana_Teamer', text: 'It may be a cache problem.' })], [post(3, { author: 'Helper', text: 'Which community was it on?' }), 'own'],
    [post(4, { author: 'Sam_Sample', text: 'I see it too.', postId: 1004 })], [post(5, { text: 'It is Norwich.' })],
  ])
  const c = ctx(db, post(5, { text: 'It is Norwich.' }))
  assert.deepEqual(c.thread.map((t) => [t.postNumber, t.role]), [[1, 'writer'], [2, 'team'], [3, 'helper'], [4, 'other'], [5, 'writer']])
  assert.equal(c.helperReplies, 1)
  assert.equal(c.category, 'Tech & ModTools')
  assert.equal(c.authorInsider, false)
  assert.equal(c.supportAddress, 'support@ilovefreegle.org')
})

test('a long thread shows the first post and the last fourteen, each clipped', () => {
  const rows = Array.from({ length: 30 }, (_, i) => [post(i + 1, { text: `Post number ${i + 1}. ${'word '.repeat(400)}` })])
  const db = store(rows)
  const c = ctx(db, post(30))
  assert.equal(c.thread.length, 15)
  assert.deepEqual([c.thread[0].postNumber, c.thread[1].postNumber, c.thread.at(-1).postNumber], [1, 17, 30])
  assert.ok(c.thread.every((t) => t.text.length <= 1210))
})

test('related posts come from other topics in the last month and share the post\'s words', () => {
  const db = store([
    [post(1, { topicId: 2, postId: 2001, topicTitle: 'Photo upload slow', text: 'Photos take ages to upload on the website since Tuesday and the spinner never ends.' })],
    [post(1, { topicId: 3, postId: 3001, topicTitle: 'Old upload thread', text: 'Photos take ages to upload on the website since Tuesday, spinner forever.', at: -40 * 24 * 60 })],
    [post(1, { topicId: 4, postId: 4001, topicTitle: 'Litter pick', text: 'Thirty people came to the litter pick and the tea ran out quickly.' })],
    [post(1, { topicId: 1, postId: 1001, topicTitle: 'Photo upload in this topic', text: 'Photos take ages to upload on the website, the spinner never ends.' })],
  ])
  const here = post(2, { topicId: 1, postId: 1002, topicTitle: 'Slow photos', text: 'Photos take ages to upload on the website, the spinner never ends for me.' })
  const c = ctx(db, here)
  assert.deepEqual(c.related.map((r) => r.topicId), [2])
  assert.match(c.related[0].url, /\/t\/2\/1$/)
  assert.ok(c.related[0].snippet.length <= 305)
})

test('the recent list holds other topics active in the last month, newest first, at most forty', () => {
  const rows = Array.from({ length: 45 }, (_, i) => [post(1, { topicId: 100 + i, postId: 5000 + i, topicTitle: `Topic ${i}`, at: i })])
  rows.push([post(1, { topicId: 7, postId: 7001, topicTitle: 'Ancient', at: -45 * 24 * 60 })])
  rows.push([post(1, { topicId: 1, postId: 1001 })])
  const db = store(rows)
  const c = ctx(db, post(1))
  assert.equal(c.recent.length, 40)
  assert.equal(c.recent[0].topicId, 144)
  assert.ok(!c.recent.some((r) => r.topicId === 1 || r.topicId === 7))
  assert.equal(c.recent[0].category, 'Tech & ModTools')
  assert.match(c.recent[0].url, /\/t\/144$/)
})

test('a known insider among the others is a team member, and the insider flag is passed through', () => {
  const db = store([[post(1, { author: 'Kit_Nobody', userId: 55 })], [post(2, { author: 'Lee_Other', userId: 56 })]])
  setKv(db, 'poster:55', { insider: true, at: new Date(NOW).toISOString() })
  const c = ctx(db, post(2, { author: 'Lee_Other', userId: 56 }), true)
  assert.deepEqual(c.thread.map((t) => t.role), ['team', 'writer'])
  assert.equal(c.authorInsider, true)
})

test('the stored month is all the context there is: an empty store gives an empty context', () => {
  const c = ctx(store([]), post(1))
  assert.deepEqual([c.thread, c.related, c.recent, c.helperReplies], [[], [], [], 0])
  assert.equal(new Date(c.now).getTime(), NOW)
  assert.ok(DAY > 0)
})
