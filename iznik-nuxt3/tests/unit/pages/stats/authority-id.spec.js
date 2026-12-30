import { describe, it, expect, vi, beforeEach } from 'vitest'
import { shallowMount, flushPromises } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'

import AuthorityPage from '~/pages/stats/authority/[[id]].vue'

vi.mock('vue-google-charts', () => ({
  GChart: { template: '<div />' },
}))
vi.mock('~/components/StatsImpact.vue', () => ({
  default: { template: '<div />' },
}))
vi.mock('~/components/OurDatePicker.vue', () => ({
  default: { template: '<div />' },
}))
vi.mock('~/composables/useMap', () => ({
  loadLeaflet: vi.fn().mockResolvedValue(undefined),
  attribution: () => '',
  osmtile: () => '',
}))
vi.mock('~/composables/useBuildHead', () => ({
  buildHead: vi.fn(() => ({})),
}))

const mockAuthorityFetch = vi.fn().mockResolvedValue(undefined)

vi.mock('~/stores/authority', () => ({
  useAuthorityStore: () => ({
    fetch: mockAuthorityFetch,
    byId: () => ({ id: 1234, name: 'Testshire', groups: [] }),
  }),
}))
vi.mock('~/stores/stats', () => ({
  useStatsStore: () => ({
    fetch: vi.fn().mockResolvedValue(undefined),
    clear: vi.fn(),
  }),
}))

const routeState = vi.hoisted(() => {
  vi.resetModules()
  return { params: {} }
})

vi.mock('#imports', async () => {
  const actual = await vi.importActual('#imports')
  return {
    ...actual,
    useRoute: () => ({ params: routeState.params, query: {} }),
    useHead: vi.fn(),
    useRuntimeConfig: () => ({ public: { BUILD_DATE: '2026-01-01' } }),
  }
})

globalThis.definePageMeta = vi.fn()
globalThis.useHead = vi.fn()
globalThis.useRuntimeConfig = () => ({ public: { BUILD_DATE: '2026-01-01' } })

function mountPage() {
  return shallowMount(AuthorityPage, {
    global: {
      plugins: [createPinia()],
      stubs: Object.fromEntries(
        [
          'client-only',
          'b-card',
          'b-card-text',
          'b-col',
          'b-img',
          'b-row',
          'b-table',
          'b-table-simple',
          'b-tbody',
          'b-td',
          'b-th',
          'b-thead',
          'b-tr',
          'l-map',
          'l-tile-layer',
          'v-icon',
          'Spinner',
        ].map((tag) => [tag, { template: '<div><slot /></div>' }])
      ),
    },
  })
}

describe('pages/stats/authority/[[id]].vue', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    setActivePinia(createPinia())
  })

  it('fetches the authority by its number', async () => {
    routeState.params = { id: '1234' }
    mountPage()
    await flushPromises()

    expect(mockAuthorityFetch).toHaveBeenCalledWith(1234)
  })

  it.each([
    ['a path', '../../e/d/i/x?url=aGk='],
    ['a name', 'bristol'],
    ['nothing', undefined],
  ])('fetches nothing when the id is %s', async (_label, id) => {
    routeState.params = { id }
    const wrapper = mountPage()
    await flushPromises()

    expect(mockAuthorityFetch).not.toHaveBeenCalled()
    // As for an id that does not exist: the page stays on its loading message.
    expect(wrapper.text()).toContain('Crunching the numbers')
  })
})
