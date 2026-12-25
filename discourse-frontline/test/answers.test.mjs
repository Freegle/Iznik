// How soon a thread is looked at again once the helper has asked something in it.
//
// The hour of quiet is there to let other volunteers answer each other. When the helper asked, it is
// the helper that everybody is waiting for, so the answer is read a few minutes after it is posted.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { NO_REPLY, fakeSink, form, harness, post, testConfig } from './helpers.mjs'

const cfg = () => testConfig({ env: { FRONTLINE_SETTLE_MINUTES: '60', FRONTLINE_ANSWER_MINUTES: '5' } })
const answer = () => form({ kind: 'answer', reply: 'That page only lists posts from the last month.' })

// A harness whose helper has looked at post 1 and made the given suggestion.
async function after(first, ...script) {
  const h = harness({ script: [first, ...script], sink: fakeSink(), cfg: cfg() })
  h.start(999)
  h.forum.add(post(1))
  await lap(h, 62)
  assert.equal(h.model.calls.length, 1)
  return h
}

async function lap(h, minutes) {
  h.at(minutes)
  const r = await h.pipeline.lap()
  assert.equal(h.model.overruns, 0, 'the model was called more often than the test scripted')
  return r
}

const own = (n, at) => post(n, { at, author: 'helper', userId: 5, text: 'Which community was it on?' })

test('an answer to a question that is still waiting to be sent is looked at after a few minutes', async () => {
  const h = await after(form(), NO_REPLY)
  h.forum.add(post(2, { at: 70, text: 'It was Exampleton, post 12345.' }))
  await lap(h, 72)
  assert.equal(h.model.calls.length, 1, 'more may be coming, so not at once')
  await lap(h, 76)
  assert.equal(h.model.calls.length, 2)
})

test('an answer to a question that was sent is looked at after a few minutes', async () => {
  const h = await after(form(), NO_REPLY)
  h.forum.add(own(2, 65))
  await lap(h, 66)
  h.forum.add(post(3, { at: 70, text: 'It was Exampleton, post 12345.' }))
  await lap(h, 76)
  assert.equal(h.model.calls.length, 2)
})

test('an answer given by somebody else counts, because they may have the example', async () => {
  const h = await after(form(), NO_REPLY)
  h.forum.add(post(2, { at: 70, author: 'Pat_Fictional', userId: 88, text: 'I have one of these, post 12345.' }))
  await lap(h, 76)
  assert.equal(h.model.calls.length, 2)
})

test('an answer in several posts is read as one while they keep coming', async () => {
  const h = await after(form(), NO_REPLY)
  h.forum.add(post(2, { at: 70, text: 'I will post the details in a moment.' }))
  await lap(h, 73)
  h.forum.add(post(3, { at: 74, text: 'It was Exampleton, post 12345.' }))
  await lap(h, 78)
  assert.equal(h.model.calls.length, 1)
  await lap(h, 80)
  assert.equal(h.model.calls.length, 2)
  assert.match(h.model.calls[1].user, /post 12345/)
})

test('an answer that arrives in parts, further apart, is still looked at promptly each time', async () => {
  const h = await after(form(), { ...NO_REPLY, keep_waiting: true }, NO_REPLY)
  h.forum.add(post(2, { at: 70, text: 'I will look it up.' }))
  await lap(h, 76)
  assert.equal(h.model.calls.length, 2)
  h.forum.add(post(3, { at: 85, text: 'It was Exampleton, post 12345.' }))
  await lap(h, 91)
  assert.equal(h.model.calls.length, 3)
})

test('a thread where the helper asked nothing keeps the full wait', async () => {
  const h = await after(answer(), NO_REPLY)
  h.forum.add(post(2, { at: 70 }))
  await lap(h, 76)
  await lap(h, 128)
  assert.equal(h.model.calls.length, 1)
  await lap(h, 131)
  assert.equal(h.model.calls.length, 2)
})

test('a question a volunteer threw away was never asked, so the thread keeps the full wait', async () => {
  const h = await after(form(), NO_REPLY)
  h.db.prepare("UPDATE suggestion SET state = 'withdrawn', remote_state = 'Discarded'").run()
  h.forum.add(post(2, { at: 70 }))
  await lap(h, 76)
  assert.equal(h.model.calls.length, 1)
})

test('once the helper has acted on the answer, the thread goes back to the full wait', async () => {
  const fault = { ...NO_REPLY, fault: 'On 1 December Robin_Example reported that Approve never finishes on post 12345 in Exampleton. Why?', fault_post: 3 }
  const h = await after(form(), fault, NO_REPLY)
  h.forum.add(own(2, 65), post(3, { at: 70, text: 'It was Exampleton, post 12345.' }))
  await lap(h, 76)
  assert.equal(h.model.calls.length, 2)
  h.forum.add(post(4, { at: 80, author: 'Pat_Fictional', userId: 88, text: 'Mine does that as well.' }))
  await lap(h, 90)
  assert.equal(h.model.calls.length, 2)
  await lap(h, 141)
  assert.equal(h.model.calls.length, 3)
})

test('talk among other people after a question goes back to the full wait', async () => {
  const h = await after(form(), NO_REPLY, NO_REPLY)
  h.forum.add(own(2, 65), post(3, { at: 70, author: 'Pat_Fictional', userId: 88, text: 'I get this too, I think.' }))
  await lap(h, 76)
  assert.equal(h.model.calls.length, 2, 'the first thing anybody says may be the answer')
  h.forum.add(post(4, { at: 80, author: 'Sam_Sample', userId: 89, text: 'It has been a long week for everybody.' }))
  await lap(h, 90)
  assert.equal(h.model.calls.length, 2)
  await lap(h, 141)
  assert.equal(h.model.calls.length, 3)
})

test('the person who was asked is still read promptly when others have talked in between', async () => {
  const h = await after(form(), NO_REPLY, NO_REPLY)
  h.forum.add(own(2, 65), post(3, { at: 70, author: 'Pat_Fictional', userId: 88, text: 'I get this too, I think.' }))
  await lap(h, 76)
  h.forum.add(post(4, { at: 80, text: 'It was Exampleton, post 12345.' }))
  await lap(h, 86)
  assert.equal(h.model.calls.length, 3)
})

test('the shorter wait is never longer than the ordinary one', async () => {
  const h = harness({ script: [form(), NO_REPLY], sink: fakeSink(), cfg: testConfig({ env: { FRONTLINE_SETTLE_MINUTES: '2', FRONTLINE_ANSWER_MINUTES: '30' } }) })
  h.start(999)
  h.forum.add(post(1))
  await lap(h, 4)
  h.forum.add(post(2, { at: 10 }))
  await lap(h, 13)
  assert.equal(h.model.calls.length, 2)
})
