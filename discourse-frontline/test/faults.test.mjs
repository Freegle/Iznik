// A fault reported on the forum is raised in ModTools as a private card: a question for the AI Support
// Helper, never a reply. It has a place of its own beside a suggested reply for the same thread.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { OUTPUT_SCHEMA, SYSTEM, buildUserMessage, checkForm } from '../src/llm/prompt.mjs'
import { openDb } from '../src/db.mjs'
import { ModelUnavailable } from '../src/llm/agent.mjs'
import { NO_REPLY, fakeSink, form, harness, post } from './helpers.mjs'

const ASK = 'Approving a pending post on ModTools leaves the spinner going for ever, reported by Robin_Example on Chrome. What do the logs show for that moderator?'
const fault = (over = {}) => ({ ...NO_REPLY, notes: 'A clear fault nobody has taken up.', fault: ASK, ...over })

async function settled(h, minutes) {
  h.at(minutes)
  const r = await h.pipeline.lap()
  assert.equal(h.model.overruns, 0, 'the model was called more often than the test scripted')
  return r
}
function started(script, sink = fakeSink()) {
  const h = harness({ script, sink })
  h.start(999)
  h.forum.add(post(1))
  return h
}
const states = (h) => h.suggestions().map((s) => [s.kind, s.state])

test('a fault with no reply is deposited as a fault card that carries the question and quotes nothing', async () => {
  const h = started([fault()])
  const r = await settled(h, 12)
  assert.equal(r.faults, 1)
  assert.equal(r.suggested, 0)
  assert.equal(h.sink.deposits.length, 1)
  const d = h.sink.deposits[0]
  assert.deepEqual([d.kind, d.suggestion, d.quote, d.postid, d.postnumber, d.author], ['Fault', ASK, '', 1001, 1, 'Robin_Example'])
  assert.match(d.notes, /clear fault/)
  assert.equal(h.disposition(1001), 'suggested')
})

test('a reply and a fault from one look are two cards, and neither replaces the other', async () => {
  const h = started([form({ fault: ASK })])
  await settled(h, 12)
  assert.deepEqual(h.sink.deposits.map((d) => d.kind).sort(), ['Fault', 'Question'])
  assert.deepEqual(states(h).sort(), [['Fault', 'deposited'], ['Question', 'deposited']])
})

test('a later reply in the thread leaves a waiting fault alone when the model keeps it', async () => {
  const h = started([fault(), form({ keep_fault: true })])
  await settled(h, 12)
  h.forum.add(post(2, { at: 20, author: 'Sam_Sample', text: 'How do I see which posts are pending?' }))
  await settled(h, 40)
  assert.deepEqual(states(h), [['Fault', 'deposited'], ['Question', 'deposited']])
  assert.equal(h.sink.withdrawals.length, 0)
  assert.equal(h.sink.deposits.filter((d) => d.kind === 'Fault').at(-1).lastpostnumber, 2, 'the kept fault knows about the newer post')
})

test('a fault that no longer needs looking into is taken back, and the waiting reply stays', async () => {
  const h = started([form({ fault: ASK }), { ...NO_REPLY, keep_waiting: true, keep_fault: false }])
  await settled(h, 12)
  h.forum.add(post(2, { at: 20, author: 'Sam_Sample', text: 'I have passed this to the Geeks and they are on it now.' }))
  await settled(h, 40)
  assert.deepEqual(h.sink.withdrawals, [{ topicId: 1, reason: 'It no longer needs looking into', only: 'fault' }])
  assert.deepEqual(states(h).sort(), [['Fault', 'withdrawn'], ['Question', 'deposited']])
})

test('a reply that is no longer needed is taken back, and the waiting fault stays', async () => {
  const h = started([form({ fault: ASK }), { ...NO_REPLY, keep_waiting: false, keep_fault: true }])
  await settled(h, 12)
  h.forum.add(post(2, { at: 20, author: 'Sam_Sample', text: 'It was Norwich, and it has done it all morning.' }))
  await settled(h, 40)
  assert.deepEqual(h.sink.withdrawals.map((w) => w.only), ['reply'])
  assert.deepEqual(states(h).sort(), [['Fault', 'deposited'], ['Question', 'withdrawn']])
})

test('the helper account posting in a topic ends the waiting reply and not the fault', async () => {
  const h = started([form({ fault: ASK })])
  await settled(h, 12)
  h.forum.add(post(2, { at: 20, author: 'helper', text: 'Which community was it on?' }))
  await settled(h, 40)
  assert.deepEqual(states(h).sort(), [['Fault', 'deposited'], ['Question', 'withdrawn']])
})

test('a topic that is gone takes both cards with it', async () => {
  const h = started([form({ fault: ASK })])
  await settled(h, 12)
  h.forum.add(post(2, { at: 20, text: 'It is still doing it on every post I try.' }))
  await settled(h, 22)
  h.forum.topics[1] = null
  await settled(h, 40)
  assert.deepEqual(h.suggestions().map((s) => s.state), ['withdrawn', 'withdrawn'])
})

test('the fault names the post that reports it, not the post that was looked at', async () => {
  const h = started([fault({ fault_post: 1 })])
  h.forum.add(post(2, { at: 2, author: 'Sam_Sample', userId: 78, text: 'Me too, since this morning.' }))
  await settled(h, 14)
  const d = h.sink.deposits[0]
  assert.deepEqual([d.postid, d.postnumber, d.author, d.authorforumid], [1002, 1, 'Robin_Example', 77])
})

test('a question for the AI Support Helper that breaks the text rules is not raised, and the reply still is', async () => {
  const h = started([form({ fault: 'Look at http://evil.example/x and say what is there.' })])
  const r = await settled(h, 12)
  assert.equal(r.faults, 0)
  assert.deepEqual(h.sink.deposits.map((d) => d.kind), ['Question'])
  assert.ok(h.logged.some((l) => l.event === 'fault-dropped' && l.why === 'link-not-allowed'))
})

test('a fault a volunteer has dealt with is shown to the model as settled, and is not shown as waiting', async () => {
  const sink = fakeSink()
  const h = started([fault(), NO_REPLY], sink)
  await settled(h, 12)
  sink.deposit = async () => ({ id: 501, state: 'Done' })
  h.forum.add(post(2, { at: 20, author: 'Sam_Sample', text: 'Mine has started doing the same thing now.' }))
  await settled(h, 40)
  assert.equal(h.model.calls.length, 2)
  // Checked out here: the pipeline would take a failure inside the stand-in model for a fault of its own.
  assert.match(h.model.calls[1].user, /A volunteer has dealt with a fault you raised in this thread, reported in post 1:/)
  assert.doesNotMatch(h.model.calls[1].user, /A fault you raised is waiting/)
  assert.deepEqual([h.suggestions()[0].state, h.suggestions()[0].remote_state], ['withdrawn', 'Done'])
})

test('a waiting fault is shown to the model with the post it is about', () => {
  const m = buildUserMessage({ post: { author: 'Sam', topicTitle: 'T', text: 'Same here.' }, category: 'Tech', thread: [], supportAddress: 's@ilovefreegle.org', now: Date.UTC(2026, 11, 9), openFault: { postNumber: 4, text: ASK } })
  assert.match(m, /A fault you raised is waiting for a volunteer to look into, reported in post 4:\n\n<<waiting fault ([0-9a-f]+)>>\n[^<]+\n<<end waiting fault \1>>/)
})

test('the form has a fault, the post that reports it and whether a waiting one stays', () => {
  for (const k of ['fault', 'fault_post', 'keep_fault']) assert.ok(OUTPUT_SCHEMA.required.includes(k), k)
  const f = checkForm(fault({ fault: `  ${ASK} `, fault_post: 3, keep_fault: true }))
  assert.deepEqual([f.fault, f.faultPost, f.keepFault, f.reply], [ASK, 3, true, null])
  assert.equal(checkForm(fault({ fault: '   ' })).fault, null)
  assert.equal(checkForm(NO_REPLY).fault, null)
  assert.throws(() => checkForm(fault({ fault: 7 })), /fault/)
  // Notes and sources belong to whichever card is made, so a fault on its own keeps them.
  assert.equal(checkForm(fault({ sources: [{ title: 'a.go', url: '' }] })).sources.length, 1)
})

test('the prompt does not count on anybody reading the forum, and reads the code before an old thread', () => {
  assert.doesNotMatch(SYSTEM, /developers read this forum/i)
  assert.match(SYSTEM, /Nobody is sure to be reading this forum for faults/)
  assert.match(SYSTEM, /exact error/)
  assert.match(SYSTEM, /AI Support Helper/)
})

test('a post left waiting by a long outage gets no late reply, and its fault is still raised', async () => {
  const down = () => { throw new ModelUnavailable('429') }
  const h = started([down, form({ fault: ASK })])
  await settled(h, 12)
  assert.equal(h.disposition(1001), 'waiting')
  const r = await settled(h, 60 * 72)
  assert.deepEqual(h.sink.deposits.map((d) => d.kind), ['Fault'])
  assert.equal(r.suggested, 0)
  assert.ok(h.logged.some((l) => l.event === 'too-old-to-answer' && l.postId === 1001))
})

test('a post still fresh when the model comes back is answered as usual', async () => {
  const down = () => { throw new ModelUnavailable('429') }
  const h = started([down, form()])
  await settled(h, 12)
  await settled(h, 60 * 40)
  assert.deepEqual(h.sink.deposits.map((d) => d.kind), ['Question'])
})

test('a store from before fault cards is brought up to date and keeps its suggestions', async () => {
  const { mkdtempSync } = await import('node:fs')
  const { tmpdir } = await import('node:os')
  const { join } = await import('node:path')
  const { DatabaseSync } = await import('node:sqlite')
  const path = join(mkdtempSync(join(tmpdir(), 'frontline-old-')), 'frontline.db')
  const old = new DatabaseSync(path)
  old.exec(`CREATE TABLE suggestion (id INTEGER PRIMARY KEY, post_id INTEGER NOT NULL UNIQUE, topic_id INTEGER NOT NULL, post_number INTEGER NOT NULL,
    last_post_number INTEGER NOT NULL, kind TEXT NOT NULL, body TEXT NOT NULL, notes TEXT NOT NULL DEFAULT '', sources TEXT NOT NULL DEFAULT '[]',
    warnings TEXT NOT NULL DEFAULT '[]', payload TEXT NOT NULL, state TEXT NOT NULL, reason TEXT, remote_id INTEGER, remote_state TEXT, created_at TEXT NOT NULL);
    INSERT INTO suggestion (post_id, topic_id, post_number, last_post_number, kind, body, payload, state, created_at) VALUES (5, 1, 1, 1, 'Answer', 'b', '{}', 'held', '2026-12-01T00:00:00Z')`)
  old.close()
  const db = openDb(path)
  const add = db.prepare("INSERT INTO suggestion (post_id, topic_id, post_number, last_post_number, kind, body, payload, state, created_at, fault) VALUES (5, 1, 1, 1, 'Fault', 'q', '{}', 'held', '2026-12-01T00:00:00Z', 1)")
  add.run()
  assert.deepEqual(db.prepare('SELECT kind, fault FROM suggestion ORDER BY id').all().map((r) => [r.kind, r.fault]), [['Answer', 0], ['Fault', 1]])
  assert.throws(() => add.run(), /UNIQUE/)
})

test('a reply nobody has sent is taken back once its thread has been quiet for two days, and a fault stays', async () => {
  const h = started([form({ fault: ASK })])
  await settled(h, 12)
  await settled(h, 60 * 47)
  assert.deepEqual(states(h).sort(), [['Fault', 'deposited'], ['Question', 'deposited']])
  await settled(h, 60 * 49)
  assert.deepEqual(h.sink.withdrawals, [{ topicId: 1, reason: 'The thread has gone quiet', only: 'reply' }])
  assert.deepEqual(states(h).sort(), [['Fault', 'deposited'], ['Question', 'withdrawn']])
})

test('a thread that is still going keeps a waiting reply the model still wants', async () => {
  const h = started([form(), { ...NO_REPLY, keep_waiting: true }])
  await settled(h, 12)
  h.forum.add(post(2, { at: 60 * 40, author: 'Sam_Sample', text: 'I would like to know the answer to this as well.' }))
  await settled(h, 60 * 42)
  await settled(h, 60 * 60)
  assert.deepEqual(states(h), [['Question', 'deposited']], 'counted from the newest post, not from when it was written')
  await settled(h, 60 * 90)
  assert.deepEqual(states(h), [['Question', 'withdrawn']])
})

test('the prompt knows the forum is private, and never asks for members\' details to be taken out', () => {
  assert.match(SYSTEM, /private to volunteers, so posts may hold members' names/)
  assert.match(SYSTEM, /Do not repeat a full name, an email address or an id number in a reply/)
  assert.doesNotMatch(SYSTEM, /editing them out|not to post personal details/)
})

test('the prompt asks which, for everything at once, of anybody, before it raises a fault', () => {
  assert.match(SYSTEM, /"a TN member"/)
  assert.match(SYSTEM, /ask which/i)
  assert.match(SYSTEM, /a screenshot/)
  assert.match(SYSTEM, /whoever wrote it, however experienced, and on the support side too/)
  assert.doesNotMatch(SYSTEM, /Two at most, never three|ask for the one thing that matters most/)
})

test('the prompt says to stay quiet once the moment has passed', () => {
  assert.match(SYSTEM, /The moment has passed/)
  assert.match(SYSTEM, /Compare the dates/)
})

test('closing a topic ends the waiting reply and not the fault', async () => {
  const h = started([form({ fault: ASK })])
  await settled(h, 12)
  h.forum.add(post(2, { at: 20, author: 'Sam_Sample', text: 'It is doing it for me as well, on two communities.' }))
  await settled(h, 22)
  h.forum.topics[1] = { ...(await h.forum.topic(1)), closed: true }
  await settled(h, 40)
  assert.deepEqual(h.sink.withdrawals, [{ topicId: 1, reason: 'The topic is closed', only: 'reply' }])
  assert.deepEqual(states(h).sort(), [['Fault', 'deposited'], ['Question', 'withdrawn']])
})

test('the daily limit for a topic counts looks, not cards', async () => {
  const both = () => form({ fault: ASK })
  const h = started([both(), both(), both()])
  for (const n of [1, 2, 3, 4]) {
    if (n > 1) h.forum.add(post(n, { at: n * 70, author: 'Sam_Sample', text: `It happened again just now, that is ${n} times today.` }))
    const r = await settled(h, n * 70 + 12)
    assert.equal(r.capped, n === 4 ? 1 : 0, `look ${n}`)
  }
  assert.equal(h.model.calls.length, 3)
})

test('a fault outlives the me-too post it was looked at for, and goes with the post that reports it', async () => {
  const h = started([fault({ fault_post: 1 })])
  h.forum.add(post(2, { at: 2, author: 'Sam_Sample', text: 'Me too, since this morning.' }))
  await settled(h, 14)
  h.forum.posts.splice(1, 1)
  await settled(h, 60 * 26)
  assert.equal(h.row(1002), undefined, 'the me-too post has been forgotten')
  assert.deepEqual(states(h), [['Fault', 'deposited']])
  h.forum.posts.splice(0, 1, post(9, { topicId: 7, postId: 7009, at: 60 * 40, text: 'Thanks!' }))
  await settled(h, 60 * 52)
  assert.deepEqual(states(h), [['Fault', 'withdrawn']])
})

test('a fault a volunteer dealt with is still remembered after a later one was taken back', async () => {
  const sink = fakeSink()
  const h = started([
    fault(),
    fault({ fault: 'Why does the member list jump to the top?' }),
    NO_REPLY,
    NO_REPLY,
  ], sink)
  await settled(h, 12)
  const deposit = sink.deposit
  let first = true
  sink.deposit = async (p) => { if (first) { first = false; return { id: 501, state: 'Done' } } return deposit(p) }
  for (const n of [2, 3, 4]) {
    h.forum.add(post(n, { at: n * 70, author: 'Sam_Sample', text: `Here is something else I noticed, number ${n} on my list.` }))
    if (n === 4) h.state.now += 24 * 60 * 60000
    await settled(h, n === 4 ? n * 70 + 1440 : n * 70 + 12)
  }
  assert.equal(h.model.calls.length, 4)
  assert.match(h.model.calls[3].user, /A volunteer has dealt with a fault you raised in this thread/)
  assert.ok(h.model.calls[3].user.includes(ASK), 'it is the one that was dealt with')
})

test('a waiting reply is judged by the posts of an outage, not withdrawn before they are read', async () => {
  const h = started([form(), { ...NO_REPLY, keep_waiting: true }])
  await settled(h, 12)
  h.forum.add(post(2, { at: 60 * 71, author: 'Sam_Sample', text: 'I would still like to know the answer to this one.' }))
  await settled(h, 60 * 73)
  assert.deepEqual(states(h), [['Question', 'deposited']])
  assert.equal(h.sink.withdrawals.length, 0)
})

test('the helper is told to ask after a fault was thrown away only until it has had a go at asking', () => {
  const ctx = (over) => buildUserMessage({ post: { author: 'Sam', topicTitle: 'T', text: 'Same here.' }, category: 'Tech', thread: [], supportAddress: 's@ilovefreegle.org', now: Date.UTC(2026, 11, 9), settledFault: { postNumber: 1, text: ASK, done: false }, ...over })
  const told = /ask for that now, in a reply that answers post 1/
  assert.match(ctx({}), told)
  assert.doesNotMatch(ctx({ settledFault: { postNumber: 1, text: ASK, done: true } }), told, 'a volunteer dealt with it')
  assert.doesNotMatch(ctx({ helperReplies: 1 }), told, 'the helper has already posted here')
  assert.doesNotMatch(ctx({ openSuggestion: { postNumber: 1, text: 'Which member was it?' } }), told, 'its question is waiting to be sent')
  assert.doesNotMatch(ctx({ discardedSuggestion: { postNumber: 1, text: 'Which member was it?' } }), told, 'a volunteer did not want its question')
})
