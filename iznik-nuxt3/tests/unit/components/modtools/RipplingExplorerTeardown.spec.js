import { describe, it, expect, vi } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import RipplingExplorer from '~/modtools/components/RipplingExplorer.vue'

vi.mock('#imports', () => vi.importActual('vue'))

const { mockSetup } = vi.hoisted(() => ({ mockSetup: vi.fn() }))
vi.mock('~/composables/rippling/setupRipplingExplorer.js', () => ({
  setupRipplingExplorer: mockSetup,
}))

describe('RipplingExplorer teardown', () => {
  const open = () =>
    mount(RipplingExplorer, { global: { stubs: { RipplingLegend: true } } })

  it('takes the map down when it is closed', async () => {
    const cleanup = vi.fn()
    mockSetup.mockResolvedValue(cleanup)
    const wrapper = open()
    await flushPromises()
    expect(cleanup).not.toHaveBeenCalled()
    wrapper.unmount()
    expect(cleanup).toHaveBeenCalledTimes(1)
  })

  it('takes the map down when it is closed before the map has loaded', async () => {
    const cleanup = vi.fn()
    let loaded
    mockSetup.mockReturnValue(new Promise((resolve) => (loaded = resolve)))
    const wrapper = open()
    wrapper.unmount()
    loaded(cleanup)
    await flushPromises()
    expect(cleanup).toHaveBeenCalledTimes(1)
  })
})
