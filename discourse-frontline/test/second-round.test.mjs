// The second round of fixes: staying alive when parked, one suggestion row per post, what the API
// says about a deposit, held rows that age out, the reason for staying quiet, the text rules, and
// the settings that compose passes through empty.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { spawn } from 'node:child_process'
import { mkdtempSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { loadConfig } from '../src/config.mjs'
import { openDb } from '../src/db.mjs'
import { rewind } from '../src/pipeline.mjs'
import { normalise, allowedUrl, checkDraft } from '../src/checks.mjs'
import { SinkError } from '../src/sink.mjs'
import { NO_REPLY, fakeSink, form, harness, post, HOUR } from './helpers.mjs'

async function settled(h, minutes) {
  h.at(minutes)
  return h.pipeline.lap()
}

async function withDeposit({ sink = fakeSink(), extraScript = [] } = {}) {
  const h = harness({ script: [form(), ...extraScript], sink })
  h.start(999)
  h.forum.add(post(1))
  await settled(h, 12)
  assert.equal(h.suggestions()[0].state, 'deposited')
  return h
}

test('run with the mode off stays alive, and ends with code 0 on SIGTERM', async () => {
  const dir = mkdtempSync(join(tmpdir(), 'frontline-off-'))
  const child = spawn(process.execPath, ['--disable-warning=ExperimentalWarning', new URL('../bin/frontline.mjs', import.meta.url).pathname, 'run'], {
    env: { PATH: process.env.PATH, FRONTLINE_MODE: 'off', FRONTLINE_STATE_DIR: dir },
    stdio: ['ignore', 'ignore', 'pipe'],
  })
  let err = ''
  let exited = null
  const ended = new Promise((resolve) => child.on('exit', (code, signal) => { exited = { code, signal }; resolve() }))
  // It listens for the signal by the time it says that it is off, however long it takes to start.
  const off = new Promise((resolve) => child.stderr.on('data', (d) => { err += d; if (err.includes('"event":"off"')) resolve() }))
  try {
    await Promise.race([off, ended])
    await new Promise((r) => setTimeout(r, 300))
    assert.equal(exited, null, `the process ended on its own: ${err}`)
    child.kill('SIGTERM')
    await ended
    assert.deepEqual(exited, { code: 0, signal: null })
  } finally {
    child.kill('SIGKILL')
    rmSync(dir, { recursive: true, force: true })
  }
})

test('a post that has a suggestion row already has it replaced when it is read again', async () => {
  const h = await withDeposit({ extraScript: [form({ reply: 'Which browser are you using, please?', notes: 'Second go.' })] })
  assert.equal(h.suggestions().length, 1)
  rewind(h.db, 999)
  const r = await settled(h, 40)
  assert.equal(r.errors, 0)
  const rows = h.suggestions()
  assert.equal(rows.length, 1)
  assert.match(JSON.parse(rows[0].payload).suggestion, /Which browser/)
  assert.deepEqual([rows[0].state, rows[0].reason, rows[0].remote_state], ['deposited', null, 'Pending'])
  assert.equal(h.disposition(1001), 'suggested')
})

test('an unexpected error in one thread is logged, counts as an attempt, and the lap goes on to the next thread', async () => {
  const h = harness({ script: [form(), form({ reply: 'Which community was it on?' })] })
  h.start(999)
  h.forum.add(post(1, { topicId: 1 }), post(2, { topicId: 2, postId: 2001, postNumber: 1, topicTitle: 'Other thing' }))
  // The first thread's insert fails; the second must still be looked at.
  h.db.exec("CREATE TRIGGER boom BEFORE INSERT ON suggestion WHEN NEW.topic_id = 1 BEGIN SELECT RAISE(ABORT, 'boom'); END")
  const r = await settled(h, 30)
  assert.equal(r.errors, 1)
  assert.ok(h.logged.some((l) => l.event === 'look-failed' && l.topicId === 1))
  assert.equal(h.row(1001).attempts, 1)
  assert.equal(h.row(2001).disposition, 'suggested')
})

test('the API answering anything but Pending closes the local row', async () => {
  for (const state of ['Sent', 'Discarded', 'Superseded', 'Sending']) {
    const sink = fakeSink({ async deposit(p) { sink.deposits.push(p); return { id: 7, state } } })
    const h = harness({ script: [form()], sink })
    h.start(999)
    h.forum.add(post(1))
    await settled(h, 12)
    const [s] = h.suggestions()
    assert.equal(s.state, 'withdrawn', state)
    assert.equal(s.reason, `Freegle: ${state}`)
    assert.equal(s.remote_state, state)
  }
})

test('a deposit that is already sent is learned before the thread is looked at, so it is not shown as waiting', async () => {
  const sink = fakeSink()
  const h = await withDeposit({ sink, extraScript: [NO_REPLY] })
  sink.deposit = async (p) => { sink.deposits.push(p); return { id: 501, state: 'Sent' } }
  h.forum.add(post(2, { at: 20, author: 'Sam_Sample', text: 'Same here on Chrome as well today.' }))
  await settled(h, 32)
  assert.doesNotMatch(h.model.calls[1].user, /already waiting/)
  assert.equal(h.suggestions()[0].state, 'withdrawn')
  assert.equal(h.suggestions()[0].reason, 'Freegle: Sent')
})

test('a held row older than a day becomes withdrawn, and is no longer an open suggestion', async () => {
  const sink = fakeSink()
  sink.failDeposit = new SinkError('down', 503)
  const h = harness({ script: [form()], sink })
  h.start(999)
  h.forum.add(post(1))
  await settled(h, 12)
  assert.equal(h.suggestions()[0].state, 'held')
  h.advance(25 * HOUR)
  await h.pipeline.lap()
  const [s] = h.suggestions()
  assert.deepEqual([s.state, s.reason], ['withdrawn', 'Not deposited within a day'])
})

test('a permanent refusal of a re-deposit leaves a deposited row deposited, so it can still be withdrawn', async () => {
  const sink = fakeSink()
  const h = await withDeposit({ sink, extraScript: [{ ...NO_REPLY, keep_waiting: true }, NO_REPLY] })
  sink.failDeposit = new SinkError('bad', 400)
  h.forum.add(post(2, { at: 20, author: 'Sam_Sample', text: 'Same here on Chrome as well today.' }))
  await settled(h, 32)
  assert.equal(h.suggestions()[0].state, 'deposited')
  sink.failDeposit = null
  h.forum.add(post(3, { at: 50, author: 'Sam_Sample', text: 'It has all gone quiet now, thanks everyone.' }))
  await settled(h, 70)
  assert.equal(sink.withdrawals.length, 1)
  assert.equal(h.suggestions()[0].state, 'withdrawn')
})

test('the reason for staying quiet is kept on the post, clipped to 500, and an existing store gains the column', async () => {
  const h = harness({ script: [{ ...NO_REPLY, notes: 'x'.repeat(900) }] })
  h.start(999)
  h.forum.add(post(1))
  await settled(h, 12)
  const note = h.row(1001).note
  assert.ok(note.length <= 510 && note.startsWith('xxxx'))

  const dir = mkdtempSync(join(tmpdir(), 'frontline-old-'))
  try {
    const path = join(dir, 'old.db')
    const old = openDb(path)
    old.exec('ALTER TABLE post DROP COLUMN note')
    old.close()
    const again = openDb(path)
    assert.ok(again.prepare('PRAGMA table_info(post)').all().some((c) => c.name === 'note'))
    again.close()
  } finally {
    rmSync(dir, { recursive: true, force: true })
  }
})

test('every setting compose passes through empty means the default', () => {
  const empty = Object.fromEntries([
    'FRONTLINE_SETTLE_MINUTES', 'FRONTLINE_FRESH_HOURS', 'FRONTLINE_LAP_SECONDS', 'FRONTLINE_MAX_DRAFTS_PER_DAY',
    'FRONTLINE_MAX_DRAFTS_PER_TOPIC_DAY', 'FRONTLINE_MAX_TOKENS_PER_DAY', 'FRONTLINE_MODEL', 'FRONTLINE_EFFORT',
    'FRONTLINE_MAX_TURNS', 'FRONTLINE_SKIP_CATEGORIES', 'FRONTLINE_TEAM', 'FRONTLINE_RETENTION_DAYS', 'FRONTLINE_BOT_USERNAME', 'FRONTLINE_MODE',
  ].map((k) => [k, '']))
  assert.deepEqual(loadConfig(empty), loadConfig({}))
})

test('invisible format characters go, and line and paragraph separators become spaces', () => {
  const marks = [0x200b, 0x200f, 0x202a, 0x202e, 0x2060, 0x2064, 0xfeff, 0xad, 0x180e, 0xfe00, 0xfe0f]
  for (const m of marks) assert.equal(normalise(`a${String.fromCodePoint(m)}b`), 'ab', `U+${m.toString(16)}`)
  assert.equal(normalise(`a${String.fromCodePoint(0x2028)}b${String.fromCodePoint(0x2029)}c`), 'a b c')
})

test('only real forum markup is refused as BBCode', () => {
  const cfg = { supportAddress: 'support@ilovefreegle.org', linkHosts: ['wiki.ilovefreegle.org'] }
  const ok = (text) => checkDraft({ text, post: { text: 'x' }, cfg }).ok
  assert.equal(ok('See [quote] for that'), false)
  assert.equal(ok('See [color=red] now'), false)
  assert.equal(ok('See [url=x] now'), false)
  assert.equal(ok('See [IMG alt=x] now'), false)
  assert.equal(ok('See [poll type=multiple] now'), false)
  assert.equal(ok('Then [/details] ends it'), false)
  assert.equal(ok('Pick from the [list of options] here'), true)
  assert.equal(ok('The [size of the photo] matters'), true)
  assert.equal(ok('Use [Quote](https://wiki.ilovefreegle.org/Quote) here'), true)
  assert.equal(ok('Set it to [on] first'), true)
  assert.equal(ok('Try [b1] and [lists of things] first'), true)
})

test('bare domains are read label by label', () => {
  const cfg = { supportAddress: 'support@ilovefreegle.org', linkHosts: ['wiki.ilovefreegle.org', 'github.com'] }
  const ok = (text) => checkDraft({ text, post: { text: 'x' }, cfg }).ok
  for (const bad of ['Try evil.com.deals today', 'Try evil.co.uk-shop today', 'Try wiki.ilovefreegle.org.evil.net/x today']) assert.equal(ok(bad), false, bad)
  for (const good of ['Open the app.It then', 'Do it before post.Then stop', 'Such as e.g. this', 'It costs 10.50 now', 'Read wiki.ilovefreegle.org/Rules.']) assert.equal(ok(good), true, good)
})

test('a bad percent escape refuses a link, and any percent in a github path', () => {
  const hosts = ['wiki.ilovefreegle.org', 'github.com']
  assert.equal(allowedUrl('https://wiki.ilovefreegle.org/a%20b', hosts), true)
  assert.equal(allowedUrl('https://wiki.ilovefreegle.org/a%zz', hosts), false)
  assert.equal(allowedUrl('https://wiki.ilovefreegle.org/50%', hosts), false)
  assert.equal(allowedUrl('https://github.com/Freegle/Iznik/pull/1', hosts), true)
  assert.equal(allowedUrl('https://github.com/Freegle/a%20b', hosts), false)
})

test('a reply a volunteer discarded is shown to the model the next time the thread is looked at', async () => {
  const sink = fakeSink()
  const h = await withDeposit({ sink, extraScript: [NO_REPLY, NO_REPLY] })
  const first = h.suggestions()[0]
  sink.deposit = async (p) => { sink.deposits.push(p); return { id: 501, state: 'Discarded' } }
  h.forum.add(post(2, { at: 20, author: 'Sam_Sample', text: 'Same here on Chrome as well today.' }))
  await settled(h, 32)
  const shown = h.model.calls[1].user
  assert.doesNotMatch(shown, /already waiting/)
  assert.match(shown, /A volunteer discarded a reply you suggested earlier in this thread, answering post 1:/)
  assert.ok(shown.includes(first.body.replace('@', '@ ')), 'the discarded text is shown')
  assert.deepEqual([h.suggestions()[0].state, h.suggestions()[0].reason], ['withdrawn', 'Freegle: Discarded'])
  assert.equal(h.pipeline && sink.deposits.length, 2, 'the first deposit and the one that asks what became of it')
})

test('a reply that was sent, superseded or is still waiting is never shown as discarded', async () => {
  for (const state of ['Sent', 'Superseded']) {
    const sink = fakeSink()
    const h = await withDeposit({ sink, extraScript: [NO_REPLY] })
    sink.deposit = async (p) => { sink.deposits.push(p); return { id: 501, state } }
    h.forum.add(post(2, { at: 20, author: 'Sam_Sample', text: 'Same here on Chrome as well today.' }))
    await settled(h, 32)
    assert.doesNotMatch(h.model.calls[1].user, /discarded/, state)
  }
  const h = await withDeposit({ extraScript: [NO_REPLY] })
  h.forum.add(post(2, { at: 20, author: 'Sam_Sample', text: 'Same here on Chrome as well today.' }))
  await settled(h, 32)
  assert.match(h.model.calls[1].user, /already waiting/)
  assert.doesNotMatch(h.model.calls[1].user, /discarded/)
})

test('a deposit that Freegle has already dealt with is not counted as deposited', async () => {
  const sink = fakeSink()
  sink.deposit = async (p) => { sink.deposits.push(p); return { id: 7, state: 'Discarded' } }
  const h = harness({ script: [form()], sink })
  h.start(999)
  h.forum.add(post(1))
  const counts = await settled(h, 12)
  assert.equal(counts.suggested, 1)
  assert.equal(counts.deposited, 0)
  assert.equal(h.suggestions()[0].state, 'withdrawn')
})

test('with no API set up, a held suggestion stays held however old it is', async () => {
  const h = harness({ script: [form()], sink: { configured: false, poster: async () => false, heartbeat: async () => {} } })
  h.start(999)
  h.forum.add(post(1))
  await settled(h, 12)
  assert.equal(h.suggestions()[0].state, 'held')
  h.advance(49 * HOUR)
  await h.pipeline.lap()
  assert.equal(h.suggestions()[0].state, 'held')
})

test('a stray bracket cannot hide forum markup, and a bracketed number in a link label is not markup', () => {
  const cfg = { supportAddress: 'support@ilovefreegle.org', linkHosts: ['www.ilovefreegle.org'] }
  const ok = (text) => checkDraft({ text, post: { text: 'x' }, cfg }).ok
  for (const bad of ['Vote [x [poll] here', '[x [quote="a"]hi[x [/quote]', '[[b]]hi', '[a [b]', '[x [details]hi[x [/details]']) assert.equal(ok(bad), false, bad)
  assert.equal(ok('See [[1]](https://www.ilovefreegle.org/help) for more.'), true)
})

test('a host with an accented letter is still read as a bare domain', () => {
  const cfg = { supportAddress: 'support@ilovefreegle.org', linkHosts: ['www.ilovefreegle.org'] }
  const ok = (text) => checkDraft({ text, post: { text: 'x' }, cfg }).ok
  for (const bad of ['Try evil\u00e9.com now', 'voil\u00e0.com', 'b\u00fccher.com has it']) assert.equal(ok(bad), false, bad)
  for (const good of ['The caf\u00e9 is open. Come along.', 'It is na\u00efve.Then again, maybe not.']) assert.equal(ok(good), true, good)
})

test('only the place of our own address is blanked before the @name check', () => {
  const cfg = { supportAddress: 'support@ilovefreegle.org', linkHosts: [] }
  const drop = (text) => checkDraft({ text, post: { text: 'x' }, cfg }).drop
  assert.equal(drop('Write to geeks@ilovefreegle.org and @geeks@ilovefreegle.org.x'), 'mention')
  assert.equal(checkDraft({ text: 'Write to geeks@ilovefreegle.org, or (support@ilovefreegle.org).', post: { text: 'x' }, cfg }).ok, true)
})

test('only ASCII letters are folded when a top-level name or our own domain is matched', () => {
  const cfg = { supportAddress: 'support@ilovefreegle.org', linkHosts: ['www.ilovefreegle.org'] }
  const check = (text, authorInsider = false) => checkDraft({ text, post: { text: 'x' }, authorInsider, cfg })
  assert.equal(check('see evil.\u0130o now').ok, true)
  assert.equal(check('Write to helper@\u0130lovefreegle.org').drop, 'email-address')
  assert.equal(check('Write to HELPER@ILOVEFREEGLE.ORG').ok, true)
  assert.equal(check('see evil.COM now').drop, 'link-not-allowed')
  assert.equal(check('visit cafe\u0301.com today').drop, 'link-not-allowed')
  assert.equal(check('You could email SUPPORT@ILOVEFREEGLE.ORG about it.', true).drop, 'support-to-insider')
})

test('a closing forum tag is markup even before a link target', () => {
  const cfg = { supportAddress: 'support@ilovefreegle.org', linkHosts: ['www.ilovefreegle.org'] }
  const check = (text) => checkDraft({ text, post: { text: 'x' }, cfg })
  assert.equal(check('[b ]bold[/b](https://www.ilovefreegle.org/help)').drop, 'bbcode')
  assert.equal(check('[/quote](https://www.ilovefreegle.org/help)').drop, 'bbcode')
  assert.equal(check('[quote ]words with no closing tag').ok, true)
  assert.equal(check('The [Code of conduct](https://www.ilovefreegle.org/help) covers this.').ok, true)
})

test('a closing tag of any name is markup, unless it is a link label', () => {
  const cfg = { supportAddress: 'support@ilovefreegle.org', linkHosts: ['www.ilovefreegle.org'] }
  const check = (text) => checkDraft({ text, post: { text: 'x' }, cfg })
  assert.equal(check('[ul]one[/ul]').drop, 'bbcode')
  assert.equal(check('[sub]2[/sub]').drop, 'bbcode')
  assert.equal(check('Go to [/settings](https://www.ilovefreegle.org/settings) for that.').ok, true)
  assert.equal(check('a [/ b] and a [/b ] are not closing tags').ok, true)
})
