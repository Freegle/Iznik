'use strict'

const { test } = require('node:test')
const assert = require('node:assert')
const { hideLoginKeys, hideLoginKeysDeep } = require('./redact')

test('the key in a login link is hidden, and the rest of the link kept', () => {
  assert.strictEqual(
    hideLoginKeys('Try https://www.ilovefreegle.org/settings?u=123&k=abcDEF123 to log in'),
    'Try https://www.ilovefreegle.org/settings?u=123&k=[redacted] to log in'
  )
  assert.strictEqual(
    hideLoginKeys('https://www.ilovefreegle.org/unsubscribe/7?u=7&k=s3cr3t&confirm=1'),
    'https://www.ilovefreegle.org/unsubscribe/7?u=7&k=[redacted]&confirm=1'
  )
  assert.strictEqual(hideLoginKeys('/chats?k=abc&src=digest'), '/chats?k=[redacted]&src=digest')
})

test('a key is found however the link is written', () => {
  assert.strictEqual(hideLoginKeys('<a href="https://x.example/a?u=1&amp;k=abc">'), '<a href="https://x.example/a?u=1&amp;k=[redacted]">')
  assert.strictEqual(hideLoginKeys('"https://x.example/a?u=1\\u0026k=abc"'), '"https://x.example/a?u=1\\u0026k=[redacted]"')
  assert.strictEqual(
    hideLoginKeys('https://t.example/c?url=https%3A%2F%2Fx.example%2Fa%3Fu%3D1%26k%3Dabc%26src%3Dd'),
    'https://t.example/c?url=https%3A%2F%2Fx.example%2Fa%3Fu%3D1%26k%3D[redacted]%26src%3Dd'
  )
})

test('other secrets our links carry are hidden too', () => {
  assert.strictEqual(
    hideLoginKeys('https://x.example/one-click-unsubscribe/42/abcdef?x=1'),
    'https://x.example/one-click-unsubscribe/42/[redacted]?x=1'
  )
  assert.strictEqual(hideLoginKeys('/merge?id=3&uid=zz9'), '/merge?id=3&uid=[redacted]')
  assert.strictEqual(hideLoginKeys('/session_sso?sso=AAA&sig=BBB'), '/session_sso?sso=[redacted]&sig=[redacted]')
  assert.strictEqual(hideLoginKeys('/x?jwt=e.y.z&persistent=p'), '/x?jwt=[redacted]&persistent=[redacted]')
  assert.strictEqual(hideLoginKeys('/confirmmail?key=K1'), '/confirmmail?key=[redacted]')
})

test('the same links as the API hides in its logs', () => {
  const key = '0123456789abcdef0123456789abcdef'
  const names = 'k jwt token persistent sso sig uid partner key edittoken proof secret password newpassword rt validatekey confirmkey'.split(' ')
  for (const name of names) {
    assert.strictEqual(hideLoginKeys(`https://x.example/p?id=7&${name}=${key}&src=x`), `https://x.example/p?id=7&${name}=[redacted]&src=x`)
  }
  for (const path of ['settings/confirmmail', 'clearance/update', 'bulkoffer/update', 'one-click-unsubscribe/42']) {
    assert.strictEqual(hideLoginKeys(`see https://x.example/${path}/${key}?src=x`), `see https://x.example/${path}/[redacted]?src=x`)
  }
  assert.strictEqual(
    hideLoginKeys(`List-Unsubscribe: <mailto:unsubscribe-42-${key}-digest@users.example.com>`),
    'List-Unsubscribe: <mailto:unsubscribe-42-[redacted]-digest@users.example.com>'
  )
})

test('a secret is hidden however the address is written', () => {
  const key = '0123456789abcdef0123456789abcdef'
  for (const sep of [
    '?', '&', '&amp;', '\\u0026', '%3F', '%3f', '%26', '%253F', '%253f', '%2526',
  ]) {
    for (const eq of ['=', '%3D', '%3d', '%253D']) {
      for (const name of ['k', 'uid', 'rt', 'jwt', 'newpassword']) {
        const text = `https://x.example/x${sep}${name}${eq}${key}`
        assert.ok(!hideLoginKeys(text).includes(key), text)
      }
    }
  }
})

test('a binary value that is not text is left as it is', () => {
  const bytes = Buffer.from([0, 1, 255, 254, 128])
  assert.strictEqual(hideLoginKeysDeep({ v: bytes }).v, bytes)
})

test('ordinary text and look-alike names are left alone', () => {
  const same = [
    'Hello, I would like the sofa please',
    '/browse?rank=3&walk=1&link=yes',
    'https://www.ilovefreegle.org/message/12345?src=digest&utm_source=x',
    'key: value and k = 3',
    '/settings?u=123',
  ]
  for (const s of same) assert.strictEqual(hideLoginKeys(s), s)
})

test('rows and nested values pass through it, other types unchanged', () => {
  const rows = [{ id: 1, message: 'go to /a?k=abc', n: 5, when: null, nested: { list: ['b?sig=1'] } }]
  assert.deepStrictEqual(hideLoginKeysDeep(rows), [
    { id: 1, message: 'go to /a?k=[redacted]', n: 5, when: null, nested: { list: ['b?sig=[redacted]'] } },
  ])
  const d = new Date(0)
  assert.strictEqual(hideLoginKeysDeep(d), d)
})

test('binary values are read as text, and row objects of any class are walked', () => {
  class Row {
    constructor() {
      this.v = 'a?k=1'
    }
  }
  assert.deepStrictEqual(hideLoginKeysDeep([new Row(), Buffer.from('b?k=2')]), [{ v: 'a?k=[redacted]' }, 'b?k=[redacted]'])
})
