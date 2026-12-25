import { test } from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { createModel, agentEnv, outsideDir, confineReadsHook, NEVER, ModelUnavailable, ModelFailed } from '../src/llm/agent.mjs'

const cfg = { model: 'claude-opus-5-5', effort: 'medium', maxTurns: 16 }

// Stand-ins for zod and the SDK's tool and server builders.
const field = (type) => ({ type, describe(text) { return { ...this, text } }, optional() { return { ...this, optional: true } } })
const z = { string: () => field('string'), number: () => field('number') }
const toolFn = (name, description, shape, handler, extra) => ({ name, description, shape, handler, extra })
const createMcpServer = (o) => ({ fakeServer: true, ...o })

const okResult = (over = {}) => ({
  type: 'result',
  subtype: 'success',
  is_error: false,
  num_turns: 3,
  structured_output: { reply: 'Hello.', kind: 'answer' },
  modelUsage: { 'claude-opus-5-5': { inputTokens: 100, outputTokens: 20, cacheReadInputTokens: 50, cacheCreationInputTokens: 10 } },
  ...over,
})

// A query() that records what it was given and yields the messages.
function fakeQuery(messages, seen = {}) {
  return (args) => {
    seen.args = args
    return (async function* () {
      for (const m of [].concat(messages)) {
        if (m instanceof Error) throw m
        yield m
      }
    })()
  }
}

const tools = [
  { name: 'kb_search', description: 'Search the wiki.', params: { query: { type: 'string', describe: 'Words to look for' }, limit: { type: 'number', describe: 'How many', optional: true } }, handler: async (a) => `found ${a.query}` },
]

const model = (messages, seen) => createModel(cfg, { queryImpl: fakeQuery(messages, seen), createMcpServer, toolFn, z })
const run = (m, over = {}) => m.draft({ system: 'SYS', user: 'USER', schema: { type: 'object' }, tools, codeDir: '/tmp', ...over })

test('a successful run returns the form, the turns and the tokens summed over every model', async () => {
  const m = model(okResult({ modelUsage: { 'claude-opus-5-5': { inputTokens: 100, outputTokens: 20, cacheReadInputTokens: 50, cacheCreationInputTokens: 10 }, 'claude-haiku-4': { inputTokens: 5, outputTokens: 1, cacheReadInputTokens: 0, cacheCreationInputTokens: 2 } } }))
  const r = await run(m)
  assert.deepEqual(r.form, { reply: 'Hello.', kind: 'answer' })
  assert.equal(r.turns, 3)
  assert.deepEqual(r.usage, { model: 'claude-opus-5-5', input: 105, cacheRead: 50, cacheWrite: 12, output: 21 })
})

test('the run is given only the read-only tools, the confinement hook and a clean environment', async () => {
  const seen = {}
  await run(model(okResult(), seen), { codeDir: '/srv/code' })
  const { prompt, options: o } = seen.args
  assert.equal(prompt, 'USER')
  assert.equal(o.systemPrompt, 'SYS')
  assert.equal(o.model, 'claude-opus-5-5')
  assert.equal(o.cwd, '/srv/code')
  assert.deepEqual(o.additionalDirectories, ['/srv/code'])
  assert.deepEqual(o.tools, ['Read', 'Grep', 'Glob'])
  assert.deepEqual(o.allowedTools, ['mcp__frontline__kb_search', 'Read', 'Grep', 'Glob'])
  for (const t of ['Write', 'Edit', 'Bash', 'NotebookEdit', 'Agent', 'Task', 'Skill', 'WebFetch', 'WebSearch', 'TodoWrite']) assert.ok(o.disallowedTools.includes(t), t)
  for (const t of o.disallowedTools) assert.ok(!o.allowedTools.includes(t), t)
  assert.equal(o.permissionMode, 'bypassPermissions')
  assert.deepEqual(o.settingSources, [])
  assert.equal(o.strictMcpConfig, true)
  assert.deepEqual(o.skills, [])
  assert.equal(o.persistSession, false)
  assert.deepEqual(o.outputFormat, { type: 'json_schema', schema: { type: 'object' } })
  assert.equal(o.effort, 'medium')
  assert.equal(o.hooks.PreToolUse[0].matcher, 'Read|Grep|Glob')
  assert.equal(o.mcpServers.frontline.name, 'frontline')
  assert.equal(o.env.CLAUDE_CODE_DISABLE_AUTO_MEMORY, '1')
})

test('a run always has room for the answer turn', async () => {
  const seen = {}
  await createModel({ ...cfg, maxTurns: 1 }, { queryImpl: fakeQuery(okResult(), seen), createMcpServer, toolFn, z }).draft({ system: 's', user: 'u', schema: {}, tools: [], codeDir: '/tmp' })
  assert.equal(seen.args.options.maxTurns, 2)
})

test('tool specs become tools: params become a zod shape and a handler error becomes a short message', async () => {
  const seen = {}
  await run(model(okResult(), seen))
  const [t] = seen.args.options.mcpServers.frontline.tools
  assert.equal(t.name, 'kb_search')
  assert.equal(t.shape.query.type, 'string')
  assert.equal(t.shape.query.text, 'Words to look for')
  assert.equal(t.shape.limit.type, 'number')
  assert.equal(t.shape.limit.optional, true)
  assert.deepEqual(t.extra, { annotations: { readOnlyHint: true } })
  assert.deepEqual(await t.handler({ query: 'moderation' }), { content: [{ type: 'text', text: 'found moderation' }] })
  const broken = [{ ...tools[0], handler: async () => { throw new Error('secret detail') } }]
  const seen2 = {}
  await run(model(okResult(), seen2), { tools: broken })
  const out = await seen2.args.options.mcpServers.frontline.tools[0].handler({ query: 'x' })
  assert.doesNotMatch(out.content[0].text, /secret/)
})

const rejects = (promise, cls) => assert.rejects(promise, (e) => e instanceof cls && !(cls === ModelFailed && e instanceof ModelUnavailable))

test('this post going wrong is ModelFailed', async () => {
  await rejects(run(model({ type: 'result', subtype: 'error_max_turns', errors: [], num_turns: 16 })), ModelFailed)
  await rejects(run(model({ type: 'result', subtype: 'error_max_structured_output_retries', errors: ['bad'] })), ModelFailed)
  await rejects(run(model(okResult({ structured_output: undefined }))), ModelFailed)
  await rejects(run(model([])), ModelFailed)
  await rejects(run(model(new Error('something odd happened'))), ModelFailed)
  await rejects(run(model({ type: 'result', subtype: 'error_during_execution', errors: ['tool blew up'] })), ModelFailed)
})

test('no model, no account or no quota is ModelUnavailable', async () => {
  await rejects(run(model(okResult({ is_error: true, result: 'API Error: 429 rate limit reached' }))), ModelUnavailable)
  await rejects(run(model({ type: 'result', subtype: 'error_during_execution', errors: ['401 authentication failed'] })), ModelUnavailable)
  await rejects(run(model(new Error('fetch failed'))), ModelUnavailable)
  await rejects(run(model(okResult({ is_error: true, result: 'Credit balance is too low' }))), ModelUnavailable)
  await rejects(run(model([{ type: 'assistant', error: 'server_error' }])), ModelUnavailable)
})

test('the child process gets only what it needs, and a token wins over an API key', () => {
  const env = agentEnv({ PATH: '/bin', HOME: '/h', LANG: 'C', ANTHROPIC_API_KEY: 'k', CLAUDE_CODE_OAUTH_TOKEN: 't', DB_PASSWORD: 'x', FRONTLINE_API_KEY: 'y', DISCOURSE_API_KEY: 'z', EMPTY: '' })
  assert.deepEqual(env, { PATH: '/bin', HOME: '/h', LANG: 'C', CLAUDE_CODE_OAUTH_TOKEN: 't', CLAUDE_CODE_DISABLE_AUTO_MEMORY: '1', CLAUDE_CODE_DISABLE_ATTACHMENTS: '1', CLAUDE_CODE_MAX_RETRIES: '2' })
  assert.equal(agentEnv({ ANTHROPIC_API_KEY: 'k' }).ANTHROPIC_API_KEY, 'k')
  assert.ok(NEVER.includes('Bash'))
})

function checkout() {
  const base = fs.realpathSync(fs.mkdtempSync(path.join(os.tmpdir(), 'confine-')))
  const code = path.join(base, 'code')
  const outside = path.join(base, 'outside')
  fs.mkdirSync(path.join(code, 'src'), { recursive: true })
  fs.mkdirSync(outside)
  fs.writeFileSync(path.join(code, 'src', 'a.js'), 'x')
  fs.writeFileSync(path.join(outside, 'secret.txt'), 'y')
  fs.symlinkSync(outside, path.join(code, 'link-out'))
  fs.symlinkSync(path.join(outside, 'secret.txt'), path.join(code, 'secret-link.txt'))
  return { base, code, outside }
}

test('reads inside the code tree are allowed', () => {
  const { base, code } = checkout()
  try {
    assert.equal(outsideDir('Read', { file_path: path.join(code, 'src', 'a.js') }, code), null)
    assert.equal(outsideDir('Read', { file_path: 'src/a.js' }, code), null)
    assert.equal(outsideDir('Read', { file_path: path.join(code, 'not-yet.js') }, code), null)
    assert.equal(outsideDir('Grep', { pattern: 'foo$' }, code), null)
    assert.equal(outsideDir('Grep', { pattern: 'foo', path: 'src' }, code), null)
    assert.equal(outsideDir('Glob', { pattern: '**/*.js' }, code), null)
    assert.equal(outsideDir('Glob', { pattern: 'src/*.js', path: path.join(code, 'src') }, code), null)
  } finally {
    fs.rmSync(base, { recursive: true, force: true })
  }
})

test('reads outside the code tree are refused however they are spelled', () => {
  const { base, code, outside } = checkout()
  try {
    const refused = (tool, input) => assert.match(outsideDir(tool, input, code) || '', /limited to the code checkout/, JSON.stringify(input))
    refused('Read', { file_path: '/proc/self/environ' })
    refused('Read', { file_path: path.join(os.homedir(), '.claude', '.credentials.json') })
    refused('Read', { file_path: '../outside/secret.txt' })
    refused('Read', { file_path: path.join(code, 'src', '..', '..', 'outside', 'secret.txt') })
    refused('Read', { file_path: '' })
    refused('Read', {})
    refused('Glob', { pattern: path.join(outside, '*.txt') })
    refused('Glob', { pattern: '../outside/*.txt' })
    refused('Glob', { pattern: '/etc/*' })
    refused('Grep', { pattern: 'x', path: outside })
    refused('Grep', { pattern: 'x', path: '/proc/self' })
    refused('Glob', { pattern: '*', path: outside })
    refused('Read', { file_path: path.join(code, 'secret-link.txt') })
    refused('Read', { file_path: path.join(code, 'link-out', 'secret.txt') })
    refused('Read', { file_path: path.join(code, 'link-out', 'missing.txt') })
    refused('Grep', { pattern: 'x', path: path.join(code, 'link-out') })
  } finally {
    fs.rmSync(base, { recursive: true, force: true })
  }
})

test('paths the CLI would expand are refused: tilde and variables', () => {
  const { base, code } = checkout()
  try {
    const refused = (tool, input) => assert.match(outsideDir(tool, input, code) || '', /limited to the code checkout/, JSON.stringify(input))
    for (const p of ['~/.claude/.credentials.json', '~', '~root/.ssh/id_rsa', '$HOME/.claude/x', '${HOME}/x', '%USERPROFILE%/x']) refused('Read', { file_path: p })
    refused('Grep', { pattern: 'x', path: '~/.claude' })
    refused('Glob', { pattern: '~/.claude/*' })
    refused('Glob', { pattern: '$HOME/*' })
  } finally {
    fs.rmSync(base, { recursive: true, force: true })
  }
})

test('git data and environment files are refused even inside the tree', () => {
  const { base, code } = checkout()
  try {
    const refused = (tool, input) => assert.match(outsideDir(tool, input, code) || '', /limited to the code checkout/, JSON.stringify(input))
    refused('Read', { file_path: path.join(code, '.git', 'config') })
    refused('Read', { file_path: 'iznik-batch/.env' })
    refused('Read', { file_path: '.env.background' })
    refused('Grep', { pattern: 'x', path: '.git' })
    refused('Glob', { pattern: '**/.env*' })
    refused('Glob', { pattern: '.git/**' })
    assert.equal(outsideDir('Read', { file_path: 'src/environment.js' }, code), null)
    assert.equal(outsideDir('Read', { file_path: '.github/workflows/a.yml' }, code), null)
  } finally {
    fs.rmSync(base, { recursive: true, force: true })
  }
})

test('the hook denies with the PreToolUse shape and lets allowed calls continue', async () => {
  const { base, code, outside } = checkout()
  try {
    const hook = confineReadsHook(code)
    assert.deepEqual(await hook({ tool_name: 'Read', tool_input: { file_path: path.join(outside, 'secret.txt') } }), {
      hookSpecificOutput: { hookEventName: 'PreToolUse', permissionDecision: 'deny', permissionDecisionReason: 'Read is limited to the code checkout' },
    })
    assert.deepEqual(await hook({ tool_name: 'Read', tool_input: { file_path: path.join(code, 'src', 'a.js') } }), { continue: true })
    assert.deepEqual(await hook({ tool_name: 'Grep', tool_input: { pattern: 'x' } }), { continue: true })
    assert.equal((await hook({ tool_name: 'Read' })).hookSpecificOutput.permissionDecision, 'deny')
  } finally {
    fs.rmSync(base, { recursive: true, force: true })
  }
})
