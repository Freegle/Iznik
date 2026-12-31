import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'

const URL_WITH_KEY = '/message/12?u=42&k=made-up-key&src=digest'

beforeEach(() => {
  vi.stubGlobal('defineEventHandler', (fn) => fn)
  vi.stubGlobal('defineNitroPlugin', (fn) => fn)
  vi.resetModules()
})

afterEach(() => {
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
})

describe('what the website server logs', () => {
  it('names the page that was asked for, without the login key', async () => {
    const log = vi.spyOn(console, 'log').mockImplementation(() => {})
    const { default: handler } = await import('~/server/middleware/log.js')
    handler({ node: { req: { method: 'GET', url: URL_WITH_KEY } } })
    const said = log.mock.calls.flat().join(' ')
    expect(said).toContain('GET request: /message/12?u=42')
    expect(said).toContain('src=digest')
    expect(said).not.toContain('made-up-key')
  })

  it('names the page that failed, without the login key', async () => {
    const error = vi.spyOn(console, 'error').mockImplementation(() => {})
    const { default: plugin } =
      await import('~/server/plugins/log-ssr-errors.js')
    let onError
    plugin({ hooks: { hook: (name, fn) => (onError = fn) } })
    onError(new Error('no such post'), {
      event: { node: { req: { method: 'GET', url: URL_WITH_KEY } } },
    })
    const said = error.mock.calls.flat().join(' ')
    expect(said).toContain('SSR error on GET /message/12?u=42')
    expect(said).toContain('no such post')
    expect(said).not.toContain('made-up-key')
  })
})
