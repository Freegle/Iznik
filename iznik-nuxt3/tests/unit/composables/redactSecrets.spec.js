import { describe, it, expect } from 'vitest'
import { redactSecrets, redactQuery } from '~/composables/redactSecrets'

const KEY = '0123456789abcdef0123456789abcdef'

describe('redactSecrets', () => {
  it('hides the login key and keeps the rest of the address', () => {
    expect(
      redactSecrets(
        `https://www.example.com/settings?u=42&k=${KEY}&src=digest&utm_source=mail#top`
      )
    ).toBe(
      'https://www.example.com/settings?u=42&k=[redacted]&src=digest&utm_source=mail#top'
    )
  })

  it('hides other link secrets', () => {
    for (const name of [
      'jwt',
      'token',
      'persistent',
      'sso',
      'sig',
      'uid',
      'partner',
      'key',
      'rt',
      'validatekey',
      'confirmkey',
      'api_key',
      'apikey',
    ]) {
      const out = redactSecrets(
        `https://example.com/x?id=7&${name}=${KEY}&src=x`
      )
      expect(out).not.toContain(KEY)
      expect(out).toContain('id=7')
      expect(out).toContain('src=x')
    }
  })

  it('hides keys in paths', () => {
    expect(
      redactSecrets(`https://example.com/settings/confirmmail/${KEY}`)
    ).not.toContain(KEY)
    expect(
      redactSecrets(`https://example.com/clearance/update/${KEY}?src=x`)
    ).toBe('https://example.com/clearance/update/[redacted]?src=x')
    expect(
      redactSecrets(`https://example.com/one-click-unsubscribe/42/${KEY}`)
    ).toBe('https://example.com/one-click-unsubscribe/42/[redacted]')
    expect(
      redactSecrets(`mailto:unsubscribe-42-${KEY}-digest@users.example.com`)
    ).toBe('mailto:unsubscribe-42-[redacted]-digest@users.example.com')
  })

  it('hides a key percent-encoded inside another address', () => {
    const inner = `https://www.example.com/settings?u=42&k=${KEY}&src=chat`
    const out = redactSecrets(
      'https://mail.example.com/?next=' + encodeURIComponent(inner)
    )
    expect(out).not.toContain(KEY)
    expect(out).toContain('src%3Dchat')
  })

  it('hides a secret however the address is written', () => {
    for (const sep of [
      '?',
      '&',
      '&amp;',
      '\\u0026',
      '%3F',
      '%3f',
      '%26',
      '%253F',
      '%253f',
      '%2526',
    ]) {
      for (const eq of ['=', '%3D', '%3d', '%253D']) {
        for (const name of ['k', 'uid', 'rt', 'jwt', 'newpassword']) {
          expect(
            redactSecrets(`https://example.com/x${sep}${name}${eq}${KEY}`)
          ).not.toContain(KEY)
        }
      }
    }
  })

  it('leaves look-alikes and empty values alone', () => {
    const plain = 'https://www.example.com/browse?rank=3&walk=1&link=abc&u=42'
    expect(redactSecrets(plain)).toBe(plain)
    expect(redactSecrets('')).toBe('')
    expect(redactSecrets(null)).toBe(null)
  })
})

describe('redactQuery', () => {
  it('hides secret values and keeps the others', () => {
    expect(redactQuery({ u: '42', k: KEY, src: 'digest', K: KEY })).toEqual({
      u: '42',
      k: '[redacted]',
      src: 'digest',
      K: '[redacted]',
    })
  })

  it('cleans values that hold an address', () => {
    expect(redactQuery({ next: `/settings?u=1&k=${KEY}` })).toEqual({
      next: '/settings?u=1&k=[redacted]',
    })
  })
})
