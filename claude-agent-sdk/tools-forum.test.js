'use strict'

// The two forum tools: offered to the agent, a topic read is audited, and a refusal comes back as an error it can
// read. What forum.js returns is tested in forum.test.js. The packages CI does not have are stubbed as in
// tools-mail.test.js.

const { test, afterEach } = require('node:test')
const assert = require('node:assert')
const Module = require('module')

const stubs = {
  '@anthropic-ai/claude-agent-sdk': { tool: (name, description, schema, handler) => ({ name, handler }) },
  zod: { z: (() => { const chain = new Proxy(function () {}, { get: () => chain, apply: () => chain }); return chain })() },
  'mysql2/promise': { createPool: () => ({}) },
  'better-sqlite3': function Database() {},
}
const calls = []
let answer = async () => ({ id: 7 })
stubs['./forum'] = { createForum: () => ({ search: (...a) => (calls.push(['search', ...a]), answer()), topic: (...a) => (calls.push(['topic', ...a]), answer()) }) }
const realLoad = Module._load
Module._load = function (request, parent, isMain) {
  if (stubs[request]) return stubs[request]
  return realLoad.call(this, request, parent, isMain)
}
const { buildTools } = require('./tools')
Module._load = realLoad

function captureAudit() {
  const lines = []
  const real = console.log
  console.log = (s) => (String(s).startsWith('SUPPORT_AUDIT ') ? lines.push(JSON.parse(String(s).slice(14))) : real(s))
  return { lines, restore: () => (console.log = real) }
}

afterEach(() => {
  calls.length = 0
  answer = async () => ({ id: 7 })
})

const built = (ctx = {}) => buildTools({ jwt: 'jwt', modId: 7, modEmail: 'mod@example.org', ...ctx })
const named = (b, name) => b.tools.find((t) => t.name === name)

test('both forum tools are offered, and named so that the agent may use them', () => {
  const b = built()
  for (const name of ['discourse_search', 'discourse_topic']) {
    assert.ok(named(b, name), name)
    assert.ok(b.names.includes(name), name)
  }
})

test('a topic is read by its link, and who read it is audited', async () => {
  const audit = captureAudit()
  let res
  try {
    res = await named(built(), 'discourse_topic').handler({ topic: 'https://discourse.ilovefreegle.org/t/7/3' })
  } finally {
    audit.restore()
  }
  assert.deepEqual(JSON.parse(res.content[0].text), { id: 7 })
  assert.deepEqual(calls, [['topic', 'https://discourse.ilovefreegle.org/t/7/3', null]])
  const [line] = audit.lines
  assert.deepEqual([line.tool, line.mod, line.topic], ['discourse_topic', 7, 'https://discourse.ilovefreegle.org/t/7/3'])
})

test('a refusal is an error the agent can read', async () => {
  answer = async () => {
    throw new Error('Topic 7 is not there, or not every volunteer can read it')
  }
  const audit = captureAudit()
  try {
    const res = await named(built(), 'discourse_topic').handler({ topic: '7' })
    assert.equal(res.isError, true)
    assert.match(res.content[0].text, /not every volunteer can read it/)
    assert.equal((await named(built(), 'discourse_search').handler({ query: 'x' })).isError, true)
  } finally {
    audit.restore()
  }
})

test('a referral looked at with nobody asking cannot open topics', () => {
  const b = built({ jwt: null, dumpKey: 'k', modId: 'first-pass' })
  assert.ok(!named(b, 'discourse_topic'))
  assert.ok(!b.names.includes('discourse_topic'))
  assert.ok(b.names.includes('discourse_search'))
})
