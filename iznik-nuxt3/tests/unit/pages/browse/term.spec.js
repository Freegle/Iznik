import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { ref, computed } from 'vue'

import BrowsePage from '~/pages/browse/[[term]].vue'

vi.mock('~/components/VisibleWhen', () => ({
  default: { template: '<div><slot /></div>', props: ['at', 'not'] },
}))
vi.mock('~/components/SidebarLeft', () => ({
  default: { template: '<div />' },
}))
vi.mock('~/components/ExternalDa', () => ({
  default: { template: '<div />' },
}))
vi.mock('~/components/PostFilters', () => ({
  default: { template: '<div class="post-filters" />' },
}))
vi.mock('~/components/PostCode', () => ({
  default: { template: '<div class="postcode-input" />' },
}))
vi.mock('~/components/NoticeMessage', () => ({
  default: { template: '<div class="notice"><slot /></div>' },
}))

// Loaded lazily by the page. A stub by name does not stop the import, which would still be running
// when the test ends.
vi.mock('~/components/MicroVolunteering.vue', () => ({
  default: { template: '<div />' },
}))
vi.mock('~/components/PostMapAndList', () => ({
  default: { template: '<div />' },
}))
vi.mock('~/components/GlobalMessage', () => ({
  default: { template: '<div />' },
}))
vi.mock('~/components/AboutMeModal', () => ({
  default: { template: '<div />' },
}))
vi.mock('~/components/ExpectedRepliesWarning', () => ({
  default: { template: '<div />' },
}))

const mockNearby = { bounds: null, fetchMessages: vi.fn() }
vi.mock('~/stores/nearby', () => ({ useNearbyStore: () => mockNearby }))
vi.mock('~/stores/message', () => ({
  useMessageStore: () => ({ fetchCount: vi.fn() }),
}))
vi.mock('~/stores/location', () => ({
  useLocationStore: () => ({ resolve: vi.fn() }),
}))
vi.mock('~/stores/misc', () => ({
  useMiscStore: () => ({ get: vi.fn(() => Date.now()), set: vi.fn() }),
}))
vi.mock('~/stores/mobile', () => ({
  useMobileStore: () => ({ isApp: false }),
}))
vi.mock('~/stores/auth', () => ({
  useAuthStore: () => ({ fetchUser: vi.fn(), saveAndGet: vi.fn() }),
}))
vi.mock('~/composables/useMap', () => ({ loadLeaflet: vi.fn() }))
vi.mock('~/composables/useBuildHead', () => ({ buildHead: () => ({}) }))

const mockMe = ref(null)
vi.mock('~/composables/useMe', () => ({
  useMe: () => ({ me: mockMe, myid: computed(() => mockMe.value?.id) }),
}))

vi.mock('#imports', async () => {
  const actual = await vi.importActual('#imports')
  const vue = await vi.importActual('vue')
  return {
    ...actual,
    ref: vue.ref,
    computed: vue.computed,
    watch: vue.watch,
    onMounted: vue.onMounted,
    onUnmounted: vue.onUnmounted,
    useRoute: () => ({ params: {}, query: {} }),
  }
})

globalThis.definePageMeta = vi.fn()
globalThis.useHead = vi.fn()
globalThis.useRuntimeConfig = () => ({ public: {} })

function mountPage() {
  return mount(BrowsePage, {
    global: {
      plugins: [createPinia()],
      stubs: {
        'client-only': { template: '<div><slot /></div>' },
        'b-container': { template: '<div><slot /></div>' },
        'b-row': { template: '<div><slot /></div>' },
        'b-col': { template: '<div><slot /></div>' },
        'b-button': { template: '<button><slot /></button>' },
        MicroVolunteering: true,
        GlobalMessage: true,
        PostMapAndList: true,
        AboutMeModal: true,
        ExpectedRepliesWarning: true,
        AppUpdateAvailable: true,
      },
    },
  })
}

describe('browse page', () => {
  beforeEach(() => {
    setActivePinia(createPinia())
    mockNearby.bounds = null
    mockNearby.fetchMessages = vi.fn().mockResolvedValue([])
  })

  it('asks for a postcode when the member has no location and there are no map bounds', async () => {
    mockMe.value = { id: 1, settings: {} }
    const wrapper = mountPage()
    await flushPromises()
    expect(wrapper.text()).toContain("What's your postcode?")
    expect(wrapper.find('.postcode-input').exists()).toBe(true)
  })

  it('does not ask for a postcode when the member has a location', async () => {
    mockMe.value = { id: 1, lat: 52, lng: -1, settings: {} }
    const wrapper = mountPage()
    await flushPromises()
    expect(wrapper.text()).not.toContain("What's your postcode?")
  })
})
