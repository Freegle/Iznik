// Only regular posts are ever kept: not a whisper, not a small action, not a hidden or deleted post.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { createDiscourse, normalisePost } from '../src/discourse.mjs'
import { prefilter } from '../src/prefilter.mjs'
import { loadConfig } from '../src/config.mjs'
import { harness, post } from './helpers.mjs'

const cfg = loadConfig({ FRONTLINE_BOT_USERNAME: 'helper' })
const allowed = new Set([5])
const run = (over, ctx = {}) => prefilter(post(1, { text: 'How do I change my email address in ModTools please?', ...over }), cfg, { allowed, ...ctx })
const res = (body) => ({ ok: true, status: 200, json: async () => body, headers: { get: () => null } })
const raw = (n, over = {}) => ({ id: 500 + n, topic_id: 1, post_number: n, username: 'a', created_at: '2026-01-01T00:00:00Z', cooked: `<p>post ${n} words</p>`, post_type: 1, ...over })

test('a post is hidden when the forum says hidden, or it was deleted by a moderator or by its author', () => {
  assert.equal(normalisePost(raw(1)).hidden, false)
  assert.equal(normalisePost(raw(1, { hidden: true })).hidden, true)
  assert.equal(normalisePost(raw(1, { deleted_at: '2026-01-02T00:00:00Z' })).hidden, true)
  assert.equal(normalisePost(raw(1, { user_deleted: true })).hidden, true)
})

test('the rules keep nothing but regular posts: whispers, small actions and hidden posts are not stored', () => {
  for (const postType of [2, 3, 4]) assert.deepEqual(run({ postType }), { store: false, why: 'not-a-regular-post' }, `type ${postType}`)
  assert.deepEqual(run({ hidden: true }), { store: false, why: 'hidden' })
  assert.deepEqual(run({}), { store: true, look: true })
  // Even the helper's own post, if it is a whisper.
  assert.equal(run({ author: 'helper', postType: 4 }).store, false)
})

test('a post with neither words nor a picture is context and costs no model call', () => {
  assert.deepEqual(run({ text: '', hasImage: false }), { store: true, look: false, why: 'empty' })
  assert.deepEqual(run({ text: '', hasImage: true }), { store: true, look: true })
})

test('a thank-you that also asks something is looked at', () => {
  for (const t of ['Thanks! Can I also turn it off?', 'Thanks, could I ask one more thing', 'Great, wondering about the app', 'Thanks, any idea why', 'Cheers, has anyone else seen this', 'Perfect, I need the link', 'Lovely, I want to try it']) {
    assert.deepEqual(run({ text: t }), { store: true, look: true }, t)
  }
  assert.equal(run({ text: 'Thanks so much, great' }).why, 'thanks')
})

test('a topic read from the forum leaves out whispers, small actions and hidden posts, and names the hidden ones', async () => {
  const body = {
    id: 1, title: 'T', category_id: 5, archetype: 'regular', highest_post_number: 5,
    post_stream: { posts: [raw(1), raw(2, { post_type: 4 }), raw(3, { post_type: 3 }), raw(4, { hidden: true }), raw(5, { user_deleted: true })] },
  }
  const t = await createDiscourse(loadConfig({}), { fetchFn: async () => res(body), sleep: async () => {} }).topic(1)
  assert.deepEqual(t.posts.map((p) => p.postNumber), [1])
  assert.deepEqual(t.removedPostIds.sort(), [504, 505])
})

test('posts since a date come back oldest first, newest pages first, stopping at the first wholly older page', async () => {
  const urls = []
  const pages = {
    '/posts.json': [raw(9, { created_at: '2026-03-09T00:00:00Z' }), raw(8, { created_at: '2026-03-08T00:00:00Z' })],
    '/posts.json?before=508': [raw(7, { created_at: '2026-03-05T00:00:00Z' }), raw(6, { created_at: '2026-02-20T00:00:00Z' })],
    '/posts.json?before=506': [raw(5, { created_at: '2026-02-10T00:00:00Z' }), raw(4, { created_at: '2026-02-09T00:00:00Z' })],
  }
  const fetchFn = async (url) => {
    const path = url.replace('https://discourse.ilovefreegle.org', '')
    urls.push(path)
    return res({ latest_posts: pages[path] ?? [] })
  }
  const posts = await createDiscourse(loadConfig({}), { fetchFn, sleep: async () => {} }).postsSince('2026-03-01T00:00:00Z')
  assert.deepEqual(posts.map((p) => p.postId), [507, 508, 509])
  assert.deepEqual(urls, ['/posts.json', '/posts.json?before=508', '/posts.json?before=506'])
})

test('posts since a date stop at the page limit', async () => {
  let n = 1000
  const fetchFn = async () => res({ latest_posts: [raw(n--, { created_at: '2026-03-09T00:00:00Z' })] })
  const posts = await createDiscourse(loadConfig({}), { fetchFn, sleep: async () => {} }).postsSince('2026-03-01T00:00:00Z', { maxPages: 3 })
  assert.equal(posts.length, 3)
})

test('a whisper in the forum is never stored by a lap, and never shown to the model through the thread', async () => {
  const h = harness({ script: [], posts: [] })
  h.start(999)
  h.forum.add(post(1), post(2, { postType: 4, text: 'Staff only: do not engage, this is a known security fault.', author: 'Dana_Teamer' }))
  await h.pipeline.lap()
  assert.deepEqual(h.db.prepare('SELECT post_number FROM post').all().map((r) => r.post_number), [1])
  assert.equal(h.db.prepare('SELECT COUNT(*) AS n FROM post_fts').get().n, 1)
})
