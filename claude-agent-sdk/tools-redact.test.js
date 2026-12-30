'use strict'

// db_query, query_dump and loki_search hide login keys in what they return. tools.js pulls in the SDK,
// zod, mysql2 and better-sqlite3, which CI does not have, so they are stubbed: the database stubs answer
// with a row quoting a login link, and fetch answers for Loki.

const { test } = require('node:test')
const assert = require('node:assert')
const Module = require('module')

const ROW = { id: 1, message: 'Log in at https://www.example.com/settings?u=1&k=abcdef' }
const stubs = {
  '@anthropic-ai/claude-agent-sdk': { tool: (name, description, schema, handler) => ({ name, handler }) },
  zod: { z: (() => { const chain = new Proxy(function () {}, { get: () => chain, apply: () => chain }); return chain })() },
  'mysql2/promise': {
    createPool: () => ({ getConnection: async () => ({ query: async () => [[ROW]], release() {} }) }),
  },
  'better-sqlite3': function Database() {
    return { prepare: () => ({ all: () => [ROW] }), close() {} }
  },
}
const realLoad = Module._load
Module._load = function (request, parent, isMain) {
  if (stubs[request]) return stubs[request]
  return realLoad.call(this, request, parent, isMain)
}
const { buildTools } = require('./tools')
Module._load = realLoad

const run = async (built, name, args) => {
  const out = await built.tools.find((t) => t.name === name).handler(args)
  return out.content[0].text
}

test('db_query hides login keys in the rows', async () => {
  const out = await run(buildTools({ userId: 1 }), 'db_query', { sql: 'SELECT id, message FROM chat_messages WHERE id = 1' })
  assert.match(out, /k=\[redacted\]/)
  assert.doesNotMatch(out, /abcdef/)
})

test('query_dump hides login keys in the rows', async () => {
  // Load a dump the way the first pass does, with a key and a faked download.
  const data = Buffer.from('sqlite-bytes')
  const frame = (type, payload) => {
    const p = Buffer.from(payload)
    const h = Buffer.alloc(5)
    h[0] = type
    h.writeUInt32BE(p.length, 1)
    return Buffer.concat([h, p])
  }
  const sha = require('node:crypto').createHash('sha256').update(data).digest('hex')
  const body = Buffer.concat([frame(0x02, data), frame(0x03, JSON.stringify({ bytes: data.length, sha256: sha, warnings: [] }))])
  const built = buildTools({ jwt: null, dumpKey: 'k', referralId: 1, userId: 78, progress: () => {} })
  const real = global.fetch
  const log = console.log
  console.log = () => {}
  global.fetch = async () => ({ ok: true, status: 200, body: new ReadableStream({ start(c) { c.enqueue(new Uint8Array(body)); c.close() } }) })
  try {
    const loaded = await built.tools.find((t) => t.name === 'get_user_dump').handler({ userid: 78 })
    assert.ok(!loaded.isError, JSON.stringify(loaded))
    const out = await run(built, 'query_dump', { sql: 'SELECT id, message FROM chat_messages' })
    assert.match(out, /k=\[redacted\]/)
    assert.doesNotMatch(out, /abcdef/)
  } finally {
    global.fetch = real
    console.log = log
    built.cleanup()
  }
})

test('loki_search hides login keys in log lines', async () => {
  const real = global.fetch
  global.fetch = async () => ({
    ok: true,
    json: async () => ({ data: { result: [{ stream: {}, values: [['1', '{"url":"/settings?u=1&k=abcdef"}']] }] } }),
  })
  try {
    const out = await run(buildTools({ userId: 1 }), 'loki_search', { query: '{app="freegle"}' })
    assert.match(out, /k=\[redacted\]/)
    assert.doesNotMatch(out, /abcdef/)
  } finally {
    global.fetch = real
  }
})
