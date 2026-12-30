'use strict'

const { test } = require('node:test')
const assert = require('node:assert')
const { hideLoginKeys, hideLoginKeysDeep } = require('./redact')

test('the key in a login link is hidden, and the rest of the link kept', () => {
  assert.strictEqual(
    hideLoginKeys('Try https://www.ilovefreegle.org/settings?u=123&k=abcDEF123 to log in'),
    'Try https://www.ilovefreegle.org/settings?u=123&k=REDACTED to log in'
  )
  assert.strictEqual(
    hideLoginKeys('https://www.ilovefreegle.org/unsubscribe/7?u=7&k=s3cr3t&confirm=1'),
    'https://www.ilovefreegle.org/unsubscribe/7?u=7&k=REDACTED&confirm=1'
  )
  assert.strictEqual(hideLoginKeys('/chats?k=abc&src=digest'), '/chats?k=REDACTED&src=digest')
})

test('a key is found however the link is written', () => {
  assert.strictEqual(hideLoginKeys('<a href="https://x.example/a?u=1&amp;k=abc">'), '<a href="https://x.example/a?u=1&amp;k=REDACTED">')
  assert.strictEqual(hideLoginKeys('"https://x.example/a?u=1\\u0026k=abc"'), '"https://x.example/a?u=1\\u0026k=REDACTED"')
  assert.strictEqual(
    hideLoginKeys('https://t.example/c?url=https%3A%2F%2Fx.example%2Fa%3Fu%3D1%26k%3Dabc%26src%3Dd'),
    'https://t.example/c?url=https%3A%2F%2Fx.example%2Fa%3Fu%3D1%26k%3DREDACTED%26src%3Dd'
  )
})

test('other secrets our links carry are hidden too', () => {
  assert.strictEqual(
    hideLoginKeys('https://x.example/one-click-unsubscribe/42/abcdef?x=1'),
    'https://x.example/one-click-unsubscribe/42/REDACTED?x=1'
  )
  assert.strictEqual(hideLoginKeys('/merge?id=3&uid=zz9'), '/merge?id=3&uid=REDACTED')
  assert.strictEqual(hideLoginKeys('/session_sso?sso=AAA&sig=BBB'), '/session_sso?sso=REDACTED&sig=REDACTED')
  assert.strictEqual(hideLoginKeys('/x?jwt=e.y.z&persistent=p'), '/x?jwt=REDACTED&persistent=REDACTED')
  assert.strictEqual(hideLoginKeys('/confirmmail?key=K1'), '/confirmmail?key=REDACTED')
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
    { id: 1, message: 'go to /a?k=REDACTED', n: 5, when: null, nested: { list: ['b?sig=REDACTED'] } },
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
  assert.deepStrictEqual(hideLoginKeysDeep([new Row(), Buffer.from('b?k=2')]), [{ v: 'a?k=REDACTED' }, 'b?k=REDACTED'])
})
