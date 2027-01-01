import { beforeEach, describe, expect, it, vi } from 'vitest'
import { fetchOptional } from '~/composables/optionalCode'

const { reloadNuxtApp, misc } = vi.hoisted(() => ({
  reloadNuxtApp: vi.fn(),
  misc: { unloading: false },
}))
vi.mock('#app', () => ({
  defineNuxtPlugin: (plugin) => plugin,
  reloadNuxtApp,
}))
vi.mock('~/stores/misc', () => ({ useMiscStore: () => misc }))

const aMoment = () => new Promise((resolve) => setTimeout(resolve))

describe('a piece of the site that cannot be fetched', () => {
  let missing
  beforeEach(async () => {
    vi.spyOn(console, 'log').mockImplementation(() => {})
    reloadNuxtApp.mockClear()
    misc.unloading = false
    const { default: plugin } = await import('~/plugins/chunks.client')
    plugin.setup({ hook: (_, handler) => (missing = handler) })
  })

  it('reloads the page, in case there has been a new release', () => {
    missing({ error: new TypeError('no such file') })
    // At once: until it says that it is leaving, the errors that follow go to Sentry.
    expect(misc.unloading).toBe(true)
    expect(reloadNuxtApp).toHaveBeenCalledTimes(1)
  })

  it('reloads only once', () => {
    missing({ error: new TypeError('no such file') })
    missing({ error: new TypeError('nor this') })
    expect(reloadNuxtApp).toHaveBeenCalledTimes(1)
  })

  // The site hears of it just before whoever asked for the piece.
  const fails = (error) => () => {
    missing({ error })
    return Promise.reject(error)
  }

  it('leaves the page alone when the piece was optional', async () => {
    const error = new TypeError('no such file')
    await expect(fetchOptional(fails(error))).rejects.toBe(error)
    await aMoment()
    expect(reloadNuxtApp).not.toHaveBeenCalled()
    expect(misc.unloading).toBe(false)
  })

  it('reloads for any other piece that is missing meanwhile', async () => {
    let arrives
    const optional = fetchOptional(() => new Promise((r) => (arrives = r)))
    missing({ error: new TypeError('no such file') })
    await aMoment()
    expect(reloadNuxtApp).toHaveBeenCalledTimes(1)
    arrives('the code')
    expect(await optional).toBe('the code')
  })

  it('reloads at once again after an optional piece has failed', async () => {
    await fetchOptional(fails(new TypeError('no such file'))).catch(() => {})
    await aMoment()
    missing({ error: new TypeError('nor this') })
    expect(reloadNuxtApp).toHaveBeenCalledTimes(1)
  })
})
