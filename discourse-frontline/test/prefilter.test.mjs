import { test } from 'node:test'
import assert from 'node:assert/strict'
import { prefilter } from '../src/prefilter.mjs'
import { loadConfig } from '../src/config.mjs'

const cfg = loadConfig({ FRONTLINE_BOT_USERNAME: 'helper', FRONTLINE_SKIP_CATEGORIES: '9' })
const allowed = new Set([5, 9])
const post = (text, over = {}) => ({ author: 'mod_a', text, postType: 1, categoryId: 5, archetype: 'regular', hasImage: false, ...over })
const run = (text, over = {}, ctx = {}) => prefilter(post(text, over), cfg, { allowed, helperInTopic: false, ...ctx })

test('a private message or a category nobody may read is not stored at all', () => {
  assert.deepEqual(run('Something private about a member.', { categoryId: null }), { store: false, why: 'private-message' })
  assert.deepEqual(run('Something private about a member.', { archetype: 'private_message' }), { store: false, why: 'private-message' })
  assert.deepEqual(run('Staff talk.', { categoryId: 4 }), { store: false, why: 'category-not-allowed' })
  assert.deepEqual(run('Skipped by name.', { categoryId: 9 }), { store: false, why: 'category-never-read' })
})

test('the helper\'s own posts, system posts and small actions are context', () => {
  assert.deepEqual(run('Thanks for asking.', { author: 'Helper' }), { store: true, look: false, why: 'own' })
  assert.equal(run('Welcome!', { author: 'discobot' }).why, 'system')
  assert.equal(run('   ').why, 'empty')
})

test('nobody is skipped for who they are', () => {
  const staffy = { author: 'dev_sam', forumStaff: true, userId: 1 }
  assert.deepEqual(run('When I approve a pending message the spinner never stops and I reload the page.', staffy), { store: true, look: true })
})

test('a bare thank-you is context when the helper has not spoken', () => {
  for (const t of ['Thanks!', 'Brilliant, thank you so much', 'OK great', 'Perfect, cheers']) assert.equal(run(t).why, 'thanks', t)
  assert.equal(run('All working now').why, 'resolved')
  assert.equal(run('Hmm right').why, 'too-short')
})

test('the same short reply is looked at once the helper has asked something in the topic', () => {
  for (const t of ['Thanks!', 'All working now', 'Yes', 'Android']) assert.deepEqual(run(t, {}, { helperInTopic: true }), { store: true, look: true }, t)
})

test('a thank-you with a complaint or a question in it is looked at', () => {
  for (const t of ['Thanks, but it is still wrong', 'Thanks. How do I turn it off?', 'Great, however the count has not changed']) {
    assert.deepEqual(run(t), { store: true, look: true }, t)
  }
})

test('three words or fewer that name a problem are looked at', () => {
  assert.deepEqual(run('app keeps crashing'), { store: true, look: true })
})

test('a picture with no words is context and is not looked at', () => {
  assert.deepEqual(run('', { hasImage: true }), { store: true, look: false, why: 'empty' })
  assert.deepEqual(run('Here is the screenshot of the error.', { hasImage: true }), { store: true, look: true })
})

test('a real question goes through', () => {
  assert.deepEqual(run('How do I put a member on moderation in ModTools?'), { store: true, look: true })
})
