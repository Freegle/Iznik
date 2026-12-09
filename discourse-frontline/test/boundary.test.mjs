// The promise this service makes is about what it cannot reach and cannot do. These tests
// fail if somebody wires in a way to reach or do it.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { existsSync, readdirSync, readFileSync, statSync } from 'node:fs'
import { join } from 'node:path'
import { loadConfig } from '../src/config.mjs'
import { NEVER, agentEnv } from '../src/llm/agent.mjs'
import { buildTools } from '../src/tools.mjs'

const root = new URL('..', import.meta.url).pathname
const walk = (dir) => readdirSync(dir).flatMap((n) => {
  const p = join(dir, n)
  return statSync(p).isDirectory() ? walk(p) : p.endsWith('.mjs') ? [p] : []
})
const rel = (p) => p.slice(root.length)
const sources = [...walk(join(root, 'src')), ...walk(join(root, 'bin'))].map((p) => [rel(p), readFileSync(p, 'utf8')])
const withoutComments = (src) => src.split('\n').filter((l) => !/^\s*(\/\/|\*|\/\*)/.test(l)).join('\n')
const code = sources.map(([p, src]) => [p, withoutComments(src)])
const namingIn = (re) => code.filter(([, src]) => re.test(src)).map(([p]) => p).sort()

test('the forum is only ever read: nothing in src or bin sends a POST, PUT, PATCH or DELETE to it', () => {
  const discourse = code.find(([p]) => p === 'src/discourse.mjs')[1]
  assert.ok(!/method\s*:/.test(discourse), 'discourse.mjs sets a request method')
  assert.ok(!/request\([^)]*,/.test(discourse.replace(/async function request\([^)]*\)/, '')), 'a forum request is made with options')
  // Only the API client names a request method at all.
  assert.deepEqual(namingIn(/method\s*:|['"](POST|PUT|PATCH|DELETE)['"]/), ['src/sink.mjs'])
  assert.ok(!/\.reply\(|posts\.json['"`]\s*,\s*\{/.test(code.map(([, s]) => s).join('\n')))
})

test('only the API client names the Freegle API, and only its /forumreply routes', () => {
  assert.deepEqual(namingIn(/forumreply|X-Forum-Helper-Key/i), ['src/sink.mjs'])
  assert.deepEqual(namingIn(/\bapiBase\b|\bapiKey\b/), ['src/config.mjs', 'src/sink.mjs'])
  const sink = code.find(([p]) => p === 'src/sink.mjs')[1]
  const paths = [...sink.matchAll(/['"`](\/[a-z][^'"`?$]*)/gi)].map((m) => m[1])
  assert.ok(paths.length >= 4)
  assert.ok(paths.every((p) => p.startsWith('/forumreply')), `a path outside /forumreply: ${paths}`)
})

test('no source mentions a database, the logs, the error tracker or another Freegle API path', () => {
  const banned = /mysql|mariadb|percona|\bloki\b|sentry|apiv[12]|modtools\.org\/api|\/api\/|\bDB_(?:HOST|PASS)|GITHUB_TOKEN/i
  for (const [p, src] of code) assert.ok(!banned.test(src), `${p} mentions a production source`)
})

test('the service has no setting for production data', () => {
  const env = { DB_HOST: 'db-host-value', MYSQL_PASSWORD: 'db-pass-value', LOKI_URL: 'http://logs.invalid', SENTRY_AUTH_TOKEN: 'errors-token-value', GITHUB_TOKEN: 'code-token-value', DATABASE_URL: 'db-url-value' }
  const cfg = JSON.stringify(loadConfig(env))
  for (const v of Object.values(env)) assert.ok(!cfg.includes(v), `config picked up ${v}`)
})

test('only the agent module loads the Agent SDK or zod, and only by import()', () => {
  assert.deepEqual(namingIn(/@anthropic-ai|['"]zod['"]/), ['src/llm/agent.mjs'])
  for (const [p, src] of code) {
    assert.ok(!/(from|import)\s+['"](@anthropic-ai|zod)/.test(src), `${p} imports the SDK or zod at load time`)
    assert.ok(!/require\(/.test(src), `${p} uses require`)
  }
  const agent = code.find(([p]) => p === 'src/llm/agent.mjs')[1]
  assert.match(agent, /import\('@anthropic-ai\/claude-agent-sdk'\)/)
  assert.match(agent, /import\('zod'\)/)
})

test('only the code-tree sync starts a program, with fixed argument lists and no shell', () => {
  assert.deepEqual(namingIn(/child_process/), ['src/kb/code.mjs'])
  for (const [p, src] of code) assert.ok(!/\beval\([^)]|new Function\(|\bexecSync\b|\bspawn(Sync)?\(/.test(src), `${p} can run code`)
  const sync = code.find(([p]) => p === 'src/kb/code.mjs')[1]
  assert.ok(!/shell\s*:|\bexec\(/.test(sync))
  assert.match(sync, /execFile\(file, args,/)
  const calls = [...sync.matchAll(/\brun\(([^)]*)\)/g)].map((m) => m[1]).filter((c) => !c.startsWith('file'))
  assert.ok(calls.length >= 4)
  for (const c of calls) assert.match(c, /^'(git|tar)', \[/, `run(${c}) is not a fixed argument list`)
})

test('the model\'s own tools are read-only and the built-in ones that write are refused by name', () => {
  const tools = buildTools({ db: null, cfg: loadConfig({}), discourse: {}, allowed: new Set(), seen: new Set() })
  assert.deepEqual(tools.map((t) => t.name), ['forum_search', 'forum_topic', 'kb_search'])
  for (const name of ['Write', 'Edit', 'Bash', 'NotebookEdit', 'WebFetch', 'WebSearch', 'Task', 'Agent']) assert.ok(NEVER.includes(name), name)
  const agent = code.find(([p]) => p === 'src/llm/agent.mjs')[1]
  assert.match(agent, /tools: \[\.\.\.READ_ONLY\]/)
  assert.match(agent, /settingSources: \[\]/)
})

test('the agent child process is given a named list of variables and never a key or a database', () => {
  const env = {
    PATH: '/bin', HOME: '/home/x', CLAUDE_CODE_OAUTH_TOKEN: 'tok',
    FRONTLINE_API_KEY: 'k1', FRONTLINE_DISCOURSE_KEY: 'k2', FRONTLINE_API_URL: 'u', DISCOURSE_APIKEY: 'k3', DISCOURSE_URL: 'u2',
    FORUM_HELPER_KEY: 'k4', DB_HOST: 'h', DB_PASSWORD: 'p', DATABASE_URL: 'd', MYSQL_PASSWORD: 'p2', SENTRY_AUTH_TOKEN: 's', LOKI_URL: 'l',
  }
  const got = agentEnv(env)
  for (const name of Object.keys(got)) assert.ok(!/^(FRONTLINE_|DISCOURSE_|FORUM_)|DB_|DATABASE|MYSQL|SENTRY|LOKI/.test(name), name)
  assert.equal(got.CLAUDE_CODE_OAUTH_TOKEN, 'tok')
  assert.ok(!Object.values(got).some((v) => ['k1', 'k2', 'k3', 'k4', 'p', 'p2', 's', 'l', 'd', 'h'].includes(v)))
})

test('the default mode is to suggest, and an unknown mode is refused', () => {
  assert.equal(loadConfig({}).mode, 'suggest')
  assert.equal(loadConfig({ FRONTLINE_MODE: 'off' }).mode, 'off')
  assert.throws(() => loadConfig({ FRONTLINE_MODE: 'everything' }), /FRONTLINE_MODE/)
  assert.throws(() => loadConfig({ FRONTLINE_MODE: 'live' }), /FRONTLINE_MODE/)
  assert.throws(() => loadConfig({ FRONTLINE_MODE: 'confirm' }), /FRONTLINE_MODE/)
})

test('the shared text-rule fixture is byte for byte the one the Go API tests against', () => {
  const ours = join(root, 'test/fixtures/reply_texts.json')
  const theirs = join(root, '../iznik-server-go/forumreply/testdata/reply_texts.json')
  assert.ok(existsSync(ours))
  if (!existsSync(theirs)) return // Skipped: the Go copy is not in this checkout.
  assert.ok(readFileSync(ours).equals(readFileSync(theirs)), 'test/fixtures/reply_texts.json differs from the Go copy')
})
