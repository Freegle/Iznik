import { test } from 'node:test'
import assert from 'node:assert/strict'
import fs from 'node:fs'
import os from 'node:os'
import path from 'node:path'
import { assertFixtureMatchesGoCopy } from './helpers.mjs'
import { checkDraft, checkFault, normalise, quoteFor, allowedUrl, MAX_REPLY_CHARS } from '../src/checks.mjs'

const fixture = JSON.parse(fs.readFileSync(new URL('./fixtures/reply_texts.json', import.meta.url), 'utf8'))
const cfg = {
  supportAddress: fixture.supportAddress,
  linkHosts: [fixture.forumHost, 'wiki.ilovefreegle.org', 'www.ilovefreegle.org', 'ilovefreegle.org', 'modtools.org', 'www.modtools.org', 'github.com'],
}
const post = { text: 'Approving spins for ages.' }

// The cases shared with the Go checker. The one intended difference is the length limit
// (1500 here, 2000 there), which the "too long" text exceeds on both.
for (const c of fixture.cases) {
  test(`shared case: ${c.name}`, () => {
    const r = checkDraft({ text: c.text, post, authorInsider: c.authorTeam, people: c.people, cfg })
    assert.equal(r.ok, c.ok, `${c.name}: ${r.drop}`)
  })
}

test('the shared file matches the Go copy (CI fails if the copy is missing)', () => {
  assertFixtureMatchesGoCopy(new URL('./fixtures/reply_texts.json', import.meta.url).pathname, new URL('../../iznik-server-go/forumreply/testdata/reply_texts.json', import.meta.url).pathname)
})

test('a missing Go copy fails when CI is set and passes quietly otherwise', () => {
  const missing = new URL('./fixtures/no-such-copy.json', import.meta.url).pathname
  const ours = new URL('./fixtures/reply_texts.json', import.meta.url).pathname
  assert.throws(() => assertFixtureMatchesGoCopy(ours, missing, { CI: 'true' }), /Go copy/)
  assert.doesNotThrow(() => assertFixtureMatchesGoCopy(ours, missing, {}))
})

const drop = (text, over = {}) => checkDraft({ text, post, cfg, ...over })

test('dashes used as punctuation become commas, blank runs shrink and trailing spaces go', () => {
  assert.equal(normalise('One — two–three.  \n\n\n\nFour.'), 'One, two, three.\n\nFour.')
  assert.equal(drop('Try this — then that.').text, 'Try this, then that.')
})

test('drops name the check that failed', () => {
  assert.equal(drop('   ').drop, 'empty')
  assert.equal(drop('a'.repeat(MAX_REPLY_CHARS + 1)).drop, 'too-long')
  assert.equal(drop('a'.repeat(MAX_REPLY_CHARS)).ok, true)
  assert.equal(drop('x <b>y</b>').drop, 'html')
  assert.equal(drop('[quote]x[/quote]').drop, 'bbcode')
  assert.equal(drop('![a](https://wiki.ilovefreegle.org/a.png)').drop, 'image')
  assert.equal(drop('See https://evil.example/x').drop, 'link-not-allowed')
  assert.equal(drop('[a](javascript:x)').drop, 'link-not-allowed')
  assert.equal(drop('Ask a@gmail.com').drop, 'email-address')
  assert.equal(drop('Hello @sam').drop, 'mention')
  assert.equal(drop('Hello @sam', { people: ['Sam'] }).ok, true)
  assert.equal(drop('Ring 07700 900123').drop, 'phone-number')
  assert.equal(drop('Email support@ilovefreegle.org', { authorInsider: true }).drop, 'support-to-insider')
  assert.equal(drop('Email support@ilovefreegle.org').ok, true)
})

test('a post with nothing to quote gets no suggestion', () => {
  assert.equal(drop('Fine.', { post: { text: '   ' } }).drop, 'nothing-to-quote')
  assert.equal(quoteFor({ text: 'Mail me at a@b.co [quote]' }), 'Mail me at (email address) (quote)')
})

test('links and hosts', () => {
  assert.equal(allowedUrl('https://wiki.ilovefreegle.org/x', cfg.linkHosts), true)
  assert.equal(allowedUrl('https://github.com/Freegle/Iznik', cfg.linkHosts), true)
  assert.equal(allowedUrl('https://github.com/other/x', cfg.linkHosts), false)
  assert.equal(allowedUrl('https://user@wiki.ilovefreegle.org/', cfg.linkHosts), false)
  assert.equal(allowedUrl('ftp://wiki.ilovefreegle.org/', cfg.linkHosts), false)
  assert.equal(allowedUrl('not a url', cfg.linkHosts), false)
})

test('a fault question tags nobody, whoever has posted', () => {
  assert.equal(checkFault({ text: '@Sam says it stopped.', people: ['Sam'], cfg }).drop, 'mention')
})

test('soft warnings: unseen link, promise and stock phrase', () => {
  const link = 'https://wiki.ilovefreegle.org/Moderating_members'
  assert.deepEqual(drop(`See ${link}.`, { seen: new Set([link]) }).warnings, [])
  assert.deepEqual(drop(`See ${link}.`).warnings, [`Check this link: ${link}`])
  assert.ok(drop('I will tell you soon. I’ll let you know.').warnings.includes('Promises something'))
  assert.ok(drop('It will be fixed.').warnings.includes('Promises something'))
  assert.ok(drop('I hope this helps.').warnings.includes('Stock phrase: I hope this helps'))
  assert.deepEqual(drop('Try again in the app. It may help.').warnings, [])
})

test('a link to a page that exists in the code tree needs no check', () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'checks-'))
  try {
    fs.mkdirSync(path.join(dir, 'iznik-nuxt3/pages/message'), { recursive: true })
    fs.mkdirSync(path.join(dir, 'iznik-nuxt3/modtools/pages/members'), { recursive: true })
    fs.writeFileSync(path.join(dir, 'iznik-nuxt3/pages/settings.vue'), '')
    fs.writeFileSync(path.join(dir, 'iznik-nuxt3/pages/message/[id].vue'), '')
    fs.writeFileSync(path.join(dir, 'iznik-nuxt3/modtools/pages/members/approved.vue'), '')
    const c = { ...cfg, codeDir: dir }
    const warn = (u) => checkDraft({ text: `See ${u} now.`, post, cfg: c }).warnings
    assert.deepEqual(warn('https://www.ilovefreegle.org/settings'), [])
    assert.deepEqual(warn('https://www.ilovefreegle.org/message/123'), [])
    assert.deepEqual(warn('https://modtools.org/members/approved'), [])
    assert.deepEqual(warn('https://www.ilovefreegle.org/nothing-here'), ['Check this link: https://www.ilovefreegle.org/nothing-here'])
  } finally {
    fs.rmSync(dir, { recursive: true, force: true })
  }
})

test('a volunteer is not warned about how long or how hard to read a reply is', () => {
  const tangled = 'Notwithstanding the aforementioned considerations, administrators occasionally experience complications, which they and everybody else who looks after a community of any size would in the ordinary way of things prefer to do without. '
  assert.deepEqual(drop(tangled.repeat(4)).warnings, [])
})
