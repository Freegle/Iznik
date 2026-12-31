import { describe, it, expect, vi, beforeEach } from 'vitest'
import { withoutLoginKey } from '~/composables/initialSearch'

describe('withoutLoginKey', () => {
  it.each([
    [
      '/message/12?u=42&k=made-up-key&src=digest',
      '/message/12?u=42&src=digest',
    ],
    ['/message/12?k=made-up-key', '/message/12'],
    [
      '/message/12?u=42&utm_source=a%20b&k=x',
      '/message/12?u=42&utm_source=a%20b',
    ],
    ['/message/12?kind=k&K=1&ak=2', '/message/12?kind=k&K=1&ak=2'],
    ['/message/12', '/message/12'],
    ['/', '/'],
    [undefined, undefined],
  ])('%s becomes %s', (path, expected) => {
    expect(withoutLoginKey(path)).toBe(expected)
  })
})

describe('the address in the page data', () => {
  beforeEach(() => {
    vi.resetModules()
    globalThis.defineNuxtPlugin = (setup) => setup
  })

  it('has no login key, so the router does not put it back in the address bar', async () => {
    const { default: plugin } = await import('~/plugins/payload-path.server')
    const nuxtApp = {
      payload: { path: '/message/12?u=42&k=made-up-key&src=digest' },
    }
    plugin(nuxtApp)
    expect(nuxtApp.payload.path).toBe('/message/12?u=42&src=digest')
  })
})
