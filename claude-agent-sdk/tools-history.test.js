'use strict'

// code_history_search: a sha must be a commit id, and git is given it after --end-of-options. The packages CI does
// not have are stubbed as in tools-mail.test.js, and git itself is replaced so nothing runs.

const { test, afterEach } = require('node:test')
const assert = require('node:assert')
const Module = require('module')

const gitCalls = []
const stubs = {
  '@anthropic-ai/claude-agent-sdk': { tool: (name, description, schema, handler) => ({ name, handler }) },
  zod: { z: (() => { const chain = new Proxy(function () {}, { get: () => chain, apply: () => chain }); return chain })() },
  'mysql2/promise': { createPool: () => ({}) },
  'better-sqlite3': function Database() {},
  child_process: {
    execFile: (cmd, args, opts, cb) => {
      gitCalls.push([cmd, ...args])
      cb(null, { stdout: 'abc123\nA Person\nsubject\n', stderr: '' })
    },
  },
}
const realLoad = Module._load
Module._load = function (request, parent, isMain) {
  if (stubs[request]) return stubs[request]
  return realLoad.call(this, request, parent, isMain)
}
const { buildTools } = require('./tools')
Module._load = realLoad

afterEach(() => {
  gitCalls.length = 0
})

const history = () => buildTools({ jwt: 'jwt', modId: 7, modEmail: 'mod@example.org' }).tools.find((t) => t.name === 'code_history_search')

test('a sha that is not a commit id is refused without running git', async () => {
  for (const sha of ['--output=/tmp/x', '-p', 'HEAD', 'abc', 'abcdefg; ls', 'g123456', ' abcdef1', '0123456789abcdef0123456789abcdef012345678']) {
    const out = await history().handler({ sha })
    assert.strictEqual(out.isError, true, sha)
    assert.match(out.content[0].text, /sha/, sha)
  }
  assert.deepStrictEqual(gitCalls, [])
})

test('a commit id is shown, after --end-of-options', async () => {
  const out = await history().handler({ sha: 'ABCdef1234' })
  assert.ok(!out.isError)
  assert.strictEqual(gitCalls.length, 1)
  const args = gitCalls[0]
  assert.strictEqual(args[args.length - 1], 'ABCdef1234')
  assert.strictEqual(args[args.length - 2], '--end-of-options')
})
