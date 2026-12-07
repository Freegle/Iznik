import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import {
  ref,
  computed,
  defineComponent,
  Suspense,
  KeepAlive,
  h,
  nextTick,
} from 'vue'

import MyPostsPage from '~/pages/myposts.vue'

// Mock component imports to prevent deep Nuxt import chains
vi.mock('~/components/VisibleWhen', () => ({
  default: { template: '<div><slot /></div>', props: ['at'] },
}))
vi.mock('~/components/SidebarLeft', () => ({
  default: { template: '<div />' },
}))
vi.mock('~/components/SidebarRight', () => ({
  default: { template: '<div />' },
}))
vi.mock('~/components/ExpectedRepliesWarning', () => ({
  default: { template: '<div />', props: ['count', 'chats'] },
}))
vi.mock('~/components/MyPostsPostsList.vue', () => ({
  default: {
    template: '<div class="my-posts-list" />',
    props: ['posts', 'postIds', 'loading', 'defaultExpanded', 'show'],
    emits: ['load-more'],
  },
}))
vi.mock('~/components/MyPostsSearchesList.vue', () => ({
  default: { template: '<div />', props: ['searches'] },
}))
vi.mock('~/components/MyPostsDonationAsk.vue', () => ({
  default: { template: '<div class="donation-ask-stub" />' },
}))
vi.mock('~/components/NewUserInfo.vue', () => ({
  default: { template: '<div />' },
}))
vi.mock('~/components/WantedMatches.vue', () => ({
  default: {
    template: '<div class="wanted-matches-stub" />',
    props: ['query', 'lat', 'lng'],
  },
}))

// Mock stores
const mockMessageStore = {
  myPosts: [],
  byUserList: {},
  list: {},
  byId: vi.fn(() => null),
  fetchMyPosts: vi.fn().mockResolvedValue([]),
  fetchByUser: vi.fn().mockResolvedValue([]),
  fetch: vi.fn().mockResolvedValue({}),
}

vi.mock('~/stores/message', () => ({
  useMessageStore: () => mockMessageStore,
}))

const mockSearchStore = {
  list: [],
  fetchList: vi.fn().mockResolvedValue([]),
  fetch: vi.fn().mockResolvedValue([]),
}

vi.mock('~/stores/search', () => ({
  useSearchStore: () => mockSearchStore,
}))

vi.mock('~/stores/mobile', () => ({
  useMobileStore: () => ({ isMobile: false, isApp: false, isNative: false }),
}))

vi.mock('~/stores/tryst', () => ({
  useTrystStore: () => ({
    list: [],
    fetch: vi.fn(),
    getByUser: vi.fn(() => null),
  }),
}))

const mockMiscStore = vi.hoisted(() => ({ pageTitle: null }))
vi.mock('~/stores/misc', () => ({
  useMiscStore: () => {
    mockMiscStore.get ??= vi.fn()
    mockMiscStore.set ??= vi.fn()
    return mockMiscStore
  },
}))

// Mock useMe
const mockMe = ref({ id: 1, displayname: 'Test User', settings: {} })

vi.mock('~/composables/useMe', () => ({
  useMe: () => ({
    me: mockMe,
    myid: computed(() => mockMe.value?.id ?? null),
    myGroups: ref([]),
    askForDonations: computed(() => !mockMe.value?.settings?.nodonationasks),
  }),
}))

vi.mock('~/composables/useBuildHead', () => ({
  buildHead: () => ({}),
}))

vi.mock('~/composables/useFavoritePage', () => ({
  useFavoritePage: () => ({ isFavorite: ref(false), toggleFavorite: vi.fn() }),
}))

// Mock as sync to avoid async setup
vi.mock('~/composables/useDonationAskModal', () => ({
  useDonationAskModal: () => ({
    showDonationAskModal: ref(false),
    onDonationModalHidden: vi.fn(),
  }),
}))

vi.mock('~/composables/useClientLog', () => ({
  action: vi.fn(),
}))

vi.hoisted(() => {
  vi.resetModules()
})

vi.mock('#imports', async () => {
  const actual = await vi.importActual('#imports')
  return {
    ...actual,
    useRoute: () => ({
      params: {},
      query: {},
      path: '/',
      name: 'myposts',
      fullPath: '/',
      matched: [],
      redirectedFrom: undefined,
      meta: {},
    }),
  }
})

globalThis.__testUseRoute = () => ({
  params: {},
  query: {},
  path: '/',
  name: 'myposts',
  fullPath: '/',
  matched: [],
  redirectedFrom: undefined,
  meta: {},
})

// Nuxt macros
globalThis.definePageMeta = vi.fn()
globalThis.useHead = vi.fn()
globalThis.useRuntimeConfig = () => ({ public: { BUILD_DATE: '2026-01-01' } })
globalThis.defineAsyncComponent = (fn) => ({ template: '<div />' })

const pageStubs = {
  'client-only': { template: '<div><slot /></div>' },
  'b-container': { template: '<div><slot /></div>' },
  'b-row': { template: '<div><slot /></div>' },
  'b-col': { template: '<div><slot /></div>' },
  'b-tabs': { template: '<div><slot /></div>' },
  'b-tab': { template: '<div><slot /></div>' },
  'b-button': { template: '<button><slot /></button>' },
  'v-icon': { template: '<i />' },
  InfiniteLoading: {
    template: '<div class="infinite-loading" />',
    props: ['identifier', 'distance'],
    emits: ['infinite'],
  },
  GlobalMessage: { template: '<div />' },
  AppUpdateAvailable: { template: '<div />' },
}

describe('myposts.vue loadMore', () => {
  // Wrap in Suspense since myposts has async setup (top-level await)
  function mountComponent() {
    const Wrapper = defineComponent({
      setup() {
        return () => h(Suspense, null, { default: () => h(MyPostsPage) })
      },
    })

    return mount(Wrapper, {
      global: {
        plugins: [createPinia()],
        stubs: pageStubs,
      },
    })
  }

  beforeEach(() => {
    vi.clearAllMocks()
    setActivePinia(createPinia())
    mockMe.value = { id: 1, displayname: 'Test User', settings: {} }
    mockMessageStore.myPosts = []
    mockMessageStore.byUserList = {}
    mockMessageStore.list = {}
    mockMessageStore.byId = vi.fn(() => null)
    mockMessageStore.fetchByUser = vi.fn().mockResolvedValue([])
    mockMessageStore.fetch = vi.fn().mockResolvedValue({})
    mockSearchStore.fetch = vi.fn().mockResolvedValue([])
  })

  it('loadMore calls loaded (not complete) when auth not hydrated', async () => {
    mockMe.value = null
    const wrapper = mountComponent()
    await flushPromises()
    await nextTick()
    const page = wrapper.findComponent(MyPostsPage)
    const mockState = { loaded: vi.fn(), complete: vi.fn() }

    page.vm.loadMore(mockState)

    expect(mockState.loaded).toHaveBeenCalled()
    expect(mockState.complete).not.toHaveBeenCalled()
  })

  it('loadMore calls loaded (not complete) when posts array is empty', async () => {
    // byUserList empty → posts computed returns [] → don't call complete() yet
    mockMessageStore.byUserList = {}
    const wrapper = mountComponent()
    await flushPromises()
    await nextTick()
    const page = wrapper.findComponent(MyPostsPage)
    const mockState = { loaded: vi.fn(), complete: vi.fn() }

    page.vm.loadMore(mockState)

    expect(mockState.loaded).toHaveBeenCalled()
    expect(mockState.complete).not.toHaveBeenCalled()
  })

  it('loadMore increments shownCount when more posts available', async () => {
    // posts computed uses byUserList[myid.value] — myid is 1 in tests
    mockMessageStore.byUserList = {
      1: [
        { id: 1, type: 'Offer' },
        { id: 2, type: 'Offer' },
      ],
    }
    const wrapper = mountComponent()
    await flushPromises()
    await nextTick()
    const page = wrapper.findComponent(MyPostsPage)
    page.vm.shownCount = 1
    const mockState = { loaded: vi.fn(), complete: vi.fn() }

    page.vm.loadMore(mockState)

    expect(page.vm.shownCount).toBe(2)
    expect(mockState.loaded).toHaveBeenCalled()
  })

  it('loadMore calls complete when all posts shown', async () => {
    // One post in byUserList; shownCount starts at 1 → after increment it
    // exceeds list length → complete()
    mockMessageStore.byUserList = { 1: [{ id: 1, type: 'Offer' }] }
    const wrapper = mountComponent()
    await flushPromises()
    await nextTick()
    const page = wrapper.findComponent(MyPostsPage)
    page.vm.shownCount = 1
    const mockState = { loaded: vi.fn(), complete: vi.fn() }

    page.vm.loadMore(mockState)

    expect(mockState.complete).toHaveBeenCalled()
  })

  it('shows the wanted-offer matches after posting a WANTED', async () => {
    // Simulate landing here straight after posting a WANTED (freegleIt pushes
    // the type + posted ids into history state).
    window.history.replaceState({ type: 'Wanted', ids: [7] }, '')
    mockMessageStore.list = {
      7: { id: 7, subject: 'sofa', lat: 55.9533, lng: -3.1883 },
    }

    const wrapper = mountComponent()
    await flushPromises()
    await nextTick()

    expect(wrapper.find('.wanted-matches-stub').exists()).toBe(true)

    window.history.replaceState({}, '')
  })

  it('does not show wanted-offer matches after posting an OFFER', async () => {
    window.history.replaceState({ type: 'Offer', ids: [8] }, '')
    mockMessageStore.list = {
      8: { id: 8, subject: 'table', lat: 55.9533, lng: -3.1883 },
    }

    const wrapper = mountComponent()
    await flushPromises()
    await nextTick()

    expect(wrapper.find('.wanted-matches-stub').exists()).toBe(false)

    window.history.replaceState({}, '')
  })

  // freegleIt now puts the posted ids in history state for BOTH types, where it
  // used to do so for Offers only. ids is shared with the Give flow's landing
  // experience, so pin that down here: the Offer-only donation ask must key off
  // the type and must not start firing for a Wanted just because ids arrived.
  it('shows the donation ask after posting an OFFER', async () => {
    window.history.replaceState({ type: 'Offer', ids: [8] }, '')
    mockMessageStore.list = {
      8: { id: 8, subject: 'table', lat: 55.9533, lng: -3.1883 },
    }

    const wrapper = mountComponent()
    await flushPromises()
    await nextTick()

    expect(wrapper.find('.donation-ask-stub').exists()).toBe(true)

    window.history.replaceState({}, '')
  })

  it('does not show the donation ask to someone who asked not to be asked', async () => {
    window.history.replaceState({ type: 'Offer', ids: [8] }, '')
    mockMessageStore.list = {
      8: { id: 8, subject: 'table', lat: 55.9533, lng: -3.1883 },
    }
    mockMe.value = { ...mockMe.value, settings: { nodonationasks: true } }

    const wrapper = mountComponent()
    await flushPromises()
    await nextTick()

    expect(wrapper.find('.donation-ask-stub').exists()).toBe(false)

    mockMe.value = { ...mockMe.value, settings: {} }
    window.history.replaceState({}, '')
  })

  it('does not show the donation ask after posting a WANTED', async () => {
    window.history.replaceState({ type: 'Wanted', ids: [7] }, '')
    mockMessageStore.list = {
      7: { id: 7, subject: 'sofa', lat: 55.9533, lng: -3.1883 },
    }

    const wrapper = mountComponent()
    await flushPromises()
    await nextTick()

    expect(wrapper.find('.donation-ask-stub').exists()).toBe(false)

    window.history.replaceState({}, '')
  })
})

// The page is kept alive (definePageMeta keepalive) so that Back from a chat
// opened on it lands where the member was. These drive it the way the router
// does: shown, parked while elsewhere, shown again.
describe('myposts.vue kept alive', () => {
  const PageHost = defineComponent({
    name: 'PageHost',
    setup() {
      return () => h(Suspense, null, { default: () => h(MyPostsPage) })
    },
  })
  const Elsewhere = defineComponent({
    name: 'ElsewherePage',
    setup() {
      return () => h('div', { class: 'elsewhere' })
    },
  })

  function mountKeptAlive() {
    const onPage = ref(true)
    const Host = defineComponent({
      setup() {
        return () =>
          h(KeepAlive, null, {
            default: () => h(onPage.value ? PageHost : Elsewhere),
          })
      },
    })
    const wrapper = mount(Host, {
      global: { plugins: [createPinia()], stubs: pageStubs },
    })
    return { wrapper, onPage }
  }

  async function settle() {
    await flushPromises()
    await nextTick()
  }

  async function leaveAndReturn(onPage, whileAway = () => {}) {
    onPage.value = false
    await settle()
    whileAway()
    onPage.value = true
    await settle()
  }

  beforeEach(() => {
    vi.clearAllMocks()
    setActivePinia(createPinia())
    mockMe.value = { id: 1, displayname: 'Test User', settings: {} }
    mockMessageStore.byUserList = {}
    mockMessageStore.list = {
      8: { id: 8, subject: 'table', lat: 55.9533, lng: -3.1883 },
      7: { id: 7, subject: 'sofa', lat: 55.9533, lng: -3.1883 },
    }
    mockMessageStore.byId = vi.fn(() => null)
    mockMessageStore.fetchByUser = vi.fn().mockResolvedValue([])
    mockMessageStore.fetch = vi.fn().mockResolvedValue({})
    mockSearchStore.fetch = vi.fn().mockResolvedValue([])
    window.history.replaceState({}, '')
    window.scrollTo = vi.fn()
    window.scrollBy = vi.fn()
  })

  function pageMeta() {
    return globalThis.definePageMeta.mock.calls.at(-1)[0]
  }

  it('lets the router scroll on a first visit', async () => {
    mountKeptAlive()
    await settle()
    window.history.replaceState({}, '')

    expect(pageMeta().scrollToTop()).toBe(true)
  })

  it('takes the scroll from the router on a return to its own entry', async () => {
    const { onPage } = mountKeptAlive()
    await settle()

    await leaveAndReturn(onPage)

    expect(pageMeta().scrollToTop()).toBe(false)
    expect(window.scrollTo).toHaveBeenCalled()
  })

  it('starts at the top when an entry it showed before is shown by a rebuilt page', async () => {
    window.history.replaceState({ myPostsArrival: 'from-before' }, '')

    mountKeptAlive()
    await settle()

    expect(window.scrollTo).toHaveBeenCalledWith(0, 0)
  })

  it('puts its title back in the phone header when shown again', async () => {
    const { onPage } = mountKeptAlive()
    await settle()

    await leaveAndReturn(onPage, () => {
      mockMiscStore.pageTitle = 'Someone in a chat'
    })

    expect(mockMiscStore.pageTitle).toBe('My Posts')
  })

  it('asks Nuxt to keep it alive', async () => {
    mountKeptAlive()
    await settle()

    expect(globalThis.definePageMeta).toHaveBeenCalledWith(
      expect.objectContaining({ keepalive: true })
    )
  })

  it('marks the history entry it arrived on', async () => {
    mountKeptAlive()
    await settle()

    expect(window.history.state.myPostsArrival).toBeTruthy()
  })

  it('comes back to the same entry exactly as it was left, without refetching', async () => {
    window.history.replaceState({ type: 'Offer', ids: [8] }, '')
    const { wrapper, onPage } = mountKeptAlive()
    await settle()
    expect(wrapper.find('.donation-ask-stub').exists()).toBe(true)
    const fetchesBefore = mockMessageStore.fetchByUser.mock.calls.length

    // Away in a chat; Back returns to the same history entry, token and all.
    await leaveAndReturn(onPage)

    expect(wrapper.find('.donation-ask-stub').exists()).toBe(true)
    expect(mockMessageStore.fetchByUser.mock.calls.length).toBe(fetchesBefore)
  })

  it('treats a new visit as a fresh arrival and refreshes the posts', async () => {
    window.history.replaceState({ type: 'Offer', ids: [8] }, '')
    const { wrapper, onPage } = mountKeptAlive()
    await settle()
    expect(wrapper.find('.donation-ask-stub').exists()).toBe(true)
    const fetchesBefore = mockMessageStore.fetchByUser.mock.calls.length

    // A new history entry, as after posting a WANTED: no token of ours on it.
    await leaveAndReturn(onPage, () =>
      window.history.replaceState({ type: 'Wanted', ids: [7] }, '')
    )

    expect(wrapper.find('.donation-ask-stub').exists()).toBe(false)
    expect(wrapper.find('.wanted-matches-stub').exists()).toBe(true)
    expect(mockMessageStore.fetchByUser.mock.calls.length).toBeGreaterThan(
      fetchesBefore
    )
  })

  it('forgets the last member arrival when a different member logs in', async () => {
    window.history.replaceState({ type: 'Offer', ids: [8] }, '')
    const { wrapper } = mountKeptAlive()
    await settle()
    expect(wrapper.find('.donation-ask-stub').exists()).toBe(true)

    mockMe.value = { id: 2, displayname: 'Someone Else', settings: {} }
    await settle()

    expect(wrapper.find('.donation-ask-stub').exists()).toBe(false)
    expect(mockMessageStore.fetchByUser).toHaveBeenCalledWith(2, true, true)
  })

  it('keeps the router fields when it clears the arrival state', async () => {
    vi.useFakeTimers({ toFake: ['setTimeout'] })
    try {
      window.history.replaceState(
        { type: 'Offer', ids: [8], back: '/give', position: 4 },
        ''
      )
      mountKeptAlive()
      await settle()

      vi.advanceTimersByTime(5000)

      expect(window.history.state.type).toBe(null)
      expect(window.history.state.back).toBe('/give')
      expect(window.history.state.position).toBe(4)
    } finally {
      vi.useRealTimers()
    }
  })
})
