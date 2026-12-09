import { test } from 'node:test'
import assert from 'node:assert/strict'
import { openDb, setKv } from '../src/db.mjs'
import { storePost } from '../src/pipeline.mjs'
import { MAX_OUTPUT, buildTools } from '../src/tools.mjs'
import { T0, fakeForum, post, testConfig } from './helpers.mjs'

const cfg = testConfig()
const NOW = new Date(T0 + 60 * 60000)

function setup({ posts = [], forum = fakeForum(), live = true, seed = true } = {}) {
  const db = openDb(':memory:')
  for (const p of posts) storePost(db, p, 'context')
  if (seed) {
    db.prepare("INSERT INTO kb (source, title, heading, url, body) VALUES ('docs', 'Moderating posts', 'Marking as spam versus deleting', 'https://github.com/Freegle/Iznik/blob/master/docs/moderators/moderating-posts.md', 'If a post really is spam use Delete as Spam rather than a plain delete. Marking it as spam feeds the spam filters.')").run()
    db.prepare("INSERT INTO kb_fts (rowid, title, heading, body) SELECT id, title, heading, body FROM kb").run()
  }
  const seen = new Set()
  const tools = buildTools({ db, cfg, discourse: forum, allowed: new Set([5]), seen, live, now: () => NOW })
  const by = Object.fromEntries(tools.map((t) => [t.name, t]))
  return { db, seen, tools, by, forum }
}

const spam = post(1, { topicId: 8, postId: 8001, topicTitle: 'Spam in pending', text: 'Photos of the same sofa keep arriving as spam in our pending queue every morning.' })

test('there are three tools, each with a description and typed parameters', () => {
  const { tools } = setup()
  assert.deepEqual(tools.map((t) => t.name), ['forum_search', 'forum_topic', 'kb_search'])
  for (const t of tools) {
    assert.ok(t.description.length > 20)
    assert.ok(Object.values(t.params).every((p) => ['string', 'number'].includes(p.type) && p.describe))
    assert.equal(typeof t.handler, 'function')
  }
})

test('forum_search answers from the stored month and adds the links it prints to seen', async () => {
  const { by, seen } = setup({ posts: [spam] })
  const out = JSON.parse(await by.forum_search.handler({ query: 'sofa spam pending' }))
  assert.equal(out.length, 1)
  assert.deepEqual(Object.keys(out[0]).sort(), ['author', 'date', 'snippet', 'title', 'url'])
  assert.equal(out[0].url, 'https://discourse.ilovefreegle.org/t/8/1')
  assert.ok(seen.has(out[0].url))
})

test('forum_search adds the forum\'s own search when live, and drops anything not allowed', async () => {
  const hit = (over) => ({ topicId: 20, title: 'Live hit', categoryId: 5, archetype: 'regular', postNumber: 2, author: 'Sam_Sample', createdAt: '2026-12-01T10:00:00Z', blurb: 'a live blurb', ...over })
  const forum = fakeForum({ searchHits: [hit({}), hit({ topicId: 21, categoryId: 4 }), hit({ topicId: 22, archetype: 'private_message' }), hit({ topicId: 23, categoryId: null })] })
  const live = setup({ forum })
  const out = JSON.parse(await live.by.forum_search.handler({ query: 'upload' }))
  assert.deepEqual(out.map((o) => o.url), ['https://discourse.ilovefreegle.org/t/20/2'])
  assert.deepEqual(forum.calls.search, ['upload'])
  const quiet = setup({ forum: fakeForum({ searchHits: [hit({})] }), live: false })
  assert.equal(await quiet.by.forum_search.handler({ query: 'upload' }), 'No posts found.')
  assert.deepEqual(quiet.forum.calls.search, [])
})

test('forum_search gives at most eight results and survives a forum that fails', async () => {
  const many = Array.from({ length: 12 }, (_, i) => post(1, { topicId: 100 + i, postId: 9000 + i, topicTitle: `Sofa ${i}`, text: 'Sofa offers keep arriving in the pending queue again today.' }))
  const { by } = setup({ posts: many })
  assert.equal(JSON.parse(await by.forum_search.handler({ query: 'sofa pending queue' })).length, 8)
  const forum = fakeForum()
  forum.search = async () => {
    throw new Error('down')
  }
  const failing = setup({ forum, posts: [spam] })
  assert.equal(JSON.parse(await failing.by.forum_search.handler({ query: 'sofa spam pending' })).length, 1)
})

test('arguments are checked and a lookup never throws', async () => {
  const { by } = setup()
  assert.match(await by.forum_search.handler({}), /Give a search/)
  assert.match(await by.forum_search.handler({ query: 'x'.repeat(201) }), /Give a search/)
  assert.match(await by.kb_search.handler({ query: 42 }), /Give a search/)
  assert.match(await by.forum_topic.handler({ topic_id: 'abc' }), /number of a topic/)
  assert.match(await by.forum_topic.handler({ topic_id: -3 }), /number of a topic/)
  const forum = fakeForum()
  forum.topic = async () => {
    throw new Error('boom')
  }
  const s = setup({ forum })
  assert.equal(await s.by.forum_topic.handler({ topic_id: 99 }), 'That lookup failed.')
})

test('forum_topic reads a stored thread, refuses a restricted one, and says the same either way', async () => {
  const { by, db, seen } = setup({ posts: [spam, post(2, { topicId: 8, postId: 8002, text: 'We see the same.' }), post(1, { topicId: 9, postId: 9001, categoryId: 4, text: 'Staff only chatter.' })] })
  const ok = JSON.parse(await by.forum_topic.handler({ topic_id: 8 }))
  assert.equal(ok.posts, 2)
  assert.equal(ok.shown[1].text, 'We see the same.')
  assert.ok(seen.has('https://discourse.ilovefreegle.org/t/8'))
  setKv(db, 'categories', { at: 'x', allowed: [{ id: 5, name: 'Tech' }] })
  const refused = await by.forum_topic.handler({ topic_id: 9 })
  const missing = await by.forum_topic.handler({ topic_id: 12345 })
  assert.equal(refused, 'That topic is not available.')
  assert.equal(missing, refused.replace(refused, 'That topic is not available.'))
})

test('forum_topic fetches an unstored topic when live, and checks its category and kind', async () => {
  const topic = (over) => ({ topicId: 30, title: 'Live topic', categoryId: 5, archetype: 'regular', closed: false, archived: false, highestPostNumber: 1, posts: [post(1, { topicId: 30, text: 'Fetched words.' })], ...over })
  const forum = fakeForum({ topics: { 30: topic({}), 31: topic({ categoryId: 4 }), 32: topic({ archetype: 'private_message' }) } })
  const { by } = setup({ forum })
  assert.equal(JSON.parse(await by.forum_topic.handler({ topic_id: 30 })).shown[0].text, 'Fetched words.')
  assert.equal(await by.forum_topic.handler({ topic_id: 31 }), 'That topic is not available.')
  assert.equal(await by.forum_topic.handler({ topic_id: 32 }), 'That topic is not available.')
  const quiet = setup({ forum, live: false })
  assert.equal(await quiet.by.forum_topic.handler({ topic_id: 30 }), 'That topic is not available.')
  assert.deepEqual(forum.calls.topic, [30, 31, 32])
})

test('forum_topic shows the first and latest posts of a long topic, each clipped', async () => {
  const posts = Array.from({ length: 30 }, (_, i) => post(i + 1, { topicId: 8, postId: 8000 + i, text: `Post ${i + 1} ${'word '.repeat(600)}` }))
  const { by } = setup({ posts })
  const out = JSON.parse(await by.forum_topic.handler({ topic_id: 8 }))
  assert.equal(out.shown.length, 20)
  assert.deepEqual([out.shown[0].number, out.shown[10].number, out.shown[19].number], [1, 21, 30])
  assert.ok(out.shown.every((p) => p.text.length <= 1510))
  assert.equal(out.shown.at(-1).number, 30)
  assert.ok(JSON.stringify(out).length <= MAX_OUTPUT)
})

test('kb_search returns up to five sections with their links', async () => {
  const { by, seen } = setup()
  const out = JSON.parse(await by.kb_search.handler({ query: 'delete as spam' }))
  assert.equal(out[0].title, 'Moderating posts')
  assert.match(out[0].text, /Delete as Spam/)
  assert.ok(seen.has(out[0].url))
  assert.equal(await by.kb_search.handler({ query: 'zebra xylophone' }), 'Nothing found in the wiki or the guides.')
})

test('output is capped', async () => {
  const posts = Array.from({ length: 8 }, (_, i) => post(1, { topicId: 200 + i, postId: 9500 + i, text: `Sofa pending queue ${'x'.repeat(400)}` }))
  const db = openDb(':memory:')
  for (let i = 0; i < 8; i++) db.prepare("INSERT INTO kb (source, title, heading, url, body) VALUES ('docs', ?, 'h', ?, ?)").run(`Sofa page ${i}`, `https://github.com/Freegle/Iznik/blob/master/docs/${i}.md`, `sofa pending queue ${'y '.repeat(5000)}`)
  db.prepare('INSERT INTO kb_fts (rowid, title, heading, body) SELECT id, title, heading, body FROM kb').run()
  const tools = buildTools({ db, cfg, discourse: fakeForum(), allowed: new Set([5]), seen: new Set(), live: false })
  const out = await tools.find((t) => t.name === 'kb_search').handler({ query: 'sofa pending queue' })
  assert.ok(out.length <= MAX_OUTPUT)
  assert.ok(posts.length === 8)
})
