// What the agent run is given, and what a run that went wrong reports.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { ModelFailed, ModelUnavailable, agentEnv, createModel } from '../src/llm/agent.mjs'

const cfg = { model: 'claude-opus-5-5', effort: 'medium', maxTurns: 16 }
const field = (type) => ({ type, describe() { return this }, optional() { return this } })
const z = { string: () => field('string'), number: () => field('number') }
const toolFn = (name, description, shape, handler) => ({ name, description, shape, handler })
const createMcpServer = (o) => o
const usage = { 'claude-opus-5-5': { inputTokens: 300, outputTokens: 40, cacheReadInputTokens: 60, cacheCreationInputTokens: 7 } }

const queryOf = (messages, seen = {}) => (args) => {
  seen.args = args
  return (async function* () {
    for (const m of messages) yield m
  })()
}
const run = (messages, seen) => createModel(cfg, { queryImpl: queryOf(messages, seen), createMcpServer, toolFn, z }).draft({ system: 's', user: 'u', schema: {}, tools: [], codeDir: '/tmp' })

test('the run is given exactly the named environment, and none of the secrets in the process', async () => {
  const secrets = {
    FRONTLINE_API_KEY: 'sentinel-api-key', FRONTLINE_DISCOURSE_KEY: 'sentinel-forum-key', FRONTLINE_API_URL: 'sentinel-url',
    DISCOURSE_API_KEY: 'sentinel-discourse', GITHUB_TOKEN: 'sentinel-github', DB_PASSWORD: 'sentinel-db', SENTRY_AUTH_TOKEN: 'sentinel-sentry',
  }
  const saved = {}
  for (const [k, v] of Object.entries(secrets)) {
    saved[k] = process.env[k]
    process.env[k] = v
  }
  const seen = {}
  try {
    await run([{ type: 'result', subtype: 'success', is_error: false, structured_output: { reply: null }, modelUsage: usage }], seen)
  } finally {
    for (const [k, v] of Object.entries(saved)) {
      if (v === undefined) delete process.env[k]
      else process.env[k] = v
    }
  }
  const given = seen.args.options.env
  assert.deepEqual(given, agentEnv(process.env))
  const text = JSON.stringify(given)
  for (const v of Object.values(secrets)) assert.ok(!text.includes(v), `${v} reached the agent`)
  for (const k of Object.keys(secrets)) assert.ok(!(k in given), k)
})

test('a run that went wrong carries what it used, so it can be counted', async () => {
  const e = await run([{ type: 'result', subtype: 'error_max_turns', errors: [], num_turns: 16, modelUsage: usage }]).catch((x) => x)
  assert.ok(e instanceof ModelFailed)
  assert.deepEqual(e.usage, { model: 'claude-opus-5-5', input: 300, cacheRead: 60, cacheWrite: 7, output: 40 })
  assert.equal(e.turns, 16)

  const none = await run([{ type: 'result', subtype: 'success', is_error: false, num_turns: 4, modelUsage: usage }]).catch((x) => x)
  assert.ok(none instanceof ModelFailed)
  assert.equal(none.message, 'no structured answer')
  assert.equal(none.usage.input, 300)
  assert.equal(none.turns, 4)

  const other = await run([{ type: 'result', subtype: 'error_during_execution', errors: ['tool blew up'], num_turns: 2, modelUsage: usage }]).catch((x) => x)
  assert.ok(other instanceof ModelFailed)
  assert.equal(other.turns, 2)
})

// How the SDK ends a failed run: it yields the result, then the iterator throws.
const throwing = (messages, error) => (args) => (async function* () {
  for (const m of messages) yield m
  if (error === 'hang') await new Promise((_, reject) => args.options.abortController.signal.addEventListener('abort', () => reject(new Error('Claude Code process aborted by user'))))
  throw new Error(error)
})()
const runQuery = (queryImpl, over = {}) => createModel(cfg, { queryImpl, createMcpServer, toolFn, z, ...over }).draft({ system: 's', user: 'u', schema: {}, tools: [], codeDir: '/tmp' }).catch((x) => x)
const said = (id, input, cacheRead = 0) => ({ type: 'assistant', message: { id, usage: { input_tokens: input, output_tokens: 1, cache_read_input_tokens: cacheRead, cache_creation_input_tokens: 0 } } })

test('a failed run is counted although the SDK throws after its result', async () => {
  const e = await runQuery(throwing([said('a', 10), { type: 'result', subtype: 'error_max_turns', errors: [], num_turns: 16, modelUsage: usage }], 'Claude Code returned an error result: Reached maximum number of turns (16)'))
  assert.ok(e instanceof ModelFailed)
  assert.equal(e.message, 'error_max_turns')
  assert.deepEqual([e.usage.input, e.turns], [300, 16])

  const off = await runQuery(throwing([{ type: 'result', subtype: 'success', is_error: true, result: 'API Error: Repeated 529 Overloaded errors.', num_turns: 9, modelUsage: usage }], 'Claude Code returned an error result: API Error: Repeated 529 Overloaded errors.'))
  assert.ok(off instanceof ModelUnavailable)
  assert.deepEqual([off.usage.input, off.turns], [300, 9], 'the turns before the overload were still paid for')
})

test('a run cut off before its result is counted from the messages it had sent', async () => {
  // One model message can arrive as several, one for each block, all with the same id and usage.
  const e = await runQuery(throwing([said('a', 100, 50), said('a', 100, 50), said('b', 200)], 'hang'), { runLimitMs: 20 })
  assert.ok(e instanceof ModelFailed)
  assert.equal(e.message, 'the run took too long')
  assert.deepEqual(e.usage, { model: 'claude-opus-5-5', input: 300, cacheRead: 50, cacheWrite: 0, output: 2 })
  assert.equal(e.turns, 2)

  const lost = await runQuery(throwing([said('a', 100)], 'fetch failed'))
  assert.ok(lost instanceof ModelUnavailable)
  assert.equal(lost.usage.input, 100)
})

test('a run that never produced a result carries no usage, and one that was refused is unavailable', async () => {
  const e = await run([]).catch((x) => x)
  assert.ok(e instanceof ModelFailed)
  assert.equal(e.usage, null)
  const off = await run([{ type: 'result', subtype: 'error_during_execution', errors: ['401 authentication failed'], modelUsage: usage }]).catch((x) => x)
  assert.ok(off instanceof ModelUnavailable)
})
