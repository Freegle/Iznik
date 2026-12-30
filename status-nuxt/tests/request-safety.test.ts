// Run with: node --test status-nuxt/tests/request-safety.test.ts
import test from 'node:test'
import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import { refusal } from '../server/utils/requestOrigin.ts'
import { argsScript, textParam } from '../server/utils/testArgs.ts'

test('requests from the status page, curl and other containers are allowed', () => {
  for (const headers of [
    { host: 'localhost:8081' },
    { host: 'status.localhost:8081', origin: 'http://status.localhost:8081', 'sec-fetch-site': 'same-origin' },
    { host: '127.0.0.1:12070', 'sec-fetch-site': 'none' },
    { host: '[::1]:8081' },
    { host: '192.168.1.20:8081', origin: 'http://192.168.1.20:8081' },
    { host: 'freegle-status:3000' },
    {},
  ]) {
    assert.equal(refusal(headers), null, JSON.stringify(headers))
  }
})

test('requests another website makes are refused', () => {
  for (const headers of [
    { host: 'localhost:8081', 'sec-fetch-site': 'cross-site' },
    { host: 'localhost:8081', 'sec-fetch-site': 'same-site' },
    { host: 'localhost:8081', origin: 'http://evil.example' },
    { host: 'localhost:8081', origin: 'http://localhost:3002' },
    { host: 'localhost:8081', origin: 'null' },
  ]) {
    assert.ok(refusal(headers), JSON.stringify(headers))
  }
})

test('a website whose name resolves to this machine is refused', () => {
  for (const host of ['evil.example:8081', 'localhost.evil.example', '127.0.0.1.nip.io:8081']) {
    assert.ok(refusal({ host, origin: `http://${host}`, 'sec-fetch-site': 'same-origin' }), host)
  }
})

test('a filter must be text and may not look like an option', () => {
  assert.equal(textParam(undefined, 'filter'), '')
  assert.equal(textParam('components/Outcome', 'filter'), 'components/Outcome')
  assert.equal(textParam('ClassA|it does (x)', 'filter'), 'ClassA|it does (x)')
  for (const bad of [['a'], { a: 1 }, '--config=/tmp/x', 'a\nb', 'x'.repeat(501)]) {
    assert.throws(() => textParam(bad, 'filter'), /filter/)
  }
})

test('nothing in an argument is run by the shell', () => {
  const nasty = [`x'; echo RAN; '`, `"; echo RAN; "`, '$(echo RAN)', '`echo RAN`', 'a b  c', '*']
  const out = execFileSync('sh', argsScript(`printf '[%s]\\n'`, nasty), { encoding: 'utf8' })
  assert.equal(out, nasty.map((a) => `[${a}]\n`).join(''))
})
