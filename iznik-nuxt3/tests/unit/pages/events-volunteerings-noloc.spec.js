import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { ref, computed, defineComponent, h, Suspense } from 'vue'

import EventsPage from '~/pages/communityevents/index.vue'
import VolunteeringsPage from '~/pages/volunteerings/index.vue'

const mockList = { forUser: [], fetchList: vi.fn() }
vi.mock('~/stores/communityevent', () => ({
  useCommunityEventStore: () => mockList,
}))
vi.mock('~/stores/volunteering', () => ({
  useVolunteeringStore: () => mockList,
}))
vi.mock('~/stores/auth', () => ({
  useAuthStore: () => ({ user: { id: 1 }, saveAndGet: vi.fn() }),
}))
vi.mock('~/composables/useBuildHead', () => ({ buildHead: () => ({}) }))
vi.mock('~/components/GlobalMessage', () => ({
  default: { template: '<div />' },
}))
vi.mock('~/components/NoticeMessage', () => ({
  default: { template: '<div class="notice"><slot /></div>' },
}))
vi.mock('~/components/PostCode', () => ({
  default: { template: '<div class="postcode-input" />' },
}))
vi.mock('~/components/CommunityEvent.vue', () => ({
  default: { template: '<div />' },
}))
vi.mock('~/components/VolunteerOpportunity.vue', () => ({
  default: { template: '<div />' },
}))
vi.mock('~/components/ScrollGrid', () => ({
  default: {
    props: ['items'],
    template:
      '<div><slot name="header" /><slot v-if="!items.length" name="empty" /></div>',
  },
}))

const mockMe = ref(null)
vi.mock('~/composables/useMe', () => ({
  useMe: () => ({ me: mockMe, myid: computed(() => mockMe.value?.id) }),
}))

globalThis.useHead = vi.fn()
globalThis.useRuntimeConfig = () => ({ public: {} })
globalThis.useRoute = () => ({ params: {}, query: {} })

function mountPage(Page) {
  const Wrapper = defineComponent({
    setup() {
      return () => h(Suspense, null, { default: () => h(Page) })
    },
  })
  return mount(Wrapper, {
    global: {
      stubs: {
        'client-only': { template: '<div><slot /></div>' },
        'b-row': { template: '<div><slot /></div>' },
        'b-col': { template: '<div><slot /></div>' },
        'b-button': { template: '<button><slot /></button>' },
        'v-icon': true,
      },
    },
  })
}

describe.each([
  ['events', EventsPage, 'Add the first event'],
  ['volunteering', VolunteeringsPage, 'Add the first opportunity'],
])('%s page with no location', (_name, Page, addFirst) => {
  beforeEach(() => {
    mockList.forUser = []
    mockList.fetchList = vi.fn()
  })

  it('asks for a postcode instead of inviting the first one', async () => {
    mockMe.value = { id: 1, settings: {} }
    const wrapper = mountPage(Page)
    await flushPromises()
    expect(wrapper.text()).toContain("What's your postcode?")
    expect(wrapper.find('.postcode-input').exists()).toBe(true)
    expect(wrapper.text()).not.toContain(addFirst)
  })

  it('does not ask for a postcode when the member has a location', async () => {
    mockMe.value = { id: 1, lat: 52, lng: -1, settings: {} }
    const wrapper = mountPage(Page)
    await flushPromises()
    expect(wrapper.text()).not.toContain("What's your postcode?")
    expect(wrapper.text()).toContain(addFirst)
  })
})
