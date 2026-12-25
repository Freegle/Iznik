import { test } from 'node:test'
import assert from 'node:assert/strict'
import { loadConfig } from '../src/config.mjs'

test('the defaults are a suggesting service with no API configured', () => {
  const cfg = loadConfig({})
  assert.equal(cfg.mode, 'suggest')
  assert.equal(cfg.model, 'claude-opus-5-5')
  assert.equal(cfg.apiBase, '')
  assert.equal(cfg.retentionDays, 31)
  // An hour of quiet before a thread is looked at.
  assert.equal(cfg.settleMinutes, 60)
  // Five minutes when the helper asked and somebody has answered.
  assert.equal(cfg.answerMinutes, 5)
  assert.equal(cfg.supportAddress, 'support@ilovefreegle.org')
  assert.equal(cfg.codeDir, 'state/code')
  assert.deepEqual(cfg.docsDirs, ['state/code/docs/members', 'state/code/docs/moderators'])
  assert.ok(cfg.linkHosts.includes('discourse.ilovefreegle.org'))
})

test('an unknown mode is refused, including the old ones', () => {
  for (const m of ['live', 'confirm', 'shadow', 'ask', 'nonsense']) assert.throws(() => loadConfig({ FRONTLINE_MODE: m }), /FRONTLINE_MODE/, m)
  assert.equal(loadConfig({ FRONTLINE_MODE: 'off' }).mode, 'off')
})

test('names are lower-cased and lists are split', () => {
  const cfg = loadConfig({ FRONTLINE_BOT_USERNAME: 'Helper', FRONTLINE_TEAM: 'Ann, Bob ,', FRONTLINE_SKIP_CATEGORIES: '4, 6,x', FRONTLINE_CODE_PATHS: 'a,b' })
  assert.equal(cfg.botUsername, 'helper')
  assert.deepEqual(cfg.team, ['ann', 'bob'])
  assert.deepEqual(cfg.skipCategories, [4, 6])
  assert.deepEqual(cfg.codePaths, ['a', 'b'])
})

test('the docs folders follow the code folder unless they are named', () => {
  assert.deepEqual(loadConfig({ FRONTLINE_CODE_DIR: '/c' }).docsDirs, ['/c/docs/members', '/c/docs/moderators'])
  assert.deepEqual(loadConfig({ FRONTLINE_DOCS_DIRS: '/x,/y' }).docsDirs, ['/x', '/y'])
})

test('the database may not sit inside the code folder', () => {
  assert.throws(() => loadConfig({ FRONTLINE_STATE_DIR: '/s', FRONTLINE_CODE_DIR: '/s' }), /must not contain/)
  assert.throws(() => loadConfig({ FRONTLINE_STATE_DIR: '/s/a', FRONTLINE_CODE_DIR: '/s' }), /must not contain/)
  assert.doesNotThrow(() => loadConfig({ FRONTLINE_STATE_DIR: '/s', FRONTLINE_CODE_DIR: '/s/code' }))
})

test('numbers fall back when they are not numbers', () => {
  const cfg = loadConfig({ FRONTLINE_MAX_TURNS: 'many', FRONTLINE_SETTLE_MINUTES: '3' })
  assert.equal(cfg.maxTurns, 16)
  assert.equal(cfg.settleMinutes, 3)
})
