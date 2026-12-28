'use strict'

const { test } = require('node:test')
const assert = require('node:assert')
const { createForum, forumHeaders, parseTopic } = require('./forum')

const CATEGORIES = {
  category_list: {
    categories: [
      { id: 3, name: 'Tech', read_restricted: false, subcategory_list: [{ id: 31, name: 'App' }] },
      { id: 4, name: 'Board', read_restricted: true, subcategory_list: [{ id: 41, name: 'Papers', read_restricted: false }] },
    ],
  },
}
const post = (n, over = {}) => ({ post_number: n, username: `User_${n}`, created_at: '2026-12-25T10:00:00Z', post_type: 1, raw: `Words ${n}`, ...over })
const topicJson = (posts, over = {}) => ({ title: 'Expired posts', category_id: 3, archetype: 'regular', highest_post_number: posts.length ? posts.at(-1).post_number : 0, post_stream: { posts }, ...over })

// A forum that answers from `routes` (path without its query) and keeps what it was asked.
function forum(routes, over = {}) {
  const asked = []
  const waits = []
  const fetchFn = async (url, init) => {
    const u = new URL(url)
    asked.push({ url, path: u.pathname, headers: init.headers })
    let r = { '/categories.json': CATEGORIES, ...routes }[u.pathname]
    if (typeof r === 'function') r = r(u)
    if (r === undefined) r = { status: 404 }
    const status = r.status || 200
    return { ok: status < 300, status, json: async () => r.body || r }
  }
  const f = createForum({ env: { SUPPORT_DISCOURSE_KEY: 'k' }, fetchFn, sleep: async (ms) => waits.push(ms), ...over })
  return { ...f, asked, waits }
}

test('the key made for the helper comes first, and is sent without a name', () => {
  assert.deepEqual(forumHeaders({ SUPPORT_DISCOURSE_KEY: 'a', DISCOURSE_API_KEY: 'b' }), { 'Api-Key': 'a' })
  assert.deepEqual(forumHeaders({ DISCOURSE_API_KEY: 'b' }), { 'User-Api-Key': 'b' })
  assert.equal(forumHeaders({}), null)
})

test('a topic is named by its number or a link on the forum, and by nothing else', () => {
  assert.deepEqual(parseTopic('10398'), { topic: 10398, post: null })
  assert.deepEqual(parseTopic(10398), { topic: 10398, post: null })
  assert.deepEqual(parseTopic('https://discourse.ilovefreegle.org/t/10398/9'), { topic: 10398, post: 9 })
  assert.deepEqual(parseTopic('https://discourse.ilovefreegle.org/t/expired-posts/10398'), { topic: 10398, post: null })
  assert.deepEqual(parseTopic('https://discourse.ilovefreegle.org/t/expired-posts/10398/9?u=x'), { topic: 10398, post: 9 })
  for (const bad of ['', null, 'expired', '-1', '1/../2', 'https://evil.example/t/1', 'https://discourse.ilovefreegle.org.evil.example/t/1', 'http://discourse.ilovefreegle.org/t/1', 'https://discourse.ilovefreegle.org/admin/users/1', '../admin']) {
    assert.equal(parseTopic(bad), null, String(bad))
  }
})

test('with no key it says so, and asks the forum nothing', async () => {
  const f = forum({}, { env: {} })
  await assert.rejects(f.search('x'), /not set up/)
  assert.equal(f.asked.length, 0)
})

test('a search leaves out private messages, restricted categories, and posts whose topic is not given', async () => {
  const t = (id, over) => ({ id, title: `T${id}`, category_id: 3, archetype: 'regular', ...over })
  const p = (id) => ({ topic_id: id, post_number: 1, username: 'A', blurb: 'b'.repeat(500) })
  const f = forum({ '/search.json': { topics: [t(1), t(2, { category_id: 4 }), t(3, { category_id: 41 }), t(4, { archetype: 'private_message', category_id: null }), t(5, { category_id: 31 }), t(6, { category_id: 99 })], posts: [1, 2, 3, 4, 5, 6, 7].map(p) } })
  const r = await f.search('expired & "posts"')
  assert.deepEqual(r.topics.map((x) => [x.id, x.category]), [[1, 'Tech'], [5, 'App']])
  assert.deepEqual(r.posts.map((x) => x.topic_id), [1, 5])
  assert.equal(r.posts[0].blurb.length, 200)
  assert.match(f.asked.at(-1).url, /q=expired%20%26%20%22posts%22$/)
  assert.deepEqual(f.asked.at(-1).headers['Api-Key'], 'k')
})

test('a topic comes back as its writers typed it, without whispers, notes, hidden or deleted posts', async () => {
  const f = forum({ '/t/7.json': topicJson([post(1), post(2, { post_type: 4 }), post(3, { hidden: true }), post(4, { deleted_at: 'x' }), post(5, { user_deleted: true }), post(6, { reply_to_post_number: 1 })]) })
  const r = await f.topic('7')
  assert.deepEqual(r.posts.map((p) => [p.post_number, p.text, p.reply_to]), [[1, 'Words 1', null], [6, 'Words 6', 1]])
  assert.deepEqual([r.title, r.category, r.shown], ['Expired posts', 'Tech', 'posts 1, 6'])
  assert.match(f.asked.at(-1).url, /include_raw=true$/)
})

test('a long topic is read from the start and at the end, and says which posts are shown', async () => {
  const f = forum({ '/t/7.json': topicJson([post(1), post(2)], { highest_post_number: 60 }), '/t/7/last.json': topicJson([post(59), post(60)]) })
  const r = await f.topic(7)
  assert.equal(r.shown, 'posts 1, 2, 59, 60')
  assert.equal(r.highest_post_number, 60)
})

test('a post named in the link is what the page is read around', async () => {
  const f = forum({ '/t/7/30.json': topicJson([post(29), post(30), post(31)], { highest_post_number: 60 }) })
  const r = await f.topic('https://discourse.ilovefreegle.org/t/7/30')
  assert.equal(r.shown, 'posts 29, 30, 31')
  assert.equal(f.asked.filter((a) => a.path.startsWith('/t/')).length, 1)
})

test('when there is too much to show, the posts nearest the one asked for are kept', async () => {
  const big = (n) => post(n, { raw: 'w'.repeat(5000) })
  const f = forum({ '/t/7/30.json': topicJson(Array.from({ length: 21 }, (_, i) => big(20 + i))) })
  const r = await f.topic(7, 30)
  assert.ok(r.posts.length < 21)
  assert.ok(r.posts.some((p) => p.post_number === 30))
  assert.ok(r.posts.every((p) => Math.abs(p.post_number - 30) <= 7))
  assert.match(r.posts[0].text, /\[cut\]$/)
})

test('a topic that not everybody can read is refused in the same words as one that is not there', async () => {
  const said = async (routes) => {
    try {
      await forum(routes).topic(7)
    } catch (e) {
      return e.message
    }
  }
  const gone = await said({})
  assert.match(gone, /not there, or not every volunteer can read it/)
  assert.equal(await said({ '/t/7.json': { status: 403 } }), gone)
  assert.equal(await said({ '/t/7.json': topicJson([post(1, { raw: 'SECRET' })], { category_id: 4 }) }), gone)
  assert.equal(await said({ '/t/7.json': topicJson([post(1)], { category_id: 41 }) }), gone)
  assert.equal(await said({ '/t/7.json': topicJson([post(1)], { archetype: 'private_message', category_id: null }) }), gone)
})

test('nothing is shown when the categories cannot be read, and the list is not kept', async () => {
  let ok = false
  const f = forum({ '/categories.json': () => (ok ? CATEGORIES : { status: 500 }), '/t/7.json': topicJson([post(1)]) })
  await assert.rejects(f.topic(7), /answered 500/)
  ok = true
  assert.equal((await f.topic(7)).posts.length, 1)
  await assert.rejects(forum({ '/categories.json': {}, '/t/7.json': topicJson([post(1)]) }).topic(7), /no list of categories/)
})

test('it waits as long as a busy forum asks, up to a limit, and then gives up', async () => {
  let left = 1
  const busy = { status: 429, body: { extras: { wait_seconds: 3 } } }
  const f = forum({ '/t/7.json': () => (left-- > 0 ? busy : topicJson([post(1)])) })
  assert.equal((await f.topic(7)).posts.length, 1)
  assert.deepEqual(f.waits, [3000])
  const g = forum({ '/t/7.json': { status: 429, body: { extras: { wait_seconds: 600 } } } })
  await assert.rejects(g.topic(7), /answered 429/)
  assert.deepEqual(g.waits, [15000, 15000])
})
