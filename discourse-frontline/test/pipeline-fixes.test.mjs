// Behaviour added after the code review: keeping a thread up to date, priming the month, choosing
// the post answered, keeping a waiting reply, closing and refusing, and what failed runs cost.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { openDb } from '../src/db.mjs'
import { rewind, storePost } from '../src/pipeline.mjs'
import { SinkError } from '../src/sink.mjs'
import { ModelFailed, ModelUnavailable } from '../src/llm/agent.mjs'
import { NO_REPLY, fakeForum, fakeSink, form, harness, post, testConfig } from './helpers.mjs'

const SUPPORT = 'support@ilovefreegle.org'

async function settled(h, minutes) {
  h.at(minutes)
  const r = await h.pipeline.lap()
  assert.equal(h.model.overruns, 0, 'the model was called more often than the test scripted')
  return r
}

// A harness that has already looked at post 1 and deposited a suggestion for it.
async function withDeposit({ sink = fakeSink(), extraScript = [], cfg } = {}) {
  const h = harness({ script: [form(), ...extraScript], sink, cfg })
  h.start(999)
  h.forum.add(post(1))
  await settled(h, 12)
  assert.equal(h.suggestions()[0].state, 'deposited')
  return h
}

test('an edited post keeps its disposition and attempts, and its search row follows the words', () => {
  const db = openDb(':memory:')
  assert.equal(storePost(db, post(1, { text: 'the wombat problem' }), 'waiting'), true)
  db.prepare('UPDATE post SET attempts = 2').run()
  assert.equal(storePost(db, post(1, { text: 'the quokka problem', version: 2, topicTitle: 'New title', categoryId: 6 }), 'context'), false)
  const row = db.prepare('SELECT * FROM post').get()
  assert.deepEqual([row.disposition, row.attempts, row.version, row.topic_title, row.category_id, row.text], ['waiting', 2, 2, 'New title', 6, 'the quokka problem'])
  const find = (w) => db.prepare('SELECT COUNT(*) AS n FROM post_fts WHERE post_fts MATCH ?').get(w).n
  assert.deepEqual([find('wombat'), find('quokka'), find('title')], [0, 1, 1])
  assert.equal(db.prepare('SELECT COUNT(*) AS n FROM post_fts').get().n, 1)
})

test('a thread is brought up to date before it is looked at: an edit reaches the model and the search row', async () => {
  const h = harness({ script: [form()] })
  h.start(999)
  h.forum.add(post(1, { text: 'The spinner never stops on the pending page.' }))
  await settled(h, 2)
  h.forum.posts[0].text = 'Actually the quokka screen freezes on Approve.'
  h.forum.posts[0].version = 2
  await settled(h, 14)
  assert.match(h.model.calls[0].user, /quokka screen/)
  assert.doesNotMatch(h.model.calls[0].user, /spinner never stops/)
  assert.equal(h.row(1001).version, 2)
  assert.equal(h.row(1001).disposition, 'suggested')
  assert.equal(h.db.prepare("SELECT COUNT(*) AS n FROM post_fts WHERE post_fts MATCH 'quokka'").get().n, 1)
})

test('a post the forum has not been read yet is left for the read step, not stored as context', async () => {
  const h = harness({ script: [form(), NO_REPLY], cfg: testConfig({ maxPostsPerLap: 1 }) })
  h.start(999)
  h.forum.add(post(1), post(2, { at: 2 }))
  // Only post 1 is read this lap. Post 2 is in the forum but the cursor has not passed it, so
  // bringing the thread up to date must leave it for the read step.
  const r = await settled(h, 14)
  assert.equal(r.looked, 1)
  assert.equal(h.row(1002), undefined, 'post 2 was stored by the refresh')
  assert.equal(h.cursor(), 1001)
  await settled(h, 30)
  assert.equal(h.disposition(1002), 'none', 'the read step took it and it was looked at')
})

test('a topic that is gone is forgotten, its open suggestion is withdrawn, and the model is not asked', async () => {
  const h = await withDeposit()
  h.forum.add(post(2, { at: 20 }))
  await settled(h, 22)
  h.forum.topics[1] = null
  const r = await settled(h, 40)
  assert.equal(r.removed, 1)
  assert.equal(h.model.calls.length, 1)
  assert.equal(h.db.prepare('SELECT COUNT(*) AS n FROM post').get().n, 0)
  assert.equal(h.db.prepare('SELECT COUNT(*) AS n FROM post_fts').get().n, 0)
  assert.equal(h.sink.withdrawals.length, 1)
  assert.equal(h.suggestions()[0].state, 'withdrawn')
})

test('a topic that is no longer regular or readable is forgotten too', async () => {
  for (const bad of [{ archetype: 'private_message' }, { categoryId: 4 }]) {
    const h = harness({ script: [] })
    h.start(999)
    h.forum.add(post(1))
    await settled(h, 2)
    h.forum.topics[1] = { topicId: 1, title: 'T', categoryId: 5, archetype: 'regular', posts: [post(1)], removedPostIds: [], ...bad }
    const r = await settled(h, 14)
    assert.equal(r.removed, 1, JSON.stringify(bad))
    assert.equal(h.db.prepare('SELECT COUNT(*) AS n FROM post').get().n, 0)
  }
})

test('a post the forum no longer shows is settled by asking for it: gone or hidden is forgotten, still there is looked at', async () => {
  const window = (posts, removedPostIds = []) => ({ topicId: 1, title: 'T', categoryId: 5, archetype: 'regular', posts, removedPostIds })
  // Outside the window the forum returned, but still there.
  let h = harness({ script: [form()] })
  h.start(999)
  h.forum.add(post(1))
  await settled(h, 2)
  h.forum.topics[1] = window([post(5)])
  await settled(h, 14)
  assert.deepEqual(h.forum.calls.post, [1001])
  assert.equal(h.disposition(1001), 'suggested')
  // The forum answers 404.
  h = harness({ script: [] })
  h.start(999)
  h.forum.add(post(1))
  await settled(h, 2)
  h.forum.posts.length = 0
  h.forum.topics[1] = window([])
  const r = await settled(h, 14)
  assert.equal(r.removed, 1)
  assert.equal(h.row(1001), undefined)
  // The forum shows it as hidden.
  h = harness({ script: [] })
  h.start(999)
  h.forum.add(post(1))
  await settled(h, 2)
  h.forum.posts[0].hidden = true
  h.forum.topics[1] = window([])
  await settled(h, 14)
  assert.equal(h.row(1001), undefined)
})

test('a stored post that the forum now lists as hidden is forgotten', async () => {
  const h = harness({ script: [form()] })
  h.start(999)
  h.forum.add(post(1), post(2, { at: 3 }))
  await settled(h, 5)
  h.forum.posts[0].hidden = true
  await settled(h, 20)
  assert.equal(h.row(1001), undefined)
  assert.equal(h.db.prepare('SELECT COUNT(*) AS n FROM post_fts').get().n, 1)
})

test('a forum that cannot be reached for a thread costs an attempt and the lap goes on', async () => {
  const h = harness({ script: [] })
  h.start(999)
  h.forum.add(post(1))
  await settled(h, 2)
  h.forum.topicError = new Error('HTTP 502')
  for (const m of [14, 20, 26]) await settled(h, m)
  assert.equal(h.disposition(1001), 'error')
  assert.equal(h.model.calls.length, 0)
})

test('the first lap reads back the month as context: the helper\'s posts as its own, nothing restricted or hidden, nothing looked at', async () => {
  const h = harness({
    posts: [
      post(1, { at: -45 * 24 * 60, text: 'Far too old to keep.' }),
      post(2, { categoryId: 4, text: 'Staff only talk about a member.' }),
      post(3, { postType: 4, text: 'A whisper.' }),
      post(4, { author: 'helper', text: 'I may be wrong, but check Settings.', at: -60 }),
      post(5, { at: -30, text: 'Does anyone know how to change the community email address?' }),
      post(6, { hidden: true, text: 'Deleted.' }),
    ],
  })
  const r = await h.pipeline.lap()
  assert.equal(r.first, true)
  assert.equal(h.cursor(), 1006)
  assert.deepEqual(h.db.prepare('SELECT post_number, disposition FROM post ORDER BY post_number').all().map((x) => [x.post_number, x.disposition]), [[4, 'own'], [5, 'context']])
  assert.equal(h.forum.calls.postsSince[0].opts.maxPages, 100)
  assert.equal(h.model.calls.length, 0)
  // The month was read once: the next lap reads from the cursor.
  const again = await settled(h, 5)
  assert.equal(again.first, undefined)
  assert.equal(again.read, 0)
})

test('on a first lap with nothing in the month the cursor starts at the newest post anyway', async () => {
  const h = harness({ posts: [post(1, { at: -45 * 24 * 60 })] })
  await h.pipeline.lap()
  assert.equal(h.cursor(), 1001)
  assert.equal(h.db.prepare('SELECT COUNT(*) AS n FROM post').get().n, 0)
})

test('the model chooses the post it answers: quote, writer, excerpt and post number come from that post', async () => {
  const h = harness({
    script: [form({ answers: 1, reply: 'I may have this wrong, but the community settings page lists the email address.', kind: 'answer' })],
    cfg: testConfig(),
  })
  h.start(999)
  h.forum.add(post(1, { author: 'Ann_Asker', text: 'How do I change the community email address in ModTools?' }), post(2, { at: 2, author: 'Bob_Other', text: 'Same question here, I would like to know too.' }))
  await settled(h, 14)
  const d = h.sink.deposits[0]
  assert.deepEqual([d.postid, d.postnumber, d.lastpostnumber, d.author], [1002, 1, 2, 'Ann_Asker'])
  assert.match(d.quote, /change the community email/)
  assert.match(d.excerpt, /change the community email/)
  assert.equal(h.suggestions()[0].post_number, 1)
})

test('an answer that names the helper\'s own post, a post that is not there, or the post looked at falls back to the post looked at', async () => {
  for (const answers of [2, 99, 3, 0, -1, 1.5]) {
    const h = harness({ script: [form({ answers })] })
    h.start(999)
    h.forum.add(post(1, { text: 'First question about the spinner.' }), post(2, { author: 'helper', at: 1, text: 'Which community was it on, please?' }), post(3, { at: 2, author: 'Sam_Sample', text: 'It was on Test Freegle, since this morning.' }))
    await settled(h, 14)
    const d = h.sink.deposits[0]
    assert.deepEqual([d.postnumber, d.author], [3, 'Sam_Sample'], `answers ${answers}`)
  }
})

test('when the post answered is by someone on the support side, the mailbox stays out of the reply', async () => {
  const h = harness({
    script: [form({ answers: 1, reply: `Please email ${SUPPORT} with the details.`, kind: 'escalate' })],
    cfg: testConfig({ team: ['dana_teamer'] }),
  })
  h.start(999)
  h.forum.add(post(1, { author: 'Dana_Teamer', text: 'Which member is affected, does anyone know?' }), post(2, { at: 2, author: 'Sam_Sample', text: 'It is one of mine, but I cannot say which.' }))
  await settled(h, 14)
  assert.equal(h.disposition(1002), 'dropped:support-to-insider')
  assert.equal(h.sink.deposits.length, 0)
})

test('when the looked-at writer is on the support side and the post answered is not, the rule still applies', async () => {
  const h = harness({
    script: [form({ answers: 1, reply: `Please email ${SUPPORT} with the details.`, kind: 'escalate' })],
    cfg: testConfig({ team: ['dana_teamer'] }),
  })
  h.start(999)
  h.forum.add(post(1, { author: 'Sam_Sample', text: 'Which member is affected, does anyone know?' }), post(2, { at: 2, author: 'Dana_Teamer', text: 'It is one of mine, but I cannot say which.' }))
  await settled(h, 14)
  assert.equal(h.disposition(1002), 'dropped:support-to-insider')
})

test('an open suggestion is shown to the model, marked, with the post it answers', async () => {
  const h = await withDeposit({ extraScript: [NO_REPLY] })
  h.forum.add(post(2, { at: 20, author: 'Sam_Sample', text: 'Same here on Chrome as well today.' }))
  await settled(h, 32)
  const user = h.model.calls[1].user
  assert.match(user, /A reply is already waiting for a volunteer to send, answering post 1:/)
  assert.match(user, /<<waiting reply [0-9a-f]+>>\n@ Robin_Example Sorry about that\. Which community/)
  assert.doesNotMatch(h.model.calls[0].user, /already waiting/)
})

test('reply null with keep_waiting keeps the waiting reply and raises its last post number', async () => {
  const h = await withDeposit({ extraScript: [{ ...NO_REPLY, keep_waiting: true }] })
  h.forum.add(post(2, { at: 20, author: 'Sam_Sample', text: 'Same here on Chrome as well today.' }))
  await settled(h, 32)
  assert.equal(h.sink.withdrawals.length, 0)
  // The deposit, the unchanged re-deposit before the look, and the one that raises the last post number.
  assert.equal(h.sink.deposits.length, 3)
  assert.equal(h.sink.deposits[1].lastpostnumber, 1)
  assert.equal(h.sink.deposits[2].lastpostnumber, 2)
  assert.equal(h.sink.deposits[2].postid, 1001)
  const [s] = h.suggestions()
  assert.deepEqual([s.state, s.last_post_number, JSON.parse(s.payload).lastpostnumber], ['deposited', 2, 2])
  assert.equal(h.disposition(1002), 'none')
})

test('reply null with keep_waiting false withdraws the waiting reply', async () => {
  const h = await withDeposit({ extraScript: [NO_REPLY] })
  h.forum.add(post(2, { at: 20, author: 'Sam_Sample', text: 'Same here on Chrome as well today.' }))
  await settled(h, 32)
  assert.equal(h.sink.withdrawals.length, 1)
  assert.equal(h.suggestions()[0].state, 'withdrawn')
})

test('keep_waiting means nothing when no reply is waiting', async () => {
  const h = harness({ script: [{ ...NO_REPLY, keep_waiting: true }] })
  h.start(999)
  h.forum.add(post(1))
  await settled(h, 12)
  assert.equal(h.sink.deposits.length, 0)
  assert.equal(h.sink.withdrawals.length, 0)
  assert.equal(h.suggestions().length, 0)
})

test('a new reply replaces the waiting one, and keep_waiting is ignored beside it', async () => {
  const h = await withDeposit({ extraScript: [form({ keep_waiting: true, reply: 'Thanks. Does it also happen in the app?' })] })
  h.forum.add(post(2, { at: 20, author: 'Sam_Sample', text: 'Same here on Chrome as well today.' }))
  await settled(h, 32)
  assert.deepEqual(h.suggestions().map((s) => s.state), ['replaced', 'deposited'])
})

test('a suggestion kept waiting while the API is down stays as it was, and is not lost', async () => {
  const sink = fakeSink()
  const h = await withDeposit({ sink, extraScript: [{ ...NO_REPLY, keep_waiting: true }] })
  sink.failDeposit = new SinkError('/forumreply: HTTP 503', 503)
  h.forum.add(post(2, { at: 20, author: 'Sam_Sample', text: 'Same here on Chrome as well today.' }))
  await settled(h, 32)
  assert.equal(h.suggestions()[0].state, 'deposited')
  assert.equal(JSON.parse(h.suggestions()[0].payload).lastpostnumber, 2)
})

test('a thank-you in a topic with a reply waiting is looked at, since it may answer that reply', async () => {
  const h = await withDeposit()
  h.forum.add(post(2, { at: 20, author: 'Sam_Sample', text: 'Thanks, will do' }))
  await settled(h, 22)
  assert.equal(h.disposition(1002), 'waiting')
})

function failingWithdraw(sink) {
  const original = sink.withdraw
  sink.withdraw = async (topicId, reason) => {
    if (sink.failWithdraw) throw new SinkError('/forumreply/withdraw: HTTP 502', 502)
    return original(topicId, reason)
  }
  return sink
}

test('a withdrawal that cannot be made goes to closing with its reason, and each lap tries again until it works', async () => {
  const sink = failingWithdraw(fakeSink())
  const h = await withDeposit({ sink })
  sink.failWithdraw = true
  h.forum.add(post(2, { at: 20, author: 'helper', text: 'Posted by a volunteer from the earlier suggestion.' }))
  await settled(h, 22)
  const [s] = h.suggestions()
  assert.deepEqual([s.state, s.reason], ['closing', 'The helper account posted in the topic'])
  await settled(h, 30)
  assert.equal(h.suggestions()[0].state, 'closing', 'still down')
  sink.failWithdraw = false
  await settled(h, 40)
  assert.equal(h.suggestions()[0].state, 'withdrawn')
  assert.deepEqual(sink.withdrawals, [{ topicId: 1, reason: 'The helper account posted in the topic' }])
})

test('with no API configured a deposited suggestion that must close waits as closing', async () => {
  const sink = fakeSink()
  const h = await withDeposit({ sink })
  sink.configured = false
  h.forum.add(post(2, { at: 20, author: 'helper', text: 'Posted by a volunteer.' }))
  await settled(h, 22)
  assert.equal(h.suggestions()[0].state, 'closing')
  sink.configured = true
  await settled(h, 30)
  assert.equal(h.suggestions()[0].state, 'withdrawn')
})

test('a new suggestion that reaches the API takes the place of one that was waiting to be closed', async () => {
  const sink = failingWithdraw(fakeSink())
  const h = await withDeposit({ sink, extraScript: [form({ reply: 'Does it happen in the app too, or only on the website?' })] })
  sink.failWithdraw = true
  h.forum.add(post(2, { at: 20, author: 'Sam_Sample', text: 'Still a problem, it is happening again this evening.' }))
  // The model is asked, writes a new reply, and the old one is replaced at the API by the deposit.
  await settled(h, 32)
  assert.deepEqual(h.suggestions().map((s) => s.state), ['replaced', 'deposited'])
  sink.failWithdraw = false
  await settled(h, 40)
  assert.equal(sink.withdrawals.length, 0, 'the newer suggestion must not be withdrawn by the retry')
})

test('a lap closes open suggestions in any topic where the helper has posted since they were written', async () => {
  const h = await withDeposit()
  // A helper post that was stored without closing anything (for instance by an earlier version).
  storePost(h.db, post(2, { author: 'helper', at: 20 }), 'own')
  await settled(h, 30)
  assert.equal(h.suggestions()[0].state, 'withdrawn')
  assert.equal(h.sink.withdrawals.length, 1)
})

test('a refusal that will never change marks the suggestion refused, with the reason, and it is not retried', async () => {
  const sink = fakeSink()
  let calls = 0
  sink.deposit = async () => {
    calls++
    throw new SinkError('/forumreply: HTTP 422', 422)
  }
  const h = harness({ script: [form()], sink })
  h.start(999)
  h.forum.add(post(1))
  const r = await settled(h, 12)
  assert.equal(r.refused, 1)
  const [s] = h.suggestions()
  assert.deepEqual([s.state, s.reason], ['refused', '/forumreply: HTTP 422'])
  assert.ok(h.logged.some((l) => l.event === 'deposit-refused' && l.status === 422))
  await settled(h, 20)
  await settled(h, 30)
  assert.equal(calls, 1)
})

test('an answer that may change keeps the suggestion held: a transport fault, too slow, too many, or a server error', async () => {
  for (const status of [0, 408, 429, 500, 503]) {
    const sink = fakeSink()
    sink.deposit = async () => {
      throw new SinkError('/forumreply: trouble', status)
    }
    const h = harness({ script: [form()], sink })
    h.start(999)
    h.forum.add(post(1))
    await settled(h, 12)
    assert.equal(h.suggestions()[0].state, 'held', `status ${status}`)
  }
})

// Two topics, each with a held suggestion, deposited by the next lap.
async function twoHeld(answers) {
  const sink = fakeSink()
  const queue = [...answers]
  sink.deposit = async (payload) => {
    sink.attempted = [...(sink.attempted ?? []), payload.topicid]
    const next = queue.shift()
    if (next instanceof Error) throw next
    sink.deposits.push(payload)
    return { id: 700 + sink.deposits.length, state: 'Pending' }
  }
  const h = harness({ script: [form(), form()], sink })
  h.start(999)
  h.forum.add(post(1), post(11, { topicId: 2, postNumber: 1, topicTitle: 'Another topic' }))
  const down = new SinkError('/forumreply: HTTP 503', 503)
  queue.unshift(down, down)
  await settled(h, 25)
  assert.deepEqual(h.suggestions().map((s) => s.state), ['held', 'held'])
  sink.attempted = []
  return { h, sink }
}

test('retrying held suggestions carries on past a refused one', async () => {
  const { h, sink } = await twoHeld([new SinkError('/forumreply: HTTP 400', 400), undefined])
  const r = await settled(h, 30)
  assert.deepEqual(h.suggestions().map((s) => s.state), ['refused', 'deposited'])
  assert.deepEqual(sink.attempted, [1, 2])
  assert.equal(r.deposited, 1)
  assert.equal(r.refused, 1)
})

test('retrying held suggestions stops at the first transport error, too slow, too many or server error', async () => {
  for (const status of [0, 408, 429, 502]) {
    const { h, sink } = await twoHeld([new SinkError('/forumreply: trouble', status)])
    await settled(h, 30)
    assert.deepEqual(sink.attempted, [1], `status ${status}`)
    assert.deepEqual(h.suggestions().map((s) => s.state), ['held', 'held'])
  }
})

test('a run that failed still counts towards the day\'s tokens, so the limit holds', async () => {
  const spent = { model: 'fake', input: 700, cacheRead: 200, cacheWrite: 0, output: 100 }
  const h = harness({ script: [new ModelFailed('error_max_turns', { usage: spent, turns: 16 })], cfg: testConfig({ maxTokensPerDay: 1000 }) })
  h.start(999)
  h.forum.add(post(1))
  await settled(h, 12)
  const u = h.db.prepare('SELECT * FROM usage').all()
  assert.equal(u.length, 1)
  assert.deepEqual([u[0].input_tokens, u[0].cache_read, u[0].output_tokens, u[0].turns], [700, 200, 100, 16])
  const r = await settled(h, 20)
  assert.equal(r.stopped, 'token-cap')
  assert.equal(h.model.calls.length, 1)
})

test('a run lost to an overloaded model counts its tokens too, so trying again every lap cannot run past the limit', async () => {
  const spent = { model: 'fake', input: 700, cacheRead: 200, cacheWrite: 0, output: 100 }
  const h = harness({ script: [new ModelUnavailable('529 overloaded', { usage: spent, turns: 9 })], cfg: testConfig({ maxTokensPerDay: 1000 }) })
  h.start(999)
  h.forum.add(post(1))
  assert.equal((await settled(h, 12)).stopped, 'model-unavailable')
  assert.equal(h.row(1001).attempts, 0)
  assert.equal((await settled(h, 20)).stopped, 'token-cap')
  assert.equal(h.model.calls.length, 1)
})

test('a run that failed without a usage report records nothing', async () => {
  const h = harness({ script: [new ModelFailed('the run took too long')] })
  h.start(999)
  h.forum.add(post(1))
  await settled(h, 12)
  assert.equal(h.db.prepare('SELECT COUNT(*) AS n FROM usage').get().n, 0)
  assert.equal(h.row(1001).attempts, 1)
})

test('a fake forum with its own thread still works when it names the topic', async () => {
  const forum = fakeForum({ posts: [] })
  assert.equal(await forum.topic(42), null)
})

test('moving the cursor back makes posts that were only background be read again, and looked at', async () => {
  const h = harness({ script: [NO_REPLY] })
  // The first lap keeps the month as background and looks at none of it.
  h.forum.add(post(1))
  const first = await h.pipeline.lap()
  assert.equal(first.first, true)
  assert.equal(h.db.prepare('SELECT disposition FROM post WHERE post_id = 1001').get().disposition, 'context')
  // Without a rewind a later lap has nothing to do with it.
  h.at(30)
  assert.equal((await h.pipeline.lap()).looked, 0)
  rewind(h.db, 1000)
  assert.equal(h.db.prepare('SELECT COUNT(*) AS n FROM post').get().n, 0)
  h.at(60)
  const again = await h.pipeline.lap()
  assert.equal(again.looked, 1)
  assert.equal(h.model.calls.length, 1)
})
