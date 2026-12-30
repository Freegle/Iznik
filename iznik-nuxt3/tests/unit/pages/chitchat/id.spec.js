import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { ref, reactive } from 'vue'

import ChitchatPage from '~/pages/chitchat/[[id]].vue'

// Mock all component imports BEFORE the page loads to prevent Nuxt internal imports.
vi.mock('~/components/NewsCommunityEventVolunteerSummary', () => ({
  default: { template: '<div />' },
}))
vi.mock('~/components/VisibleWhen', () => ({
  default: { template: '<div><slot /></div>', props: ['at'] },
}))
// The slider has its own specs; here it only has to be there or not.
vi.mock('~/components/DistanceSliderRow', () => ({
  default: { template: '<div class="distance-slider-row" />', props: ['id'] },
}))
vi.mock('~/components/GlobalMessage', () => ({
  default: { template: '<div />' },
}))
vi.mock('~/components/NoticeMessage', () => ({
  default: {
    template: '<div><slot /></div>',
    props: ['variant'],
  },
}))
vi.mock('~/components/AutoHeightTextarea', () => ({
  default: {
    template: '<textarea class="composer-textarea" />',
    props: ['id', 'modelValue'],
    methods: { focus() {} },
  },
}))
vi.mock('~/components/InfiniteLoading', () => ({
  default: {
    template: '<div class="infinite-loading" />',
    props: ['identifier', 'forceUseInfiniteWrapper', 'distance'],
    emits: ['infinite'],
  },
}))
vi.mock('~/components/NewsThread.vue', () => ({
  default: {
    name: 'NewsThread',
    template: '<div class="news-thread" />',
    props: ['id', 'scrollTo', 'duplicateCount', 'context'],
  },
}))
vi.mock('~/components/MessageListUpToDate.vue', () => ({
  default: { template: '<div />' },
}))

// Mock stores
const mockNewsfeedStore = {
  feed: [],
  count: 0,
  maxSeen: null,
  seenBeforeVisit: null,
  delayedSeenMode: false,
  delayedSeenTimer: null,
  fetchFeed: vi.fn().mockResolvedValue([]),
  fetch: vi.fn().mockResolvedValue({}),
  fetchCount: vi.fn().mockResolvedValue(0),
  reset: vi.fn(),
  send: vi.fn(),
  byId: vi.fn(),
  snapshotSeenBeforeVisit: vi.fn(),
  ensureSeenBaselineForThreadView: vi.fn(),
  startDelayedSeen: vi.fn(),
  markAllSeen: vi.fn(),
  markAllRead: vi.fn().mockResolvedValue(undefined),
}

vi.mock('~/stores/newsfeed', () => ({
  useNewsfeedStore: () => mockNewsfeedStore,
}))

// Stateful AND reactive, because the newsletter review filter round-trips
// through it: the real store is a Pinia getter over reactive state, so a plain
// object here would leave the computed with nothing to track.
const mockMiscState = reactive({})
const mockMiscStore = {
  get breakpoint() {
    return mockMiscState.breakpoint
  },
  get: vi.fn((key) => mockMiscState[key]),
  set: vi.fn(({ key, value }) => {
    mockMiscState[key] = value
  }),
}

vi.mock('~/stores/misc', () => ({
  useMiscStore: () => mockMiscStore,
}))

const mockTeamStore = {
  fetch: vi.fn().mockResolvedValue({}),
  getTeam: vi.fn(),
}

vi.mock('~/stores/team', () => ({
  useTeamStore: () => mockTeamStore,
}))

vi.mock('~/stores/location', () => ({
  useLocationStore: () => ({
    fetchv2: vi.fn().mockResolvedValue({ name: 'Test Area' }),
  }),
}))

// Mock useMe
const mockMe = ref({ id: 1, displayname: 'Test User', settings: {} })
const mockChitChatMod = ref(false)

vi.mock('~/composables/useMe', () => ({
  useMe: () => ({
    me: mockMe,
    myGroups: ref([]),
    chitChatMod: mockChitChatMod,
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
    useRoute: () => ({
      params: routeState.params,
      query: {},
      path: '/',
      name: 'chitchat',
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
  name: 'chitchat',
  fullPath: '/',
  matched: [],
  redirectedFrom: undefined,
  meta: {},
})

vi.mock('~/composables/useBuildHead', () => ({
  buildHead: () => ({}),
}))

vi.mock('~/composables/useTwem', () => ({
  untwem: (msg) => msg,
}))

// Nuxt macros
globalThis.definePageMeta = vi.fn()
globalThis.useHead = vi.fn()
globalThis.useRuntimeConfig = () => ({ public: { BUILD_DATE: '2026-01-01' } })
globalThis.defineAsyncComponent = (fn) => ({ template: '<div />' })

describe('chitchat/[[id]].vue loadMore', () => {
  let wrapper

  function mountComponent() {
    wrapper = mount(ChitchatPage, {
      global: {
        plugins: [createPinia()],
        stubs: {
          'client-only': { template: '<div><slot /></div>' },
          'b-container': { template: '<div><slot /></div>' },
          'b-row': { template: '<div><slot /></div>' },
          'b-col': { template: '<div><slot /></div>' },
          'b-form-select': {
            template: '<select />',
            props: ['modelValue', 'options'],
          },
          'b-form-checkbox': {
            template:
              '<label class="form-check"><input type="checkbox" :checked="modelValue" @change="$emit(\'update:modelValue\', $event.target.checked)"><slot /></label>',
            props: ['modelValue'],
            emits: ['update:modelValue'],
          },
          'b-spinner': { template: '<span />' },
          'v-icon': { template: '<i />' },
          OurUploader: { template: '<div />' },
          OurUploadedImage: { template: '<div />' },
          NuxtPicture: { template: '<div />' },
          SidebarLeft: { template: '<div />' },
          SidebarRight: { template: '<div />' },
          ExpectedRepliesWarning: { template: '<div />' },
          Suspense: { template: '<div><slot /></div>' },
        },
      },
    })
  }

  beforeEach(() => {
    vi.clearAllMocks()
    setActivePinia(createPinia())
    mockMe.value = { id: 1, displayname: 'Test User', settings: {} }
    mockChitChatMod.value = false
    Object.keys(mockMiscState).forEach((k) => delete mockMiscState[k])
    mockNewsfeedStore.feed = []
    mockNewsfeedStore.count = 0
    routeState.params = {}
  })

  afterEach(() => {
    wrapper?.unmount()
    wrapper = null
  })

  it('loadMore calls loaded (not complete) when auth not hydrated', () => {
    mockMe.value = null
    mountComponent()
    const mockState = { loaded: vi.fn(), complete: vi.fn() }

    wrapper.vm.loadMore(mockState)

    expect(mockState.loaded).toHaveBeenCalled()
    expect(mockState.complete).not.toHaveBeenCalled()
  })

  it('loadMore calls loaded (not complete) when feed is empty', () => {
    mockNewsfeedStore.feed = []
    mountComponent()
    const mockState = { loaded: vi.fn(), complete: vi.fn() }

    wrapper.vm.loadMore(mockState)

    expect(mockState.loaded).toHaveBeenCalled()
    expect(mockState.complete).not.toHaveBeenCalled()
  })

  it('loadMore increments show when more items available', () => {
    mockNewsfeedStore.feed = [
      { id: 1, userid: 1 },
      { id: 2, userid: 2 },
    ]
    mountComponent()
    wrapper.vm.show = 0
    const mockState = { loaded: vi.fn(), complete: vi.fn() }

    wrapper.vm.loadMore(mockState)

    expect(wrapper.vm.show).toBe(1)
  })

  it('loadMore calls complete when all items shown', () => {
    mockNewsfeedStore.feed = [{ id: 1, userid: 1 }]
    mountComponent()
    wrapper.vm.show = 1
    const mockState = { loaded: vi.fn(), complete: vi.fn() }

    wrapper.vm.loadMore(mockState)

    expect(mockState.complete).toHaveBeenCalled()
  })

  it('does not refetch feed when selectedArea changes because of logout', async () => {
    // Regression: logout resets the auth store, nulling me.  For users with a
    // newsfeedarea set that flips selectedArea to 0, and the watcher refetched
    // the feed without a JWT → 401 → fatal "Oh dear" error page.
    mockMe.value = {
      id: 1,
      displayname: 'Test User',
      settings: { newsfeedarea: 12345 },
    }
    mountComponent()
    await flushPromises()
    vi.clearAllMocks()

    mockMe.value = null
    await flushPromises()

    expect(mockNewsfeedStore.reset).not.toHaveBeenCalled()
    expect(mockNewsfeedStore.fetchFeed).not.toHaveBeenCalled()
  })

  it('refetches feed when a logged-in user changes area', async () => {
    mockMe.value = {
      id: 1,
      displayname: 'Test User',
      settings: { newsfeedarea: 0 },
    }
    mountComponent()
    await flushPromises()
    vi.clearAllMocks()

    mockMe.value.settings.newsfeedarea = 12345
    await flushPromises()

    expect(mockNewsfeedStore.reset).toHaveBeenCalled()
    expect(mockNewsfeedStore.fetchFeed).toHaveBeenCalledWith(12345, false)
  })

  describe('newsletter review filter', () => {
    // Community News drips posts to one area at a time and the feed caps them,
    // so support and the ChitChat Moderation team had no way to see what was
    // going out nationally.
    const checkbox = () => wrapper.find('.filter-newsletters input')

    it('is not offered to an ordinary member', async () => {
      mockChitChatMod.value = false
      mountComponent()
      await flushPromises()

      expect(checkbox().exists()).toBe(false)
    })

    it('is offered to a ChitChat moderator', async () => {
      mockChitChatMod.value = true
      mountComponent()
      await flushPromises()

      expect(checkbox().exists()).toBe(true)
    })

    it('rebuilds the feed with the flag when switched on', async () => {
      mockChitChatMod.value = true
      mockMe.value = {
        id: 1,
        displayname: 'Test User',
        settings: { newsfeedarea: 8046 },
      }
      mountComponent()
      await flushPromises()
      vi.clearAllMocks()

      await checkbox().setValue(true)
      await flushPromises()

      expect(mockNewsfeedStore.reset).toHaveBeenCalled()
      expect(mockNewsfeedStore.fetchFeed).toHaveBeenCalledWith(8046, true)
    })

    it('starts from the remembered setting on the next visit', async () => {
      mockChitChatMod.value = true
      mockMiscState.chitchatallnewsletters = true
      mountComponent()
      await flushPromises()

      expect(mockNewsfeedStore.fetchFeed).toHaveBeenCalledWith(
        expect.anything(),
        true
      )
    })

    it('fetches the moderation team so the filter can appear for a plain member of it', async () => {
      mockMe.value = {
        id: 1,
        displayname: 'Test User',
        settings: {},
        teams: ['ChitChat Moderation'],
      }
      mountComponent()
      await flushPromises()

      expect(mockTeamStore.fetch).toHaveBeenCalledWith('ChitChat Moderation')
    })

    it('does not fetch the moderation team for an ordinary member', async () => {
      mockMe.value = {
        id: 1,
        displayname: 'Test User',
        settings: {},
        teams: [],
      }
      mountComponent()
      await flushPromises()

      expect(mockTeamStore.fetch).not.toHaveBeenCalled()
    })
  })

  it('does not hide consecutive posts from same user when message field is missing', () => {
    // Feed summary objects from the API only have id/userid/hidden — no message field.
    // Regression: undefined === undefined was true, so all consecutive same-user posts
    // were wrongly grouped as "duplicates" and hidden.
    mockNewsfeedStore.feed = [
      { id: 3, userid: 100 },
      { id: 2, userid: 100 },
      { id: 1, userid: 100 },
    ]
    mountComponent()
    wrapper.vm.show = 10

    // All 3 posts should be visible in newsfeedToShow
    const shown = wrapper.vm.newsfeedToShow
    expect(shown).toHaveLength(3)
    expect(shown.map((s) => s.id)).toEqual([3, 2, 1])
  })

  it('hides actual duplicate posts with identical message text', () => {
    // When message IS populated and identical, duplicates should be grouped.
    mockNewsfeedStore.feed = [
      { id: 3, userid: 100, message: 'Hello world' },
      { id: 2, userid: 100, message: 'Hello world' },
      { id: 1, userid: 200, message: 'Different user' },
    ]
    mountComponent()
    wrapper.vm.show = 10

    const shown = wrapper.vm.newsfeedToShow
    // Post 2 is a true duplicate of post 3 (same user, same message)
    expect(shown).toHaveLength(2)
    expect(shown.map((s) => s.id)).toEqual([3, 1])
  })

  it('does not hide posts from same user with different messages', () => {
    mockNewsfeedStore.feed = [
      { id: 3, userid: 100, message: 'First post' },
      { id: 2, userid: 100, message: 'Second post' },
      { id: 1, userid: 100, message: 'Third post' },
    ]
    mountComponent()
    wrapper.vm.show = 10

    const shown = wrapper.vm.newsfeedToShow
    expect(shown).toHaveLength(3)
    expect(shown.map((s) => s.id)).toEqual([3, 2, 1])
  })

  describe('thread rendering context', () => {
    it('renders feed cards in feed context', async () => {
      mockNewsfeedStore.feed = [{ id: 7, userid: 100, message: 'Hi' }]
      mountComponent()
      wrapper.vm.show = 1
      await flushPromises()

      const thread = wrapper.findComponent('.news-thread')
      expect(thread.exists()).toBe(true)
      expect(thread.props('context')).toBe('feed')
    })

    it('renders a deep-linked thread in thread context', async () => {
      routeState.params = { id: '456' }
      mockNewsfeedStore.fetch.mockResolvedValue({ id: 456, threadhead: 456 })
      mockNewsfeedStore.byId.mockReturnValue({ id: 456, userid: 100 })
      mountComponent()
      await flushPromises()

      const thread = wrapper.findComponent('.news-thread')
      expect(thread.exists()).toBe(true)
      expect(thread.props('context')).toBe('thread')
    })
  })

  describe('seen baseline', () => {
    it('secures the baseline before dispatching the thread fetch on a deep link', async () => {
      routeState.params = { id: '456' }
      mountComponent()
      await flushPromises()

      expect(
        mockNewsfeedStore.ensureSeenBaselineForThreadView
      ).toHaveBeenCalled()
      expect(mockNewsfeedStore.fetch).toHaveBeenCalled()
      // Order matters: delayedSeenMode must be on before the fetch's addItems
      // could fire an instant Seen POST for everything in the thread.
      expect(
        mockNewsfeedStore.ensureSeenBaselineForThreadView.mock
          .invocationCallOrder[0]
      ).toBeLessThan(mockNewsfeedStore.fetch.mock.invocationCallOrder[0])
      // The feed's own per-visit re-snapshot must NOT run here: it would wipe
      // the baseline a feed-to-thread navigation is relying on.
      expect(mockNewsfeedStore.snapshotSeenBeforeVisit).not.toHaveBeenCalled()
    })

    it('fetches a deep-linked thread by its number', async () => {
      routeState.params = { id: '456' }
      mountComponent()
      await flushPromises()

      expect(mockNewsfeedStore.fetch).toHaveBeenCalledWith(456, true)
    })

    it('fetches no thread when the id is not a number', async () => {
      routeState.params = { id: '../../e/d/i/x?url=aGk=' }
      mountComponent()
      await flushPromises()

      expect(mockNewsfeedStore.fetch).not.toHaveBeenCalledWith(
        expect.stringContaining('..'),
        expect.anything()
      )
      expect(
        mockNewsfeedStore.fetch.mock.calls.every(
          ([id]) => typeof id === 'number'
        )
      ).toBe(true)
    })

    it('starts the delayed seen timer on a thread deep link', async () => {
      routeState.params = { id: '456' }
      mountComponent()
      await flushPromises()

      expect(mockNewsfeedStore.startDelayedSeen).toHaveBeenCalledWith(30000)
    })

    it('still snapshots and delays on the feed view', async () => {
      mountComponent()
      await flushPromises()

      expect(mockNewsfeedStore.snapshotSeenBeforeVisit).toHaveBeenCalled()
      expect(mockNewsfeedStore.startDelayedSeen).toHaveBeenCalledWith(30000)
    })
  })

  describe('on a phone', () => {
    // On a phone the composer, the distance slider, the events card and "Mark
    // all read" filled the first screen before any post. They shrink to one
    // line each there, and open when tapped.
    beforeEach(() => {
      mockMiscState.breakpoint = 'xs'
    })

    it('shows the post box as one line until it is tapped', async () => {
      mountComponent()
      await flushPromises()

      expect(wrapper.find('.composer-prompt').text()).toBe(
        "What's on your mind?"
      )
      expect(wrapper.find('.composer-textarea').exists()).toBe(false)
      expect(wrapper.text()).not.toContain('Start a conversation')

      await wrapper.find('.composer-prompt').trigger('click')

      expect(wrapper.find('.composer-textarea').exists()).toBe(true)
      expect(wrapper.find('.composer-prompt').exists()).toBe(false)
      expect(wrapper.text()).toContain('Be kind, we may moderate')
    })

    it('opens the post box ready for a photo from the camera button', async () => {
      mountComponent()
      await flushPromises()

      await wrapper.find('.composer-camera').trigger('click')

      expect(wrapper.find('.composer-textarea').exists()).toBe(true)
      expect(wrapper.vm.uploading).toBe(true)
    })

    it('shows the distance as a button that opens the slider', async () => {
      mountComponent()
      await flushPromises()

      const chip = wrapper.find('.filter-chip--distance')
      expect(chip.text()).toContain('Anywhere')
      expect(chip.attributes('aria-expanded')).toBe('false')
      // Hidden, not removed: the slider tidies up older settings when it mounts.
      expect(wrapper.find('.filter-section').exists()).toBe(true)
      expect(wrapper.find('.filter-section').attributes('style')).toContain(
        'display: none'
      )

      await chip.trigger('click')

      expect(chip.attributes('aria-expanded')).toBe('true')
      expect(
        wrapper.find('.filter-section').attributes('style') || ''
      ).not.toContain('display: none')
    })

    it('names the chosen distance on the button', async () => {
      mockMe.value = {
        id: 1,
        displayname: 'Test User',
        settings: { newsfeedarea: 8046, newsfeedMinutes: 20 },
      }
      mountComponent()
      await flushPromises()

      expect(wrapper.find('.filter-chip--distance').text()).toContain(
        'Up to 20 min away'
      )
    })

    it('says Nearby for an older setting with no travel time', async () => {
      mockMe.value = {
        id: 1,
        displayname: 'Test User',
        settings: { newsfeedarea: 8046 },
      }
      mountComponent()
      await flushPromises()

      expect(wrapper.find('.filter-chip--distance').text()).toContain('Nearby')
    })

    it('offers the newsletter review as a button to a ChitChat moderator only', async () => {
      mountComponent()
      await flushPromises()
      expect(wrapper.find('.filter-chip--newsletters').exists()).toBe(false)
      wrapper.unmount()

      mockChitChatMod.value = true
      mockMe.value = {
        id: 1,
        displayname: 'Test User',
        settings: { newsfeedarea: 8046 },
      }
      mountComponent()
      await flushPromises()
      vi.clearAllMocks()

      const chip = wrapper.find('.filter-chip--newsletters')
      expect(chip.attributes('aria-pressed')).toBe('false')
      // The checkbox lives in the desktop layout only.
      expect(wrapper.find('.filter-newsletters').exists()).toBe(false)

      await chip.trigger('click')
      await flushPromises()

      expect(chip.attributes('aria-pressed')).toBe('true')
      expect(mockNewsfeedStore.fetchFeed).toHaveBeenCalledWith(8046, true)
    })

    it('puts Mark all read in the button row', async () => {
      mockNewsfeedStore.count = 8
      mountComponent()
      await flushPromises()

      const chip = wrapper.find('.filter-chips .markallread-btn')
      expect(chip.text()).toBe('Mark 8 read')
      expect(wrapper.find('.markallread-row').exists()).toBe(false)

      await chip.trigger('click')
      expect(mockNewsfeedStore.markAllRead).toHaveBeenCalled()
    })

    it('closes the post box again once the post is sent', async () => {
      mountComponent()
      await flushPromises()
      await wrapper.find('.composer-prompt').trigger('click')

      wrapper.vm.startThread = 'Anyone know a good bike shop?'
      await wrapper.vm.postIt()
      await flushPromises()

      expect(mockNewsfeedStore.send).toHaveBeenCalled()
      expect(wrapper.find('.composer-prompt').exists()).toBe(true)
    })
  })

  describe('when the screen size changes or is not known yet', () => {
    it('keeps typed text in view when a tablet turns to portrait', async () => {
      mockMiscState.breakpoint = 'lg'
      mountComponent()
      await flushPromises()
      wrapper.vm.startThread = 'Half-written post'

      mockMiscState.breakpoint = 'md'
      await flushPromises()

      expect(wrapper.find('.composer-textarea').exists()).toBe(true)
      expect(wrapper.find('.composer-prompt').exists()).toBe(false)
    })

    it('keeps a photo upload open when the screen narrows', async () => {
      mockMiscState.breakpoint = 'lg'
      mountComponent()
      await flushPromises()
      wrapper.vm.photoAdd()

      mockMiscState.breakpoint = 'md'
      await flushPromises()

      expect(wrapper.find('.composer-textarea').exists()).toBe(true)
    })

    it('asks the browser for the width before the breakpoint is known', async () => {
      const original = window.matchMedia
      window.matchMedia = vi.fn(() => ({ matches: true }))
      try {
        mountComponent()
        await flushPromises()

        expect(wrapper.find('.composer-prompt').exists()).toBe(true)
        expect(window.matchMedia).toHaveBeenCalledWith('(max-width: 991.98px)')
      } finally {
        window.matchMedia = original
      }
    })

    it('draws the large-screen layout when neither is known', async () => {
      const original = window.matchMedia
      window.matchMedia = undefined
      try {
        mountComponent()
        await flushPromises()

        expect(wrapper.find('.composer-textarea').exists()).toBe(true)
      } finally {
        window.matchMedia = original
      }
    })
  })

  describe('on a large screen', () => {
    it('keeps the full post box, slider and checkbox', async () => {
      mockMiscState.breakpoint = 'lg'
      mockChitChatMod.value = true
      mountComponent()
      await flushPromises()

      expect(wrapper.text()).toContain('Start a conversation')
      expect(wrapper.find('.composer-textarea').exists()).toBe(true)
      expect(wrapper.find('.filter-section').exists()).toBe(true)
      expect(wrapper.find('.filter-newsletters').exists()).toBe(true)
      expect(wrapper.find('.filter-chips').exists()).toBe(false)
    })
  })
})
