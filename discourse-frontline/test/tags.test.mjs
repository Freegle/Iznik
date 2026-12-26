// Who a reply tags. A tag is what tells somebody on the forum that they have been answered.
import { test } from 'node:test'
import assert from 'node:assert/strict'
import { tagWriter, tagsIn } from '../src/checks.mjs'
import { SYSTEM } from '../src/llm/prompt.mjs'
import { form, harness, post, testConfig } from './helpers.mjs'

async function reply(text, posts, over = {}) {
  const h = harness({ script: [form({ reply: text, ...over })], cfg: testConfig() })
  h.start(999)
  h.forum.add(...posts)
  h.at(posts.length + 20)
  await h.pipeline.lap()
  return h
}

const two = [
  post(1, { author: 'Derek_Sample', text: 'Old posts of mine are still showing on Browse.' }),
  post(2, { at: 2, author: 'Jax', userId: 78, text: 'I see that as well, on my own community.' }),
]

test('tags are read as the forum reads them', () => {
  assert.deepEqual(tagsIn('@Derek_Sample, and (@Jo.Smith). Then @jax-'), ['Derek_Sample', 'Jo.Smith', 'jax'])
  assert.deepEqual(tagsIn('Meet @ the pub, 5 @ 20p, @\u00c9milie'), [''])
  // The forum reads these as Bob_x, _x and perhaps Bob\u00e9.
  assert.deepEqual(tagsIn('@Bob\\_x @\\_x @Bob\u00e9'), ['', '', ''])
})

test('the writer is tagged once, whoever wrote the tag', () => {
  assert.equal(tagWriter('Which post was it?', 'Jax', ['Jax']), '@Jax Which post was it?')
  assert.equal(tagWriter('@jax, which post was it?', 'Jax', ['Jax']), '@jax, which post was it?')
  assert.equal(tagWriter('@Derek, see above. @Jax, which post was it?', 'Jax', ['Jax', 'Derek']), '@Derek, see above. @Jax, which post was it?')
  assert.equal(tagWriter('Which post was it?', 'Not_There', ['Jax']), 'Which post was it?')
  assert.equal(tagWriter('Which post was it?', '', ['Jax']), 'Which post was it?')
  assert.equal(tagWriter('@Derek\\_Sample, which \\_post\\_ was it?', 'Derek_Sample', ['Derek_Sample']), '@Derek_Sample, which \\_post\\_ was it?')
})

test('a reply may tag everybody it speaks to, and Freegle is told who has posted', async () => {
  const h = await reply('@Jax, which community is that? @Derek_Sample, which posts are they?', two)
  const [d] = h.sink.deposits
  assert.equal(d.suggestion, '@Jax, which community is that? @Derek_Sample, which posts are they?')
  assert.deepEqual(d.people, ['Jax', 'Derek_Sample'])
})

test('a reply with no tag is given one for the writer it answers, which may not be the last', async () => {
  const last = await reply('Which community is that?', two)
  assert.equal(last.sink.deposits[0].suggestion, '@Jax Which community is that?')
  const first = await reply('Which posts are they?', two, { answers: 1 })
  assert.equal(first.sink.deposits[0].suggestion, '@Derek_Sample Which posts are they?')
})

test('a reply that tags anybody else is not offered', async () => {
  for (const name of ['moderators', 'here', 'Somebody_Else', 'helper', 'system', 'discobot']) {
    const h = await reply(`@Jax, which community is that? @${name}, can you look?`, [
      ...two.slice(0, 1),
      post(3, { at: 1, author: 'system', userId: -1, text: 'This topic was moved.' }),
      post(4, { at: 1, author: 'helper', userId: 5, text: 'Which posts are they?' }),
      { ...two[1], postId: 1005, postNumber: 5 },
    ])
    assert.equal(h.sink.deposits.length, 0, name)
    assert.equal(h.disposition(1005), 'dropped:mention', name)
  }
})

test('the model is asked to tag the people it talks to', () => {
  assert.match(SYSTEM, /Tag the people you are talking to/)
  assert.doesNotMatch(SYSTEM, /No @names/)
  assert.doesNotMatch(SYSTEM, /greet by first name/)
})
