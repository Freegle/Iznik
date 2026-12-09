// Text rules, version 2: what is normalised, what is refused, and the new reviewer notes.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { allowedUrl, checkDraft, hardFailure, normalise, softWarnings } from '../src/checks.mjs'

const hosts = ['discourse.ilovefreegle.org', 'wiki.ilovefreegle.org', 'www.ilovefreegle.org', 'ilovefreegle.org', 'modtools.org', 'www.modtools.org', 'github.com']
const cfg = { supportAddress: 'support@ilovefreegle.org', linkHosts: hosts }
const post = { text: 'Approving spins for ages.' }
const fails = (text, authorInsider = false) => hardFailure(normalise(text), { authorInsider, cfg })

test('line endings become line feeds, invisible characters go, odd spaces become spaces, the ends are trimmed', () => {
  assert.equal(normalise('a\r\nb\rc'), 'a\nb\nc')
  assert.equal(normalise('a​b‌c‍d⁠e﻿f­g'), 'abcdefg')
  assert.equal(normalise('a b c d e f　g\u0085h\u000Bi\u000Cj'), 'a b c d e f g h i j')
  assert.equal(normalise('\n\t  hello  \t\n'), 'hello')
  assert.equal(normalise('keep\ttabs'), 'keep\ttabs')
})

test('style: a dash at the start of a line is a list dash, any other becomes a comma, and blank runs shrink', () => {
  assert.equal(normalise('Try these:\n— one\n– two'), 'Try these:\n- one\n- two')
  assert.equal(normalise('Wait — it works'), 'Wait, it works')
  assert.equal(normalise('Wait\t–\tit works'), 'Wait, it works')
  assert.equal(normalise('a —\nb'), 'a,\nb', 'a line break is never swallowed')
  assert.equal(normalise('a   \nb\n\n\n\nc'), 'a\nb\n\nc')
})

test('normalising twice changes nothing more', () => {
  const once = normalise('x —​ y \r\n\r\n\r\n\r\nz  ')
  assert.equal(normalise(once), once)
})

test('the text that is checked is the normalised text, so a hidden character cannot hide a mention or a number', () => {
  assert.equal(fails('Over to @​Sam for this.'), 'mention')
  assert.equal(fails('Ring 07700 900123 now.'), 'phone-number')
  assert.equal(checkDraft({ text: 'Fine text\r\nhere.', post, cfg }).text, 'Fine text\nhere.')
})

test('each hard check names itself, in the agreed order', () => {
  assert.equal(fails('Read [the wiki][1] first.'), 'reference-link')
  assert.equal(fails('[wiki]: https://wiki.ilovefreegle.org/x'), 'reference-link')
  assert.equal(fails('See //evil.example/x'), 'link-not-allowed')
  assert.equal(fails('See (//evil.example/x)'), 'link-not-allowed')
  assert.equal(fails('Go to evil.com/free'), 'link-not-allowed')
  assert.equal(fails('Go to evil.co.uk now'), 'link-not-allowed')
  assert.equal(fails('mailto:x@y.org'), 'bad-scheme')
  assert.equal(fails('Mail jo@bücher.example'), 'email-address')
  assert.equal(fails('Thanks.@admin'), 'mention')
  assert.equal(fails('Ring +44 (0)7700 900123'), 'phone-number')
  // A reference link is judged before a link target, and a link before an address.
  assert.equal(fails('[a][1] and https://evil.example and x@gmail.com'), 'reference-link')
  assert.equal(fails('https://evil.example and x@gmail.com'), 'link-not-allowed')
})

test('ordinary text with full stops, dates and our own addresses passes', () => {
  assert.equal(fails('Open the post.Then choose Edit.'), null)
  assert.equal(fails('It is on wiki.ilovefreegle.org/Rules if you want to read more.'), null)
  assert.equal(fails('Use a clear title, e.g. "Sofa". That is, i.e. this, etc.'), null)
  assert.equal(fails('It ran on 01.12.2026 at 10.30.'), null)
  assert.equal(fails('For a new community, mentors@ilovefreegle.org, or (Mentors@iLoveFreegle.org) can help.'), null)
  assert.equal(fails('Email "support@ilovefreegle.org".'), null)
})

test('the support side is kept away from the mailbox however it is put', () => {
  for (const t of ['Please email support@ilovefreegle.org.', 'Raise it with support.', 'Drop support a line.', 'Send the details to support.', 'Tell support.', 'Ask the support team.', 'Use the support mailbox.', 'support at ilovefreegle dot org']) {
    assert.equal(fails(t, true), 'support-to-insider', t)
    assert.equal(fails(t, false), null, `${t} is fine for an ordinary writer`)
  }
  assert.equal(fails('Thanks for your support on this. The Support Tools page shows the count.', true), null)
})

test('a link is judged as written: no port, no user name, no odd host, no trailing dot, no climbing out of Freegle', () => {
  const ok = (u) => allowedUrl(u, hosts)
  assert.equal(ok('https://wiki.ilovefreegle.org/Rules'), true)
  assert.equal(ok('HTTPS://WIKI.ILOVEFREEGLE.ORG/Rules'), true)
  assert.equal(ok('http://www.ilovefreegle.org'), true)
  assert.equal(ok('https://github.com/Freegle/Iznik/pull/2049'), true)
  assert.equal(ok('https://wiki.ilovefreegle.org:443/Rules'), false)
  assert.equal(ok('https://wiki.ilovefreegle.org:8443/Rules'), false)
  assert.equal(ok('https://user@wiki.ilovefreegle.org/'), false)
  assert.equal(ok('https:///wiki.ilovefreegle.org/Rules'), false)
  assert.equal(ok('https://wiki.ilovefreegle.org./Rules'), false)
  assert.equal(ok('https://wiki.ilovefreegle.org.'), false)
  assert.equal(ok('https://wiki.ilovefreegle.org\\@evil.example/'), false)
  assert.equal(ok('https://wiki.ilovefreegle.org.evil.tld/'), false)
  assert.equal(ok('ftp://wiki.ilovefreegle.org/'), false)
  assert.equal(ok('//wiki.ilovefreegle.org/'), false)
  assert.equal(ok('not a url'), false)
  assert.equal(ok('https://github.com/Freegle'), false)
  assert.equal(ok('https://github.com/freegle/Iznik'), false)
  assert.equal(ok('https://github.com/other/x'), false)
  assert.equal(ok('https://github.com/Freegle/../other/x'), false)
  assert.equal(ok('https://github.com/Freegle/./Iznik'), false)
  assert.equal(ok('https://github.com/Freegle/%2e%2E/other'), false)
  assert.equal(ok('https://github.com/Freegle/a%2Fb'), false)
  assert.equal(ok('https://github.com/Freegle/a%5Cb'), false)
})

test('a markdown link target is judged as written, with nothing trimmed', () => {
  assert.equal(fails('[the wiki](https://wiki.ilovefreegle.org.)'), 'link-not-allowed')
  assert.equal(fails('[the wiki](https://wiki.ilovefreegle.org/Rules)'), null)
  assert.equal(fails('[x]( https://wiki.ilovefreegle.org/Rules)'), null)
  assert.equal(fails('[x](/relative)'), 'link-not-allowed')
})

test('soft notes: a file name, a long number and a wider promise', () => {
  const warnings = (text) => checkDraft({ text, post, cfg }).warnings
  assert.ok(warnings('It is in pages/index.vue somewhere.').includes('Names a file'))
  assert.ok(warnings('Look at config.json first.').includes('Names a file'))
  assert.ok(!warnings('Visit the pages for more.').includes('Names a file'))
  assert.ok(warnings('Your id is 123456 here.').includes('Contains a long number'))
  assert.ok(!warnings('It happened 1234 times.').includes('Contains a long number'))
  for (const t of ['Someone will look at it.', 'A developer will fix it.', 'The team will sort it.', "We'll pick it up.", 'We will get it done.']) {
    assert.ok(warnings(t).includes('Promises something'), t)
  }
  assert.ok(!warnings('The team looks at it daily.').includes('Promises something'))
})

test('a long reply is flagged for the reviewer, a short one is not', () => {
  const cfg = { linkHosts: ['wiki.ilovefreegle.org'], supportAddress: 'support@ilovefreegle.org', codeDir: '/nonexistent' }
  const short = 'You can change that under Settings. It takes effect straight away.'
  const long = Array.from({ length: 20 }, () => 'This is one more plain sentence.').join(' ')
  assert.deepEqual(softWarnings(short, { cfg }).filter((w) => w.startsWith('Long:')), [])
  assert.deepEqual(softWarnings(long, { cfg }).filter((w) => w.startsWith('Long:')), ['Long: 120 words'])
})
