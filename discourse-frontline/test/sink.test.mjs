import { test } from 'node:test'
import assert from 'node:assert/strict'
import { createSink, SinkError } from '../src/sink.mjs'
import { loadConfig } from '../src/config.mjs'

const cfg = loadConfig({ FRONTLINE_API_URL: 'http://api.test/api/', FRONTLINE_API_KEY: 'sekrit' })
const res = (status, body) => ({ ok: status < 400, status, json: async () => body })

function recorder(answer) {
  const calls = []
  const fetchFn = async (url, init) => {
    calls.push({ url, method: init.method, headers: init.headers, body: init.body && JSON.parse(init.body) })
    return typeof answer === 'function' ? answer(url) : answer
  }
  return { calls, fetchFn }
}

test('deposit posts the payload with the key header and returns id and state', async () => {
  const { calls, fetchFn } = recorder(res(200, { ret: 0, id: 12, state: 'Pending' }))
  assert.deepEqual(await createSink(cfg, { fetchFn }).deposit({ topicid: 5 }), { id: 12, state: 'Pending' })
  assert.equal(calls[0].url, 'http://api.test/api/forumreply')
  assert.equal(calls[0].method, 'POST')
  assert.equal(calls[0].headers['X-Forum-Helper-Key'], 'sekrit')
  assert.deepEqual(calls[0].body, { topicid: 5 })
})

test('withdraw names the topic and the reason', async () => {
  const { calls, fetchFn } = recorder(res(200, { withdrawn: 2 }))
  assert.deepEqual(await createSink(cfg, { fetchFn }).withdraw(9, 'answered'), { withdrawn: 2 })
  assert.equal(calls[0].url, 'http://api.test/api/forumreply/withdraw')
  assert.deepEqual(calls[0].body, { topicid: 9, reason: 'answered' })
})

test('poster says true, false or null, and encodes the name', async () => {
  const sink = (answer) => createSink(cfg, { fetchFn: recorder(answer).fetchFn })
  assert.equal(await sink(res(200, { insider: true })).poster(3, 'a'), true)
  assert.equal(await sink(res(200, { insider: false })).poster(3, 'a'), false)
  assert.equal(await sink(res(200, { insider: null })).poster(3, 'a'), null)
  assert.equal(await sink(res(500, {})).poster(3, 'a'), null)
  const { calls, fetchFn } = recorder(res(200, { insider: true }))
  await createSink(cfg, { fetchFn }).poster(3, 'a b')
  assert.equal(calls[0].url, 'http://api.test/api/forumreply/poster?userid=3&username=a%20b')
  assert.equal(calls[0].method, 'GET')
})

test('a refusal is a SinkError with the status', async () => {
  const sink = createSink(cfg, { fetchFn: recorder(res(429, {})).fetchFn })
  await assert.rejects(sink.deposit({}), (e) => e instanceof SinkError && e.status === 429)
})

test('the key never appears in an error', async () => {
  const sink = createSink(cfg, { fetchFn: async () => { throw new Error('connect failed for sekrit') } })
  await assert.rejects(sink.deposit({}), (e) => e instanceof SinkError && !e.message.includes('sekrit') && !e.stack.includes('sekrit'))
})

test('heartbeat never throws', async () => {
  await createSink(cfg, { fetchFn: async () => { throw new Error('down') } }).heartbeat({ a: 1 })
  await createSink(cfg, { fetchFn: recorder(res(500, {})).fetchFn }).heartbeat({ a: 1 })
})

test('without a URL and key nothing is configured and nothing is sent', async () => {
  const { calls, fetchFn } = recorder(res(200, {}))
  const sink = createSink(loadConfig({}), { fetchFn })
  assert.equal(sink.configured, false)
  assert.equal(await sink.poster(1, 'a'), null)
  await sink.heartbeat({})
  await assert.rejects(sink.deposit({}), SinkError)
  assert.equal(calls.length, 0)
})
