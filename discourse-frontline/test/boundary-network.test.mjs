// Who may reach the network, and with what. Companion to boundary.test.mjs.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { readdirSync, readFileSync, statSync } from 'node:fs'
import { join } from 'node:path'
import { createDiscourse } from '../src/discourse.mjs'
import { testConfig } from './helpers.mjs'

const root = new URL('..', import.meta.url).pathname
const walk = (dir) => readdirSync(dir).flatMap((n) => {
  const p = join(dir, n)
  return statSync(p).isDirectory() ? walk(p) : p.endsWith('.mjs') ? [p] : []
})
const withoutComments = (src) => src.split('\n').filter((l) => !/^\s*(\/\/|\*|\/\*)/.test(l)).join('\n')
const code = [...walk(join(root, 'src')), ...walk(join(root, 'bin'))].map((p) => [p.slice(root.length), withoutComments(readFileSync(p, 'utf8'))])

test('only the forum client, the API client and the wiki reader reach the network', () => {
  const reaches = /\bfetch\s*\(|=\s*fetch\b|\bfetchFn\b|node:https?|\bundici\b|XMLHttpRequest|\bWebSocket\b|node:net\b|node:dgram/
  const names = code.filter(([, src]) => reaches.test(src)).map(([p]) => p).sort()
  // The wiki reader (kb/index.mjs) only ever GETs the one wiki address in the settings.
  assert.deepEqual(names, ['src/discourse.mjs', 'src/kb/index.mjs', 'src/sink.mjs'])
  const wiki = code.find(([p]) => p === 'src/kb/index.mjs')[1]
  assert.ok(!/method\s*:/.test(wiki), 'the wiki reader sets a request method')
})

test('every read of the forum is a GET with no body', async () => {
  const seen = []
  const fetchFn = async (url, init = {}) => {
    seen.push({ url, init })
    const body = String(url).includes('/categories.json')
      ? { category_list: { categories: [] } }
      : String(url).includes('/search.json')
        ? { posts: [], topics: [] }
        : String(url).includes('/t/')
          ? { id: 1, title: 'T', category_id: 5, archetype: 'regular', highest_post_number: 1, post_stream: { posts: [] } }
          : String(url).includes('/posts/')
            ? { id: 7, topic_id: 1, post_number: 1, username: 'a', created_at: '2026-01-01T00:00:00Z', cooked: '<p>x</p>' }
            : { latest_posts: [{ id: 7, topic_id: 1, post_number: 1, username: 'a', created_at: '2026-01-01T00:00:00Z', cooked: '<p>x</p>' }] }
    return { ok: true, status: 200, json: async () => body, headers: { get: () => null } }
  }
  const d = createDiscourse(testConfig(), { fetchFn, sleep: async () => {} })
  const calls = [
    ['postsAfter', () => d.postsAfter(6)],
    ['postsSince', () => d.postsSince('2026-06-01T00:00:00Z')],
    ['latestPostId', () => d.latestPostId()],
    ['post', () => d.post(7)],
    ['categories', () => d.categories()],
    ['topic', () => d.topic(1)],
    ['search', () => d.search('spinner')],
    ['picture', () => d.picture('/uploads/a.png')],
  ]
  for (const [name, call] of calls) {
    const before = seen.length
    await call()
    assert.ok(seen.length > before, `${name} made no request`)
  }
  // Every function the client has was called above.
  assert.deepEqual(Object.keys(d).sort(), calls.map(([n]) => n).sort())
  for (const { url, init } of seen) {
    assert.ok(!init.method || init.method === 'GET', `${url} used ${init.method}`)
    assert.equal(init.body, undefined, `${url} sent a body`)
  }
})
