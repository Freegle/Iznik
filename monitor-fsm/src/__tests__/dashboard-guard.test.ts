import { describe, it, expect } from 'vitest'
import { mayWrite, JSON_HEADERS } from '../dashboard-guard.js'

const PORT = 8765

describe('dashboard write guard', () => {
  it('lets reads addressed to localhost through, whatever the Origin', () => {
    expect(mayWrite('GET', { host: 'localhost:8765', origin: 'https://other.example' }, PORT)).toBe(true)
    expect(mayWrite('HEAD', { host: '127.0.0.1:8765' }, PORT)).toBe(true)
  })

  it('refuses reads addressed to another host name', () => {
    expect(mayWrite('GET', { host: 'other.example:8765' }, PORT)).toBe(false)
    expect(mayWrite('HEAD', { host: 'other.example:8765' }, PORT)).toBe(false)
    expect(mayWrite('GET', {}, PORT)).toBe(false)
  })

  it('accepts writes from the dashboard page itself', () => {
    expect(mayWrite('POST', { host: 'localhost:8765', origin: 'http://localhost:8765' }, PORT)).toBe(true)
    expect(mayWrite('PUT', { host: '127.0.0.1:8765', origin: 'http://127.0.0.1:8765' }, PORT)).toBe(true)
  })

  it('accepts writes with no Origin, as curl sends', () => {
    expect(mayWrite('POST', { host: 'localhost:8765' }, PORT)).toBe(true)
  })

  it('refuses writes from another site', () => {
    expect(mayWrite('POST', { host: 'localhost:8765', origin: 'https://other.example' }, PORT)).toBe(false)
    expect(mayWrite('POST', { host: 'localhost:8765', origin: 'null' }, PORT)).toBe(false)
  })

  it('refuses writes addressed to another host name', () => {
    expect(mayWrite('POST', { host: 'other.example:8765', origin: 'http://other.example:8765' }, PORT)).toBe(false)
    expect(mayWrite('POST', {}, PORT)).toBe(false)
  })

  it('refuses OPTIONS from another site', () => {
    expect(mayWrite('OPTIONS', { host: 'localhost:8765', origin: 'https://other.example' }, PORT)).toBe(false)
  })

  it('sends no cross-origin headers', () => {
    expect(Object.keys(JSON_HEADERS).map(k => k.toLowerCase())).not.toContain('access-control-allow-origin')
  })
})
