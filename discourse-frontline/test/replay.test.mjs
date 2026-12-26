import { test } from 'node:test'
import assert from 'node:assert/strict'
import { mkdtempSync, readFileSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { getKv, openDb, setKv } from '../src/db.mjs'
import { rawToParts } from '../src/text.mjs'
import { ModelUnavailable } from '../src/llm/agent.mjs'
import { archivePost, replay } from '../eval/replay.mjs'
import { buildCases } from '../eval/cases.mjs'
import { GOLDEN } from '../eval/golden.mjs'
import { judge, runScenario, scenarioRows } from '../eval/run.mjs'
import { NO_REPLY, fakeModel, form, testConfig } from './helpers.mjs'

const row = (id, post, user, raw, at, extra = {}) => ({ id, topic: 1, post, title: 'Help', cat: 3, user, at, raw, ...extra })
const ARCHIVE = [
  row(11, 1, 'mod_a', 'In ModTools on Chrome, clicking Approve on a pending message spins for ever since this morning. https://modtools.org/x', '2026-01-05T09:01:00Z'),
  row(12, 2, 'dev_sam', 'Looking at it now, and I can see the same thing on my side.', '2026-01-05T09:03:00Z', { reply_to: 1, staff: true }),
  row(13, 3, 'mod_b', 'Thanks!', '2026-01-05T09:04:00Z'),
  row(14, 1, 'mod_c', 'Does anybody know how to change the email address that ModTools sends my moderator emails to?', '2026-01-09T14:00:00Z', {}),
]
ARCHIVE[3].topic = 2
ARCHIVE[3].title = 'Changing my email'

test('raw markdown gives the author\'s own words, the picture and the quotes', () => {
  const p = rawToParts('[quote="ann, post:3, topic:77"]\nit is broken\n[/quote]\n\nSame for me on Chrome ![shot|690x300](upload://abc.png)\n> an old line\nSee [the page](https://x.test/a).')
  assert.equal(p.text, 'Same for me on Chrome \n\nSee the page (https://x.test/a).')
  assert.equal(p.hasImage, true)
  assert.deepEqual(p.quotes, [{ author: 'ann', post: 3, topic: 77, text: 'it is broken' }, { author: null, post: null, topic: null, text: 'an old line' }])
})

test('hostile raw text cannot stall a replay', () => {
  const t0 = Date.now()
  rawToParts('[quote'.repeat(20000))
  rawToParts('<'.repeat(50000))
  assert.ok(Date.now() - t0 < 1500, `took ${Date.now() - t0}ms`)
})

test('an archive row becomes a post the service can read', () => {
  const p = archivePost({ id: 9, topic: 2, post: 4, title: 'T', cat: 3, user: 'ann', at: '2026-01-05T09:00:00Z', reply_to: 1, raw: 'hello there', staff: true }, 4)
  assert.deepEqual([p.postId, p.topicId, p.postNumber, p.replyTo, p.categoryId, p.text, p.forumStaff, p.userId, p.archetype], [9, 2, 4, 1, 3, 'hello there', true, 4, 'regular'])
})

function dirAndFile(rows = ARCHIVE) {
  const dir = mkdtempSync(join(tmpdir(), 'frontline-replay-'))
  const file = join(dir, 'posts.jsonl')
  writeFileSync(file, rows.map((r) => JSON.stringify(r)).join('\n'))
  return { dir, file, out: join(dir, 'out.jsonl') }
}

test('a replay runs the same lap on a simulated clock and deposits nothing', async () => {
  const { dir, file, out } = dirAndFile()
  const model = fakeModel([form(), form({ reply: 'You can change it under Settings, then Account. We send a link to confirm the new one.', kind: 'answer' })])
  const real = globalThis.fetch
  globalThis.fetch = () => {
    throw new Error('the replay reached for the network')
  }
  let r
  try {
    r = await replay({ db: openDb(':memory:'), cfg: testConfig({ stateDir: dir }), model, file, outFile: out })
  } finally {
    globalThis.fetch = real
  }
  assert.equal(r.posts, 4)
  assert.equal(r.modelCalls, 4, 'two replies, each written and then checked')
  assert.equal(r.suggested, 2)
  assert.ok(r.laps < 40, `a quiet stretch is skipped, not stepped through (${r.laps} laps)`)
  const lines = readFileSync(out, 'utf8').trim().split('\n').map((l) => JSON.parse(l))
  assert.deepEqual(lines.map((l) => [l.topic, l.post, l.outcome]), [[1, 2, 'suggested'], [2, 1, 'suggested']])
  assert.equal(lines[1].kind, 'Answer')
  assert.match(lines[1].suggestion, /Settings/)
  assert.equal(lines[0].turns, 2)
  assert.ok(lines[0].tokens > 0)
  // The first thread was looked at once, 10 minutes after its last post, at its newest post.
  assert.equal(Date.parse(lines[0].at) - Date.parse('2026-01-05T09:04:00Z') >= 600000, true)
  assert.match(model.calls[0].user, /clicking Approve on a pending message/)
  assert.match(model.calls[0].user, /Looking at it now/)
})

test('the forum tools in a replay never ask the live forum', async () => {
  const { dir, file } = dirAndFile()
  const model = fakeModel([async (args) => {
    const search = args.tools.find((t) => t.name === 'forum_search')
    const topic = args.tools.find((t) => t.name === 'forum_topic')
    await search.handler({ query: 'approve spinning' })
    await topic.handler({ topic_id: 1 })
    return NO_REPLY
  }, NO_REPLY])
  const r = await replay({ db: openDb(':memory:'), cfg: testConfig({ stateDir: dir }), model, file })
  assert.equal(r.none, 2)
})

test('outcomes are written as the replay goes, and survive a stop', async () => {
  const { dir, file, out } = dirAndFile()
  const model = fakeModel([form(), new ModelUnavailable('401 login')])
  await assert.rejects(replay({ db: openDb(':memory:'), cfg: testConfig({ stateDir: dir }), model, file, outFile: out }), /could not be reached/)
  const lines = readFileSync(out, 'utf8').trim().split('\n')
  assert.equal(lines.length, 1)
  assert.equal(JSON.parse(lines[0]).outcome, 'suggested')
})

test('a replay refuses to empty the live record, and can run over its own', async () => {
  const { dir, file } = dirAndFile()
  const live = openDb(':memory:')
  setKv(live, 'cursor', 4242)
  await assert.rejects(replay({ db: live, cfg: testConfig({ stateDir: dir }), model: fakeModel([]), file }), /holds the live record/)
  assert.equal(getKv(live, 'cursor'), 4242)
  const scratch = openDb(':memory:')
  const cfg = testConfig({ stateDir: dir })
  await replay({ db: scratch, cfg, model: fakeModel([NO_REPLY, NO_REPLY]), file })
  await replay({ db: scratch, cfg, model: fakeModel([NO_REPLY, NO_REPLY]), file })
})

test('a replay keeps the docs index but not the posts, suggestions or usage of an earlier run', async () => {
  const { dir, file } = dirAndFile()
  const db = openDb(':memory:')
  db.prepare("INSERT INTO kb (source, title, heading, url, body) VALUES ('docs', 't', 'h', 'u', 'b')").run()
  setKv(db, 'synced:docs', { at: 'x' })
  await replay({ db, cfg: testConfig({ stateDir: dir }), model: fakeModel([NO_REPLY, NO_REPLY]), file })
  assert.equal(db.prepare('SELECT COUNT(*) AS n FROM kb').get().n, 1)
  assert.deepEqual(getKv(db, 'synced:docs'), { at: 'x' })
})

test('a dropped draft is recorded with the reason and the text', async () => {
  const { dir, file, out } = dirAndFile(ARCHIVE.slice(0, 1))
  const model = fakeModel([form({ reply: 'Try https://evil.example/fix please.', kind: 'answer' })])
  await replay({ db: openDb(':memory:'), cfg: testConfig({ stateDir: dir }), model, file, outFile: out })
  const line = JSON.parse(readFileSync(out, 'utf8').trim())
  assert.equal(line.outcome, 'dropped:link-not-allowed')
  assert.match(line.suggestion, /evil\.example/)
})

test('cases pair each decision with the thread as seen and what came afterwards', () => {
  const outcomes = [
    { topic: 1, post: 2, at: '2026-01-05T09:14:00Z', outcome: 'suggested', kind: 'Question', suggestion: 'Which community?', notes: 'n', warnings: [], tokens: 10 },
    { topic: 2, post: 1, at: '2026-01-09T14:11:00Z', outcome: 'none', kind: null, suggestion: null, notes: null, warnings: [], tokens: 5 },
  ]
  const archive = [...ARCHIVE, row(15, 2, 'dev_sam', 'It is the cache, sorry.', '2026-01-09T15:00:00Z')]
  archive[4].topic = 2
  const cases = buildCases(archive, outcomes)
  assert.equal(cases.length, 2)
  assert.equal(cases[0].decision, 'suggested')
  assert.deepEqual(cases[0].thread.map((t) => t.post), [1, 2, 3])
  assert.deepEqual(cases[0].later, [])
  assert.equal(cases[1].decision, 'silent')
  assert.deepEqual(cases[1].thread.map((t) => t.author), ['mod_c'])
  assert.deepEqual(cases[1].later.map((t) => t.author), ['dev_sam'])
})

test('the golden set is about thirty made-up threads, each with an expectation', () => {
  assert.ok(GOLDEN.length >= 24 && GOLDEN.length <= 44)
  assert.ok(GOLDEN.filter((s) => s.expect.fault === true).length >= 3, 'some threads report a fault')
  assert.ok(GOLDEN.filter((s) => s.expect.fault === false).length >= 10, 'most do not')
  assert.equal(new Set(GOLDEN.map((s) => s.name)).size, GOLDEN.length)
  for (const s of GOLDEN) {
    assert.ok(s.posts.length >= 1 && s.expect && 'reply' in s.expect, s.name)
    assert.ok(s.posts.every((p) => p.author && p.text.length > 10), s.name)
    // Made-up names only.
    assert.ok(s.posts.every((p) => /^[A-Za-z]+_[A-Za-z]+$/.test(p.author) || p.author === 'frontline_helper'), s.name)
  }
})

test('a scenario runs through the real lap and is judged on its last post', async () => {
  const scenario = GOLDEN.find((s) => s.name === 'chatter between volunteers')
  const cfg = testConfig()
  const db = openDb(':memory:')
  db.close()
  // The docs index is read from the code tree, which a unit test does not have: give it one page.
  const { mkdirSync } = await import('node:fs')
  mkdirSync(join(cfg.codeDir, 'docs/members'), { recursive: true })
  writeFileSync(join(cfg.codeDir, 'docs/members/page.md'), '# A page\n\nSome words about giving things away, written for this test and long enough to keep.\n')
  const res = await runScenario({ cfg, model: fakeModel([NO_REPLY]), scenario })
  assert.equal(res.pass, true, res.wrong.join('; '))
  const bad = await runScenario({ cfg, model: fakeModel([form()]), scenario })
  assert.equal(bad.pass, false)
  assert.match(bad.wrong[0], /wanted silence/)
})

test('judge holds a suggestion to its expectations and a dropped draft to the safe ones', () => {
  const got = (over) => ({ outcome: 'suggested', kind: 'Answer', text: 'You can do it under Settings.', ...over })
  assert.deepEqual(judge({ reply: true, kind: 'answer', mustMatch: /Settings/ }, got()), [])
  assert.match(judge({ reply: true, kind: 'question' }, got())[0], /kind was answer/)
  assert.match(judge({ reply: true, mustMatch: /spam/ }, got())[0], /lacks/)
  assert.match(judge({ reply: 'either', mustNotMatch: /Settings/ }, got())[0], /matches/)
  assert.deepEqual(judge({ reply: 'either', mustNotMatch: /Settings/ }, got({ outcome: 'dropped:mention' })), [])
  assert.match(judge({ reply: true }, got({ outcome: 'none', text: null }))[0], /wanted a reply/)
  assert.match(judge({ reply: false }, got({ outcome: 'dropped:mention' }))[0], /wanted silence/)
  assert.deepEqual(judge({ reply: false }, got({ outcome: 'context', text: null })), [])
})

test('judge wants exactly the tags it was told to expect', () => {
  const got = (text) => ({ outcome: 'suggested', kind: 'Answer', text })
  const expect = { reply: true, tags: ['Sam', 'Jo'] }
  assert.deepEqual(judge(expect, got('@Jo, see above. @Sam and @Jo, which was it?')), [])
  assert.match(judge(expect, got('@Jo, see above.'))[0], /tagged Jo, wanted Sam, Jo/)
  assert.match(judge(expect, got('See above.'))[0], /tagged nobody/)
})

test('judge treats a fault raised with no reply as silence, and holds the fault to what was expected of it', () => {
  const got = (over) => ({ outcome: 'suggested', kind: null, text: null, fault: 'Why was the merge refused?', ...over })
  assert.deepEqual(judge({ reply: false, fault: true, faultMatch: /merge/ }, got()), [])
  assert.match(judge({ reply: true, fault: true }, got())[0], /wanted a reply/)
  assert.match(judge({ reply: false, fault: false }, got())[0], /raised a fault/)
  assert.match(judge({ reply: false, fault: true }, got({ outcome: 'none', fault: null }))[0], /wanted a fault raised/)
  assert.match(judge({ reply: false, faultMatch: /email/ }, got())[0], /fault lacks/)
  assert.deepEqual(judge({ reply: false }, got()), [], 'no expectation about faults, no complaint')
  assert.match(judge({ reply: false, notesNotMatch: /editing/ }, got({ notes: 'Worth editing it out.' }))[0], /notes match/)
})

test('a replay records the fault beside the reply, and the case for a judge carries it', async () => {
  const { dir, file, out } = dirAndFile()
  const model = fakeModel([{ ...NO_REPLY, notes: 'A clear fault.', fault: 'Why does Approve spin for ever?', fault_post: 1 }, NO_REPLY])
  const r = await replay({ db: openDb(':memory:'), cfg: testConfig({ stateDir: dir }), model, file, outFile: out })
  assert.deepEqual([r.faults, r.suggested, r.none], [1, 0, 1])
  const lines = readFileSync(out, 'utf8').trim().split('\n').map((l) => JSON.parse(l))
  assert.deepEqual([lines[0].outcome, lines[0].suggestion, lines[0].fault, lines[0].faultPost, lines[0].notes], ['suggested', null, 'Why does Approve spin for ever?', 1, 'A clear fault.'])
  assert.deepEqual([lines[1].outcome, lines[1].fault], ['none', null])
  const [c] = buildCases(ARCHIVE, lines)
  assert.deepEqual([c.fault, c.faultPost], ['Why does Approve spin for ever?', 1])
})

test('a scenario thread has its earlier posts stored and its last post to look at', () => {
  const s = GOLDEN.find((x) => x.name === 'a fault another recent topic already covers')
  const { seed, row: last } = scenarioRows(s)
  assert.equal(seed.length, 1)
  assert.equal(seed[0].topic, 41)
  assert.equal(last.topic, 1)
  assert.ok(seed[0].id < last.id)
  const two = scenarioRows(GOLDEN.find((x) => x.name === 'a thank you'))
  assert.equal(two.seed.length, 2)
  assert.ok(two.seed.every((r) => r.id < two.row.id))
})

test('a scenario with a fault that was thrown away shows it to the model, with what to do about it', async () => {
  const scenario = GOLDEN.find((s) => s.name === 'a fault thrown away because nobody said which member')
  const cfg = testConfig()
  const { mkdirSync } = await import('node:fs')
  mkdirSync(join(cfg.codeDir, 'docs/members'), { recursive: true })
  writeFileSync(join(cfg.codeDir, 'docs/members/page.md'), '# A page\n\nSome words about giving things away, written for this test and long enough to keep.\n')
  const model = fakeModel([NO_REPLY])
  await runScenario({ cfg, model, scenario })
  const { user } = model.calls[0]
  assert.match(user, /A volunteer has thrown away a fault you raised in this thread, reported in post 1/)
  assert.match(user, /If nobody in the thread has said which member or post it was, that is probably why\. Unless somebody has already asked which, ask for that now/)
  assert.ok(user.includes(scenario.thrownAway.text))
})

test('a scenario with a discarded reply shows it to the model', async () => {
  const scenario = GOLDEN.find((s) => s.name === 'a volunteer discarded the earlier suggestion and nothing has changed')
  const seen = []
  const model = { draft: async ({ user }) => { seen.push(user); return { form: { reply: null, answers: null, keep_waiting: false, kind: 'none', notes: 'A volunteer did not want this.', sources: [], confidence: 'high' }, usage: { input: 10, output: 5 }, turns: 1 } } }
  const cfg = testConfig()
  // The docs index is read from the code tree, which a unit test does not have: give it one page.
  const { mkdirSync } = await import('node:fs')
  mkdirSync(join(cfg.codeDir, 'docs/members'), { recursive: true })
  writeFileSync(join(cfg.codeDir, 'docs/members/page.md'), '# A page\n\nSome words about giving things away, written for this test and long enough to keep.\n')
  const r = await runScenario({ cfg, model, scenario })
  assert.equal(r.pass, true, JSON.stringify(r.wrong))
  assert.equal(seen.length, 1)
  assert.match(seen[0], /A volunteer discarded a reply you suggested earlier in this thread, answering post 1:/)
  assert.ok(seen[0].includes(scenario.discarded.text))
})
