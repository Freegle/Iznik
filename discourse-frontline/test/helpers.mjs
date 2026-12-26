// Stand-ins for the forum, the model and the Freegle API, and a harness that wires them to
// the real pipeline on a clock the test controls.

import assert from 'node:assert/strict'
import { existsSync, mkdtempSync, readFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { loadConfig } from '../src/config.mjs'
import { getKv, openDb, setKv } from '../src/db.mjs'
import { createPipeline } from '../src/pipeline.mjs'

export const T0 = Date.parse('2026-12-01T09:00:00Z')
export const MINUTE = 60000
export const HOUR = 3600000
export const DAY = 86400000
export const CATEGORIES = [
  { id: 5, name: 'Tech & ModTools', slug: 'tech', restricted: false },
  { id: 6, name: 'Chat', slug: 'chat', restricted: false },
  { id: 4, name: 'Staff only', slug: 'staff', restricted: true },
  { id: 9, name: 'Skipped by name', slug: 'skipped', restricted: false },
]

export function testConfig(over = {}) {
  const env = {
    FRONTLINE_BOT_USERNAME: 'helper',
    FRONTLINE_STATE_DIR: mkdtempSync(join(tmpdir(), 'frontline-')),
    FRONTLINE_SKIP_CATEGORIES: '9',
    // The tests move the clock in minutes; the default is an hour.
    FRONTLINE_SETTLE_MINUTES: '10',
    ...(over.env ?? {}),
  }
  const { env: _env, ...rest } = over
  return { ...loadConfig(env), ...rest }
}

/** A post in the shape discourse.mjs returns. `at` is minutes after T0. */
export function post(n, over = {}) {
  const { at = n, ...rest } = over
  return {
    postId: 1000 + n,
    topicId: 1,
    postNumber: n,
    replyTo: null,
    author: 'Robin_Example',
    createdAt: new Date(T0 + at * MINUTE).toISOString(),
    version: 1,
    userId: 77,
    forumStaff: false,
    postType: 1,
    hidden: false,
    topicTitle: 'Approve spinner',
    categoryId: 5,
    archetype: 'regular',
    text: 'When I click Approve on a pending message in ModTools the spinner goes round for ever and I have to reload.',
    hasImage: false,
    quotes: [],
    ...rest,
  }
}

/** The form the model returns, with the fields a test cares about overridden. */
export function form(over = {}) {
  return {
    reply: 'Sorry about that. Which community was it on, and has it happened every time since this morning?',
    answers: null,
    keep_waiting: false,
    fault: null,
    fault_post: null,
    keep_fault: false,
    kind: 'question',
    notes: 'The report does not say which community or since when.',
    sources: [],
    confidence: 'high',
    ...over,
  }
}

export const NO_REPLY = { reply: null, answers: null, keep_waiting: false, fault: null, fault_post: null, keep_fault: false, kind: 'none', notes: 'People are chatting.', sources: [], confidence: 'high' }

/** A forum holding a list of posts that a test can add to. Counts the calls it gets. */
export function fakeForum({ posts = [], categories = CATEGORIES, topics = {}, searchHits = [] } = {}) {
  const calls = { postsAfter: 0, topic: [], post: [], postsSince: [], search: [], categories: 0 }
  const forum = {
    calls,
    posts,
    topics,
    categoryList: categories,
    failNext: null,
    add(...p) {
      posts.push(...p)
    },
    async postsAfter(after) {
      calls.postsAfter++
      if (forum.failNext) {
        const e = forum.failNext
        forum.failNext = null
        throw e
      }
      return posts.filter((p) => p.postId > after).sort((a, b) => a.postId - b.postId)
    },
    async latestPostId() {
      return Math.max(0, ...posts.map((p) => p.postId))
    },
    async categories() {
      calls.categories++
      if (forum.categoryError) throw forum.categoryError
      return forum.categoryList
    },
    // A topic given by the test is served as it is (null for a topic that is gone). Any other topic
    // is made from the posts the forum holds, as the real forum would show it.
    async topic(id) {
      calls.topic.push(id)
      if (forum.topicError) throw forum.topicError
      if (id in topics) return topics[id]
      const mine = posts.filter((p) => p.topicId === id)
      if (!mine.length) return null
      return {
        topicId: id,
        title: mine[0].topicTitle,
        categoryId: mine[0].categoryId,
        archetype: 'regular',
        closed: false,
        archived: false,
        highestPostNumber: Math.max(...mine.map((p) => p.postNumber)),
        posts: mine.filter((p) => p.postType === 1 && !p.hidden).sort((a, b) => a.postNumber - b.postNumber),
        removedPostIds: mine.filter((p) => p.hidden).map((p) => p.postId),
      }
    },
    async post(id) {
      calls.post.push(id)
      const p = posts.find((x) => x.postId === id)
      if (!p) throw Object.assign(new Error(`/posts/${id}.json: HTTP 404`), { status: 404 })
      return p
    },
    async postsSince(iso, opts) {
      calls.postsSince.push({ iso, opts })
      return posts.filter((p) => Date.parse(p.createdAt) >= Date.parse(iso)).sort((a, b) => a.postId - b.postId)
    },
    async search(q) {
      calls.search.push(q)
      return searchHits
    },
  }
  return forum
}

/**
 * A model that takes the next scripted answer for each call. An entry is a form, a function
 * from the call to a form, or an Error to throw. Calls are recorded in `calls`.
 *
 * `checkScript` does the same for the fact check, recorded in `checks`. A test that leaves it out is not
 * about the check, and every reply passes.
 */
export function fakeModel(script = [], checkScript = null) {
  const calls = []
  const checks = []
  const usage = { model: 'fake', input: 100, cacheRead: 900, cacheWrite: 0, output: 50 }
  const model = {
    calls,
    script,
    checks,
    checkScript,
    // How many calls came after the script had run out. A test asserts it is zero.
    overruns: 0,
    async draft(args) {
      calls.push(args)
      const next = script.shift()
      if (next === undefined) {
        model.overruns++
        throw new Error('the model was called more often than the test expected')
      }
      if (next instanceof Error) throw next
      const f = typeof next === 'function' ? await next(args) : next
      return { form: f, usage, turns: 2 }
    },
    async check(args) {
      checks.push(args)
      if (!checkScript) return { form: { statements: [], misleading: null }, usage: null, turns: 0 }
      const next = checkScript.shift()
      if (next === undefined) {
        model.overruns++
        throw new Error('a reply was checked more often than the test expected')
      }
      if (next instanceof Error) throw next
      return { form: next, usage, turns: 2 }
    },
  }
  return model
}

/** A sink that records what it is given. `over` replaces any method. */
export function fakeSink(over = {}) {
  const sink = {
    configured: true,
    deposits: [],
    withdrawals: [],
    heartbeats: [],
    posterAnswers: new Map(),
    async deposit(payload) {
      if (sink.failDeposit) throw sink.failDeposit
      sink.deposits.push(payload)
      return { id: 500 + sink.deposits.length, state: 'Pending' }
    },
    async withdraw(topicId, reason, only) {
      sink.withdrawals.push({ topicId, reason, ...(only ? { only } : {}) })
      return { withdrawn: 1 }
    },
    async poster(userId) {
      return sink.posterAnswers.has(userId) ? sink.posterAnswers.get(userId) : false
    },
    async heartbeat(obj) {
      sink.heartbeats.push(obj)
    },
    ...over,
  }
  return sink
}

/** The real pipeline over an in-memory store, with stand-ins around it and a clock to move. */
export function harness({ posts = [], script = [], checks = null, cfg = testConfig(), forum = fakeForum({ posts }), sink = fakeSink(), live = true, log } = {}) {
  const db = openDb(':memory:')
  const model = fakeModel(script, checks)
  const logged = []
  const state = { now: T0 }
  const pipeline = createPipeline({
    db, cfg, discourse: forum, sink, model, live,
    now: () => new Date(state.now),
    log: log ?? ((l) => logged.push(l)),
  })
  return {
    db, cfg, forum, sink, model, pipeline, logged, state,
    /** Move the clock to `minutes` after T0. */
    at(minutes) {
      state.now = T0 + minutes * MINUTE
    },
    advance(ms) {
      state.now += ms
    },
    /** Mark the start so that only later posts are read. */
    start(cursor = 0) {
      setKv(db, 'cursor', cursor)
    },
    cursor: () => getKv(db, 'cursor'),
    row: (postId) => db.prepare('SELECT * FROM post WHERE post_id = ?').get(postId),
    disposition: (postId) => db.prepare('SELECT disposition FROM post WHERE post_id = ?').get(postId)?.disposition ?? null,
    suggestions: () => db.prepare('SELECT * FROM suggestion ORDER BY id').all(),
  }
}

/**
 * The shared text-rule fixture must be byte for byte the Go copy. When the Go copy is not checked
 * out this passes quietly, except in CI (`env.CI` set), where its absence is a failure.
 */
export function assertFixtureMatchesGoCopy(ours, theirs, env = process.env) {
  if (!existsSync(theirs)) {
    assert.ok(!env.CI, 'CI is set and the Go copy of the shared fixture is missing')
    return
  }
  assert.ok(readFileSync(ours).equals(readFileSync(theirs)), 'test/fixtures/reply_texts.json differs from the Go copy')
}
