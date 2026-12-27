// The helper is shown the pictures in a thread: finding them in a post, fetching them from the forum, and
// putting them in front of the model that writes and the one that checks.

import { test } from 'node:test'
import assert from 'node:assert/strict'
import { createDiscourse } from '../src/discourse.mjs'
import { createModel } from '../src/llm/agent.mjs'
import { CHECK_SYSTEM } from '../src/llm/factcheck.mjs'
import { SYSTEM, buildUserMessage, checkForm } from '../src/llm/prompt.mjs'
import { pickPictures } from '../src/pictures.mjs'
import { hasImage, picturesIn } from '../src/text.mjs'
import { MINUTE, form, harness, post } from './helpers.mjs'

const BASE = 'https://forum.example'
const UP = `${BASE}/uploads/db1`
const PNG = Buffer.concat([Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]), Buffer.alloc(40)])
const JPEG = Buffer.concat([Buffer.from([0xff, 0xd8, 0xff, 0xe0]), Buffer.alloc(40)])
const shot = (name, extra = '') => `<div class="lightbox-wrapper"><a class="lightbox" href="${UP}/original/${name}.png"><img src="${UP}/optimized/${name}_690.png" srcset="${UP}/optimized/${name}_690.png, ${UP}/optimized/${name}_1035.png 1.5x, ${UP}/optimized/${name}_1380.png 2x"${extra}></a></div>`

test('a picture is found once, at the largest size the forum made of it', () => {
  assert.deepEqual(picturesIn(`<p>See:</p>${shot('one')}<p><img src="/uploads/db1/original/small.png" alt="x"></p>`), [`${UP}/optimized/one_1380.png`, '/uploads/db1/original/small.png'])
})

test('emoji, faces, link previews and pictures somebody else posted are not the writer\'s', () => {
  const cooked = `<img src="/e.png" class="emoji"><aside class="quote"><div><img class="avatar" src="/a.png"> Sam:</div><blockquote>${shot('theirs')}</blockquote></aside>`
    + `<aside class="onebox"><img src="https://elsewhere.example/p.png" class="thumbnail"></aside><blockquote>${shot('pasted')}</blockquote><p>Thanks</p>`
  assert.deepEqual(picturesIn(cooked), [])
  assert.equal(hasImage(cooked), false)
})

test('the newest pictures are kept when there are too many, and the post being looked at comes first', () => {
  const posts = [1, 2, 3, 4].map((n) => ({ postNumber: n, pictures: [`${n}a`, `${n}b`] }))
  assert.deepEqual(pickPictures(posts, 1, 5).map((p) => p.url), ['1a', '1b', '3a', '4a', '4b'])
  assert.deepEqual(pickPictures([], 1), [])
})

const reply = (body, { status = 200, type = 'image/png' } = {}) => new Response(body, { status, headers: { 'content-type': type } })
const forum = (answer, asked = []) => createDiscourse(
  { discourseBase: BASE, discourseKey: 'k', discourseKeyHeader: 'Api-Key', discourseUser: '' },
  { fetchFn: async (url, init) => { asked.push({ url: String(url), init }); return answer }, sleep: async () => {} }
)

test('a picture comes from the forum\'s own uploads, named by what its bytes are', async () => {
  const asked = []
  assert.deepEqual(await forum(reply(PNG, { type: 'text/html' }), asked).picture('/uploads/db1/a.png'), { mediaType: 'image/png', data: PNG.toString('base64') })
  assert.equal(asked[0].url, `${UP}/a.png`)
  assert.equal(asked[0].init.redirect, 'error')
  assert.equal((await forum(reply(JPEG)).picture(`${UP}/b.jpeg`)).mediaType, 'image/jpeg')
})

test('nothing is asked of any other address, however it is written', async () => {
  for (const url of ['https://elsewhere.example/uploads/a.png', 'http://forum.example/uploads/a.png', '//elsewhere.example/uploads/a.png', '/uploads/../admin/backups.json', '/session/csrf', 'data:image/png;base64,AAAA', 'file:///etc/passwd', '']) {
    const asked = []
    assert.equal(await forum(reply(PNG), asked).picture(url), null, url)
    assert.equal(asked.length, 0, url)
  }
})

test('a picture that is missing, too big or not a picture is left out and does not stop the lap', async () => {
  assert.equal(await forum(reply('gone', { status: 404 })).picture(`${UP}/a.png`), null)
  assert.equal(await forum(reply('<svg onload="x()"/>', { type: 'image/svg+xml' })).picture(`${UP}/a.svg`), null)
  assert.equal(await forum(reply(Buffer.concat([PNG, Buffer.alloc(4 * 1024 * 1024)]))).picture(`${UP}/a.png`), null)
  const broken = createDiscourse({ discourseBase: BASE }, { fetchFn: async () => { throw new Error('reset') } })
  assert.equal(await broken.picture(`${UP}/a.png`), null)
})

const stub = () => {
  const seen = {}
  const chain = { describe: () => chain, optional: () => chain }
  const query = (args) => {
    seen.args = args
    return (async function* () {
      yield { type: 'result', subtype: 'success', num_turns: 1, structured_output: { ok: true } }
    })()
  }
  const m = createModel({ model: 'm', effort: 'low', maxTurns: 4 }, { queryImpl: query, createMcpServer: (o) => o, toolFn: (...a) => a, z: { string: () => chain, number: () => chain } })
  return { m, seen }
}

test('the model is sent the words and then each picture under its label', async () => {
  const { m, seen } = stub()
  await m.draft({ system: 's', user: 'WORDS', schema: {}, codeDir: '/tmp', pictures: [{ label: 'Picture 1, from post 6:', mediaType: 'image/png', data: 'QUJD' }] })
  const sent = []
  for await (const x of seen.args.prompt) sent.push(x)
  assert.equal(sent.length, 1)
  assert.equal(sent[0].type, 'user')
  assert.deepEqual(sent[0].message, { role: 'user', content: [
    { type: 'text', text: 'WORDS' },
    { type: 'text', text: 'Picture 1, from post 6:' },
    { type: 'image', source: { type: 'base64', media_type: 'image/png', data: 'QUJD' } },
  ] })
  await m.draft({ system: 's', user: 'WORDS', schema: {}, codeDir: '/tmp', pictures: [] })
  assert.equal(seen.args.prompt, 'WORDS')
})

test('each post says how many pictures it has and how many of them are shown', () => {
  const entry = (n, over) => ({ postNumber: n, author: 'Robin_Example', role: 'writer', createdAt: '2026-12-09T10:00:00Z', hasImage: true, text: 'x', ...over })
  const m = buildUserMessage({
    post: { postNumber: 3, author: 'Robin_Example', topicTitle: 'T', text: 'See', hasImage: true }, category: 'Tech', now: '2026-12-09T12:00:00Z',
    thread: [entry(1), entry(2), entry(3), entry(4, { hasImage: false }), entry(5), entry(6)], picturesShown: { 1: 1, 3: 2, 5: 1 }, picturesIn: { 1: 1, 2: 1, 3: 2, 5: 3, 6: 2 },
  })
  assert.match(m, /<<post 1 by writer Robin_Example, 2 hours ago, with a picture, shown below /)
  assert.match(m, /<<post 2 by writer Robin_Example, 2 hours ago, with a picture, not shown to you /)
  assert.match(m, /<<post 5 by writer Robin_Example, 2 hours ago, with 3 pictures, 1 of them shown below /)
  assert.match(m, /<<post 6 by writer Robin_Example, 2 hours ago, with 2 pictures, not shown to you /)
  assert.match(m, /<<post 4 by writer Robin_Example, 2 hours ago [0-9a-f]{12}>>/)
  assert.match(m, /The post to consider, written by Robin_Example: It has 2 pictures, shown below\./)
})

test('neither set of instructions says that pictures cannot be seen, and both say to read them', () => {
  for (const s of [SYSTEM, CHECK_SYSTEM]) {
    assert.doesNotMatch(s, /cannot see pictures|picture[^.]{0,30}which you cannot see/i)
    assert.match(s, /pictures?[^.]{0,80}(?:read|shown)/i)
  }
})

const withPicture = (n, over = {}) => post(n, { hasImage: true, pictures: [`${UP}/p${n}.png`], ...over })

async function lap(posts, { script, picture } = {}) {
  const h = harness({ posts, script: script ?? [form()] })
  h.asked = []
  h.forum.picture = async (url) => {
    h.asked.push(url)
    return picture ? picture(url) : { mediaType: 'image/png', data: 'QUJD' }
  }
  h.start()
  h.at(60)
  await h.pipeline.lap()
  return h
}

test('the pictures of the thread go to the run that writes and the run that checks', async () => {
  const h = await lap([withPicture(1, { author: 'Sam_Sample' }), withPicture(2)])
  assert.deepEqual(h.asked, [`${UP}/p1.png`, `${UP}/p2.png`])
  const calls = [...h.model.calls, ...h.model.checks]
  assert.equal(calls.length, 2, 'a draft and a check')
  for (const c of calls) {
    assert.deepEqual(c.pictures.map((p) => p.label), ['Picture 1, from post 1:', 'Picture 2, from post 2:'])
    assert.match(c.user, /with a picture, shown below/)
  }
})

test('a picture that cannot be fetched is said to be missing and the thread is still looked at', async () => {
  const h = await lap([withPicture(1)], { picture: () => null })
  assert.deepEqual(h.model.calls[0].pictures, [])
  assert.match(h.model.calls[0].user, /with a picture, not shown to you/)
  assert.ok(h.logged.some((l) => l.event === 'picture-not-shown' && l.postNumber === 1))
})

test('a thread whose run failed is tried again without its pictures, in case one of them was why', async () => {
  const { ModelFailed } = await import('../src/llm/agent.mjs')
  const h = await lap([withPicture(1)], { script: [new ModelFailed('could not process image'), form()] })
  assert.equal(h.model.calls[0].pictures.length, 1)
  h.advance(10 * MINUTE)
  await h.pipeline.lap()
  assert.deepEqual(h.model.calls[1].pictures, [])
  assert.ok(h.logged.some((l) => l.event === 'pictures-left-out' && l.pictures === 1))
})

test('a post that is only a picture is looked at, and its card says that it is one', async () => {
  const h = await lap([post(1, { author: 'Sam_Sample', text: 'Which post was it? A screenshot would help us to find it for you.' }), withPicture(2, { text: '' })])
  assert.equal(h.disposition(1002), 'suggested')
  assert.equal(h.sink.deposits.at(-1).excerpt, '(a picture)')
})

test('a picture sent without its length is not read past the limit', async () => {
  let sent = 0
  const endless = new ReadableStream({
    pull(c) {
      sent += 65536
      c.enqueue(new Uint8Array(65536).fill(1))
    },
  })
  assert.equal(await forum(new Response(endless)).picture(`${UP}/a.png`), null)
  assert.ok(sent < 5 * 1024 * 1024, `${sent} bytes were read`)
  // One that says it is too big is not read at all.
  assert.equal(await forum(new Response(PNG, { headers: { 'content-length': '9000000' } })).picture(`${UP}/a.png`), null)
})

test('a contact detail read from a picture does not reach a stored card', () => {
  const f = checkForm(form({ fault: 'Post 6 shows sam@example.com and 07700 900123.', fault_post: 6, notes: 'Picture 1 has sam@example.com on it, member 45150047.' }))
  assert.equal(f.fault, 'Post 6 shows (email address) and (phone number).')
  assert.equal(f.notes, 'Picture 1 has (email address) on it, member 45150047.')
})
