// What was public when it was read may not be later: a topic is moved to a private category, a post is
// deleted or hidden, a member's details are edited out. The stored copy has to follow.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { createDiscourse } from '../src/discourse.mjs'
import { DAY, NO_REPLY, form, harness, post, testConfig } from './helpers.mjs'

const DAY_MINUTES = 24 * 60

async function settled(h, minutes) {
  h.at(minutes)
  const r = await h.pipeline.lap()
  assert.equal(h.model.overruns, 0, 'the model was called more often than the test scripted')
  return r
}
const count = (h, table) => h.db.prepare(`SELECT COUNT(*) AS n FROM ${table}`).get().n

// Post 1 has been looked at and has a suggestion waiting at Freegle. Topic 2 is background.
async function started({ extraScript = [], cfg } = {}) {
  const h = harness({ script: [form(), ...extraScript], cfg })
  h.start(999)
  h.forum.add(post(1), post(2, { topicId: 2, postNumber: 1, topicTitle: 'Budget', text: 'Thanks' }))
  await settled(h, 12)
  assert.equal(h.suggestions()[0].state, 'deposited')
  assert.equal(count(h, 'post'), 2)
  return h
}

test('a topic moved to a private category is forgotten within a day, and its suggestion is withdrawn', async () => {
  const h = await started()
  h.forum.posts[0].categoryId = 4
  await settled(h, 60)
  assert.ok(h.row(1001), 'not looked for again the same day')
  await settled(h, DAY_MINUTES + 20)
  assert.equal(h.row(1001), undefined)
  assert.ok(h.row(1002), 'the other topic is untouched')
  assert.equal(count(h, 'post_fts'), 1)
  assert.deepEqual(h.sink.withdrawals, [{ topicId: 1, reason: 'The post is no longer available', only: 'reply' }])
  assert.equal(h.suggestions()[0].state, 'withdrawn')
})

test('a deleted post and a hidden one are forgotten, and an edit replaces the old words', async () => {
  const h = await started()
  h.forum.add(
    post(3, { topicId: 3, postNumber: 1, text: 'Thanks' }), post(4, { topicId: 4, postNumber: 1, text: 'Thanks' }),
    post(5, { topicId: 5, postNumber: 1, text: 'Great, ta. Her number is on the card' })
  )
  await settled(h, 20)
  assert.equal(count(h, 'post'), 5)
  h.forum.posts.splice(h.forum.posts.findIndex((p) => p.postId === 1003), 1)
  h.forum.posts.find((p) => p.postId === 1004).hidden = true
  h.forum.posts.find((p) => p.postId === 1005).text = 'Great, ta.'
  await settled(h, DAY_MINUTES + 20)
  assert.equal(h.row(1003), undefined)
  assert.equal(h.row(1004), undefined)
  assert.equal(h.row(1005).text, 'Great, ta.')
  assert.equal(h.db.prepare("SELECT COUNT(*) AS n FROM post_fts WHERE post_fts MATCH 'card'").get().n, 0)
})

test('a suggestion that quotes a post since deleted is withdrawn, though the post it was looked at for is still there', async () => {
  const h = harness({ script: [form({ answers: 1 })] })
  h.start(999)
  h.forum.add(post(1), post(2, { author: 'Sam_Sample', text: 'Same here, it has been like that since Monday morning.' }))
  await settled(h, 14)
  assert.equal(h.suggestions()[0].post_number, 1)
  h.forum.posts.splice(0, 1)
  await settled(h, DAY_MINUTES + 20)
  assert.ok(h.row(1002))
  assert.equal(h.suggestions()[0].state, 'withdrawn')
})

test('a forum that fails or lists nothing makes nothing be forgotten, and is asked again', async () => {
  const h = await started()
  const real = h.forum.postsSince
  h.forum.postsSince = async () => { throw new Error('HTTP 502') }
  await settled(h, DAY_MINUTES + 20)
  assert.equal(count(h, 'post'), 2)
  assert.ok(h.logged.some((l) => l.event === 'recheck-failed'))
  h.forum.postsSince = async () => []
  await settled(h, DAY_MINUTES + 25)
  assert.equal(count(h, 'post'), 2)
  h.forum.postsSince = real
  h.forum.posts[0].categoryId = 4
  await settled(h, DAY_MINUTES + 30)
  assert.equal(count(h, 'post'), 1)
})

test('a listing cut short by its page limit says nothing about the posts before it', async () => {
  const h = await started()
  h.forum.postsSince = async (iso, { onCut }) => {
    onCut()
    return h.forum.posts.filter((p) => p.postId >= 1002)
  }
  await settled(h, DAY_MINUTES + 20)
  assert.ok(h.row(1001))
  assert.equal(h.sink.withdrawals.length, 0)
})

test('a category that becomes private takes its waiting suggestions with it', async () => {
  const h = await started()
  h.forum.categoryList = h.forum.categoryList.map((c) => (c.id === 5 ? { ...c, restricted: true } : c))
  await settled(h, DAY_MINUTES + 20)
  assert.equal(count(h, 'post'), 0)
  assert.equal(h.suggestions()[0].state, 'withdrawn')
  assert.equal(h.sink.withdrawals.length, 1)
})

test('a topic that is closed gets no model run, and a suggestion waiting for it is withdrawn', async () => {
  const h = await started()
  h.forum.add(post(3, { at: 20, author: 'Sam_Sample', postNumber: 2, text: 'It is still happening to me on Chrome as well.' }))
  const thread = h.forum.posts.filter((p) => p.topicId === 1)
  h.forum.topics[1] = { topicId: 1, title: 'Approve spinner', categoryId: 5, archetype: 'regular', closed: true, archived: false, posts: thread, removedPostIds: [] }
  const r = await settled(h, 40)
  assert.equal(h.model.calls.length, 1, 'only the first look')
  assert.equal(r.none, 1)
  assert.equal(h.disposition(1003), 'none')
  assert.deepEqual(h.sink.withdrawals, [{ topicId: 1, reason: 'The topic is closed', only: 'reply' }])
})

test('reading back says when its page limit stopped it, and only then', async () => {
  const page = (ids) => ({ ok: true, status: 200, json: async () => ({ latest_posts: ids.map((id) => ({ id, topic_id: 1, post_number: id, username: 'u', created_at: '2026-12-01T09:00:00.000Z', cooked: '<p>x</p>' })) }) })
  const pages = [[6, 5], [4, 3], []]
  const read = async (maxPages) => {
    let n = 0
    let cut = 0
    const posts = await createDiscourse(testConfig(), { fetchFn: async () => page(pages[n++]), sleep: async () => {} }).postsSince('2026-12-01T00:00:00.000Z', { maxPages, onCut: () => cut++ })
    return [posts.map((p) => p.postId), cut]
  }
  assert.deepEqual(await read(3), [[3, 4, 5, 6], 0])
  assert.deepEqual(await read(2), [[3, 4, 5, 6], 1])
})

test('the forum search asks for regular posts only, so a whisper cannot come back as a hit', async () => {
  let url
  const fetchFn = async (u) => {
    url = u
    return { ok: true, status: 200, json: async () => ({ posts: [], topics: [] }) }
  }
  await createDiscourse(testConfig(), { fetchFn }).search('spinner in:whispers')
  assert.equal(new URL(url).searchParams.get('q'), 'spinner in:whispers in:regular')
})

test('the daily check is not made by a replay, which has no forum to ask', async () => {
  const h = harness({ script: [NO_REPLY], live: false })
  h.start(999)
  h.forum.add(post(1))
  await settled(h, 12)
  h.advance(2 * DAY)
  await h.pipeline.lap()
  assert.equal(h.forum.calls.postsSince.length, 0)
})
