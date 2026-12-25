import { test } from 'node:test'
import assert from 'node:assert/strict'
import { createDiscourse } from '../src/discourse.mjs'
import { loadConfig } from '../src/config.mjs'

const testConfig = () => loadConfig({ FRONTLINE_BOT_USERNAME: 'helper' })

const raw = (id) => ({ id, topic_id: 1, post_number: id, username: 'a', created_at: '2026-01-01T00:00:00Z', cooked: `<p>post ${id}</p>` })
const res = (status, body, headers = {}) => ({ ok: status < 400, status, json: async () => body, headers: { get: (h) => headers[h] ?? null } })

test('new posts come back oldest first, walking pages back to the cursor', async () => {
  const urls = []
  const fetchFn = async (url) => {
    urls.push(url)
    return res(200, { latest_posts: url.includes('before=106') ? [raw(105), raw(104), raw(103)] : [raw(108), raw(107), raw(106)] })
  }
  const posts = await createDiscourse(testConfig(), { fetchFn }).postsAfter(103)
  assert.deepEqual(posts.map((p) => p.postId), [104, 105, 106, 107, 108])
  assert.equal(urls.length, 2)
  assert.equal(posts[0].text, 'post 104')
})

test('a failed read is an error, never an empty list', async () => {
  const d = createDiscourse(testConfig(), { fetchFn: async () => res(500, {}) })
  await assert.rejects(d.postsAfter(1), /HTTP 500/)
  const off = createDiscourse(testConfig(), { fetchFn: async () => { throw new Error('ENOTFOUND') } })
  await assert.rejects(off.postsAfter(1), /ENOTFOUND/)
})

test('a rate limit is waited out as long as the forum asks', async () => {
  const waits = []
  let n = 0
  const fetchFn = async () => (n++ === 0 ? res(429, {}, { 'Retry-After': '7' }) : res(200, { latest_posts: [raw(5)] }))
  assert.equal(await createDiscourse(testConfig(), { fetchFn, sleep: async (ms) => waits.push(ms) }).latestPostId(), 5)
  assert.deepEqual(waits, [7000])
})

test('a rate limit whose wait is only in the body is waited out too, and a long one is capped at a minute', async () => {
  const waits = []
  let n = 0
  const answers = [res(429, { error_type: 'rate_limit', extras: { wait_seconds: 13 } }), res(429, { extras: { wait_seconds: 500 } }), res(429, {}), res(200, { latest_posts: [raw(5)] })]
  const fetchFn = async () => answers[n++]
  assert.equal(await createDiscourse(testConfig(), { fetchFn, sleep: async (ms) => waits.push(ms) }).latestPostId(), 5)
  assert.deepEqual(waits, [13000, 60000, 8000])
})

test('a post keeps its author id and whether the forum calls them staff', async () => {
  const p = { ...raw(1), user_id: 42, admin: true }
  const q = { ...raw(2), user_id: 43, staff: false }
  const fetchFn = async () => res(200, { latest_posts: [q, p] })
  const [a, b] = await createDiscourse(testConfig(), { fetchFn }).postsAfter(0)
  assert.deepEqual([a.userId, a.forumStaff, b.userId, b.forumStaff], [42, true, 43, false])
})

test('the service only ever reads: every request is a GET', async () => {
  const seen = []
  const fetchFn = async (url, init) => { seen.push(init.method ?? 'GET'); return res(200, { latest_posts: [raw(1)] }) }
  await createDiscourse(testConfig(), { fetchFn }).latestPostId()
  assert.deepEqual(seen, ['GET'])
  assert.equal(createDiscourse(testConfig(), { fetchFn }).reply, undefined)
})

test('categories mark restricted ones, and the children of restricted ones', async () => {
  const fetchFn = async (url) => {
    assert.match(url, /\/categories\.json\?include_subcategories=true$/)
    return res(200, { category_list: { categories: [
      { id: 1, name: 'Open', slug: 'open', read_restricted: false, subcategory_list: [{ id: 3, name: 'Child', slug: 'child', read_restricted: false }] },
      { id: 2, name: 'Staff', slug: 'staff', read_restricted: true, subcategory_list: [{ id: 4, name: 'Inner', slug: 'inner', read_restricted: false }] },
    ] } })
  }
  const cats = await createDiscourse(testConfig(), { fetchFn }).categories()
  assert.deepEqual(cats.map((c) => [c.id, c.restricted]), [[1, false], [3, false], [2, true], [4, true]])
})

const topicBody = (numbers, over = {}) => ({
  id: 7, title: 'Digest question', category_id: 5, archetype: 'regular', closed: false, archived: false, highest_post_number: 30,
  post_stream: { posts: numbers.map((n) => ({ id: 100 + n, topic_id: 7, post_number: n, username: 'u', user_id: 1, created_at: '2026-01-01T00:00:00Z', cooked: `<p>post ${n}</p>` })), stream: [] },
  ...over,
})

test('a long topic is the first twenty posts and the last twenty, merged and in order', async () => {
  const urls = []
  const fetchFn = async (url) => {
    urls.push(url)
    return res(200, url.endsWith('/last.json') ? topicBody([14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 27, 28, 29, 30, 11, 12, 13]) : topicBody(Array.from({ length: 20 }, (_, i) => i + 1)))
  }
  const t = await createDiscourse(testConfig(), { fetchFn }).topic(7)
  assert.deepEqual(urls.map((u) => u.replace(/^.*\/t\//, '')), ['7.json', '7/last.json'])
  assert.equal(t.posts.length, 30)
  assert.deepEqual(t.posts.map((p) => p.postNumber), Array.from({ length: 30 }, (_, i) => i + 1))
  assert.equal(t.posts[0].topicTitle, 'Digest question')
  assert.equal(t.posts[0].categoryId, 5)
  assert.equal(t.posts[0].archetype, 'regular')
  assert.deepEqual([t.title, t.categoryId, t.closed, t.archived, t.highestPostNumber], ['Digest question', 5, false, false, 30])
})

test('a short topic is one request', async () => {
  let n = 0
  const fetchFn = async () => { n++; return res(200, topicBody([1, 2, 3], { highest_post_number: 3 })) }
  assert.equal((await createDiscourse(testConfig(), { fetchFn }).topic(7)).posts.length, 3)
  assert.equal(n, 1)
})

test('a topic the forum will not show is null, a bad id is an error', async () => {
  const d = createDiscourse(testConfig(), { fetchFn: async () => res(404, {}) })
  assert.equal(await d.topic(7), null)
  const boom = createDiscourse(testConfig(), { fetchFn: async () => res(500, {}) })
  await assert.rejects(boom.topic(7), /HTTP 500/)
  for (const bad of [0, -1, 1.5, '7', '7/../x', NaN]) await assert.rejects(d.topic(bad), /positive integer/, String(bad))
})

test('search joins posts to their topics and clips the query', async () => {
  let url
  const fetchFn = async (u) => {
    url = u
    return res(200, {
      posts: [{ id: 1, username: 'a', created_at: '2026-01-02T00:00:00Z', blurb: 'the blurb', post_number: 4, topic_id: 9 }],
      topics: [{ id: 9, title: 'A topic', slug: 'a-topic', category_id: 5, archetype: 'regular', closed: false }],
    })
  }
  const out = await createDiscourse(testConfig(), { fetchFn }).search('x'.repeat(300) + ' &y')
  assert.equal(new URL(url).searchParams.get('q'), `${'x'.repeat(200)} in:regular`)
  assert.deepEqual(out, [{ topicId: 9, title: 'A topic', categoryId: 5, archetype: 'regular', postNumber: 4, author: 'a', createdAt: '2026-01-02T00:00:00Z', blurb: 'the blurb' }])
  const odd = await createDiscourse(testConfig(), { fetchFn }).search('a b&c=d')
  assert.equal(odd.length, 1)
  assert.match(url, /q=a%20b%26c%3Dd%20in%3Aregular$/)
})
