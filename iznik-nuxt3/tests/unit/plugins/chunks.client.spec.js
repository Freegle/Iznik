import { beforeEach, describe, expect, it, vi } from 'vitest'
import { doWithout } from '~/composables/optionalCode'

const { reloadNuxtApp, misc } = vi.hoisted(() => ({
  reloadNuxtApp: vi.fn(),
  misc: { unloading: false },
}))
vi.mock('#app', () => ({
  defineNuxtPlugin: (plugin) => plugin,
  reloadNuxtApp,
}))
vi.mock('~/stores/misc', () => ({ useMiscStore: () => misc }))

describe('a piece of the site that cannot be fetched', () => {
  let missing
  beforeEach(async () => {
    vi.spyOn(console, 'log').mockImplementation(() => {})
    reloadNuxtApp.mockClear()
    misc.unloading = false
    const { default: plugin } = await import('~/plugins/chunks.client')
    plugin.setup({ hook: (_, handler) => (missing = handler) })
  })

  it('reloads the page, in case there has been a new release', async () => {
    await missing({ error: new TypeError('no such file') })
    expect(reloadNuxtApp).toHaveBeenCalledTimes(1)
    expect(misc.unloading).toBe(true)
  })

  it('reloads only once', async () => {
    await missing({ error: new TypeError('no such file') })
    await missing({ error: new TypeError('nor this') })
    expect(reloadNuxtApp).toHaveBeenCalledTimes(1)
  })

  it('leaves the page alone when whoever asked for it can do without', async () => {
    const error = new TypeError('no such file')
    const handled = missing({ error })
    // The one who asked hears of it just after the site does.
    await Promise.resolve()
    doWithout(error)
    await handled
    expect(reloadNuxtApp).not.toHaveBeenCalled()
    expect(misc.unloading).toBe(false)
  })
})
