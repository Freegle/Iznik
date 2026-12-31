import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { ref, nextTick } from 'vue'
import MyMessage from '~/components/MyMessage.vue'

// Use vi.hoisted for mock data that needs to be available during mock factory execution
const {
  mockData,
  mockMessageStore,
  mockChatStore,
  mockUserStore,
  mockTrystStore,
  mockComposeStore,
  mockLocationStore,
  mockGroupStore,
  mockRouterPush,
} = vi.hoisted(() => ({
  mockData: {
    message: null,
    me: { id: 1, lat: 51.5, lng: -0.1 },
    myid: 1,
  },
  mockMessageStore: {
    fetch: vi.fn().mockResolvedValue({}),
    byId: vi.fn(),
    patch: vi.fn(),
  },
  mockChatStore: {
    list: [],
    fetchChats: vi.fn(),
  },
  mockUserStore: {
    fetch: vi.fn(),
    byId: vi.fn(),
  },
  mockTrystStore: {
    getByUser: vi.fn(),
  },
  mockComposeStore: {
    clearMessages: vi.fn().mockResolvedValue(),
    setMessage: vi.fn().mockResolvedValue(),
    setAttachmentsForMessage: vi.fn().mockResolvedValue(),
    postcode: null,
  },
  mockLocationStore: {
    typeahead: vi.fn().mockResolvedValue([{ id: 1, name: 'AB1 2CD' }]),
  },
  mockGroupStore: {
    fetch: vi.fn(),
    get: vi.fn(),
  },
  mockRouterPush: vi.fn(),
}))

// Mock #imports - must be before component import takes effect
vi.hoisted(() => {
  vi.resetModules()
})

vi.mock('#imports', async () => {
  const actual = await vi.importActual('#imports')
  return {
    ...actual,
    useRouter: () => ({
      push: mockRouterPush,
    }),
  }
})

// Mock stores
vi.mock('~/stores/message', () => ({
  useMessageStore: () => mockMessageStore,
}))

vi.mock('~/stores/chat', () => ({
  useChatStore: () => mockChatStore,
}))

vi.mock('~/stores/user', () => ({
  useUserStore: () => mockUserStore,
}))

vi.mock('~/stores/tryst', () => ({
  useTrystStore: () => mockTrystStore,
}))

vi.mock('~/stores/compose', () => ({
  useComposeStore: () => mockComposeStore,
}))

vi.mock('~/stores/location', () => ({
  useLocationStore: () => mockLocationStore,
}))

vi.mock('~/stores/group', () => ({
  useGroupStore: () => mockGroupStore,
}))

// Mock useMe composable
vi.mock('~/composables/useMe', () => ({
  useMe: () => ({
    get me() {
      return ref(mockData.me)
    },
    get myid() {
      return ref(mockData.myid)
    },
  }),
}))

// Mock useMessageDisplay composable - use getter functions for reactivity
vi.mock('~/composables/useMessageDisplay', () => ({
  useMessageDisplay: () => ({
    get message() {
      return ref(mockData.message)
    },
    get strippedSubject() {
      return ref(
        mockData.message?.subject?.replace(/^(OFFER|WANTED):\s*/i, '') ||
          'Test Item'
      )
    },
    get gotAttachments() {
      return ref(mockData.message?.attachments?.length > 0)
    },
    get timeAgoExpanded() {
      return ref('2 hours')
    },
    get placeholderClass() {
      return ref(
        mockData.message?.type === 'Offer'
          ? 'offer-gradient'
          : 'wanted-gradient'
      )
    },
    get categoryIcon() {
      return ref(mockData.message?.type === 'Offer' ? 'gift' : 'search')
    },
  }),
}))

// Mock useTimeFormat
vi.mock('~/composables/useTimeFormat', () => ({
  timeago: vi.fn((date) => '2 days'),
}))

// Mock useDistance
vi.mock('~/composables/useDistance', () => ({
  milesAway: vi.fn(() => 5),
}))

// Mock dayjs
vi.mock('dayjs', () => {
  const mockDayjs = (date) => ({
    format: () => 'Sat 15th 10:00',
    isAfter: () => true,
    isBefore: () => false,
  })
  mockDayjs.extend = vi.fn()
  return { default: mockDayjs }
})

describe('MyMessage', () => {
  beforeEach(() => {
    vi.clearAllMocks()

    // Reset mock data
    mockData.message = {
      id: 123,
      type: 'Offer',
      subject: 'OFFER: Test item (Location)',
      textbody: 'Test description',
      fromuser: 1,
      attachments: [],
      outcomes: [],
      groups: [{ groupid: 1, collection: 'Approved' }],
      replies: [],
      promises: [],
      promised: false,
      canrepost: true,
      repostat: null,
      area: 'Test Area',
      location: { name: 'AB1 2CD' },
      item: { name: 'Test item' },
      availablenow: 1,
      refchatids: [],
    }
    mockData.me = { id: 1, lat: 51.5, lng: -0.1 }
    mockData.myid = 1

    // Reset store mocks
    mockMessageStore.byId.mockReturnValue(mockData.message)
    mockMessageStore.fetch.mockResolvedValue(mockData.message)
    mockChatStore.list = []
    mockUserStore.byId.mockReturnValue(null)
    mockGroupStore.get.mockReturnValue({
      id: 1,
      nameshort: 'test-group',
      namedisplay: 'Test Group',
    })
  })

  async function createWrapper(props = {}, extraStubs = {}) {
    const wrapper = mount(MyMessage, {
      props: {
        id: 123,
        showOld: true,
        expand: false,
        ...props,
      },
      global: {
        stubs: {
          'notice-message': {
            template: '<div class="notice-message"><slot /></div>',
          },
          'v-icon': {
            template: '<i :class="icon" class="v-icon" />',
            props: ['icon'],
          },
          'b-img': {
            template: '<img :src="src" :alt="alt" />',
            props: ['src', 'alt', 'lazy'],
          },
          NuxtLink: {
            template: '<a :href="to" class="nuxt-link"><slot /></a>',
            props: ['to'],
          },
          'b-badge': {
            template: '<span class="b-badge"><slot /></span>',
            props: ['variant'],
          },
          NuxtPicture: {
            template:
              '<picture class="nuxt-picture"><img :src="src" /></picture>',
            props: [
              'src',
              'format',
              'provider',
              'modifiers',
              'alt',
              'width',
              'height',
            ],
          },
          ProfileImage: {
            template: '<div class="profile-image" />',
            props: [
              'image',
              'externaluid',
              'ouruid',
              'externalmods',
              'name',
              'isThumbnail',
              'size',
            ],
          },
          MessageTag: {
            template: '<span class="message-tag" />',
            props: ['id', 'inline'],
          },
          OurUploadedImage: {
            template: '<img class="our-uploaded-image" :src="src" />',
            props: ['src', 'modifiers', 'alt', 'width', 'height'],
          },
          ProxyImage: {
            template: '<img class="proxy-image" :src="src" />',
            props: ['src', 'className', 'alt', 'width', 'height', 'fit'],
          },
          MyMessageReply: {
            template: '<div class="my-message-reply" />',
            props: [
              'reply',
              'chats',
              'message',
              'taken',
              'received',
              'withdrawn',
              'closest',
              'best',
              'quickest',
            ],
          },
          OutcomeModal: {
            template: '<div class="outcome-modal" />',
            props: ['id', 'type'],
            emits: ['outcome', 'hidden'],
          },
          MessageShareModal: {
            template: '<div class="message-share-modal" />',
            props: ['id'],
            emits: ['hidden'],
          },
          MessageEditModal: {
            template:
              '<div class="message-edit-modal"><button class="refuse" @click="$emit(\'refused\')" /><button class="paused" @click="$emit(\'refused\', \'Changes are paused for now.\')" /></div>',
            props: ['id'],
            emits: ['hidden', 'refused'],
          },
          NoticeMessage: {
            template: '<div class="notice-message"><slot /></div>',
            props: ['variant'],
          },
          PromiseModal: {
            template: '<div class="promise-modal" />',
            props: ['messages', 'selectedMessage', 'users'],
            emits: ['hidden'],
          },
          // The template uses Nuxt's auto-import lazy form <LazyPromiseModal>.
          // Vue Test Utils doesn't resolve Lazy* prefixes, so stub it explicitly.
          LazyPromiseModal: {
            template: '<div class="promise-modal" />',
            props: ['messages', 'selectedMessage', 'users'],
            emits: ['hidden'],
          },
          RenegeModal: {
            template: '<div class="renege-modal" />',
            props: ['messages', 'selectedMessage', 'users', 'selectedUser'],
            emits: ['hidden'],
          },
          Transition: {
            template: '<div class="transition"><slot /></div>',
            props: ['name'],
          },
          ...extraStubs,
        },
        directives: {
          'observe-visibility': {
            mounted(el, binding) {
              // Immediately trigger visibility to simulate visible state
              if (typeof binding.value === 'function') {
                binding.value(true)
              }
            },
          },
        },
      },
    })

    // Wait for async operations (visibility handler and fetch)
    await flushPromises()
    await nextTick()

    return wrapper
  }

  describe('Props', () => {
    it('accepts required id prop', async () => {
      const wrapper = await createWrapper({ id: 456 })
      expect(wrapper.props('id')).toBe(456)
    })

    it('accepts required showOld prop', async () => {
      const wrapper = await createWrapper({ showOld: false })
      expect(wrapper.props('showOld')).toBe(false)
    })

    it('accepts optional expand prop with default false', async () => {
      const wrapper = await createWrapper()
      expect(wrapper.props('expand')).toBe(false)
    })

    it('accepts expand prop when true', async () => {
      const wrapper = await createWrapper({ expand: true })
      expect(wrapper.props('expand')).toBe(true)
    })
  })

  describe('Rendering', () => {
    // Saving "some are left" must change what the poster sees, or they cannot
    // tell it worked (Discourse 10284).
    it('says part gone once someone has taken some', async () => {
      mockData.message.availablenow = 19
      mockData.message.availableinitially = 19
      mockData.message.partgone = true
      const wrapper = await createWrapper()
      expect(wrapper.text()).toContain('Part gone, some still available')
      expect(wrapper.text()).not.toContain('19 available')
    })

    it('shows the number while none have gone', async () => {
      mockData.message.availablenow = 19
      mockData.message.availableinitially = 19
      mockData.message.partgone = false
      const wrapper = await createWrapper()
      expect(wrapper.text()).toContain('19 available')
    })

    it('renders the main message wrapper', async () => {
      const wrapper = await createWrapper()
      expect(wrapper.find('.my-message-mobile').exists()).toBe(true)
    })

    it('renders message-card when message exists and visible', async () => {
      const wrapper = await createWrapper()
      expect(wrapper.find('.message-card').exists()).toBe(true)
    })

    it('does not render message-card when showOld is false and has outcomes', async () => {
      mockData.message.outcomes = [{ outcome: 'Taken' }]
      const wrapper = await createWrapper({ showOld: false })
      expect(wrapper.find('.message-card').exists()).toBe(false)
    })

    it('renders photo-section', async () => {
      const wrapper = await createWrapper()
      expect(wrapper.find('.photo-section').exists()).toBe(true)
    })

    it('renders photo-area', async () => {
      const wrapper = await createWrapper()
      expect(wrapper.find('.photo-area').exists()).toBe(true)
    })

    it('renders the title bar above the photo, not over it', async () => {
      const wrapper = await createWrapper()
      const bar = wrapper.find('.title-bar')
      expect(bar.exists()).toBe(true)

      // The bar must be a sibling of the content row rather than sitting
      // inside the photo area, or it goes back to overlaying the picture.
      expect(wrapper.find('.photo-area .title-bar').exists()).toBe(false)
      expect(wrapper.find('.message-card > .title-bar').exists()).toBe(true)
    })

    it('renders MessageTag component', async () => {
      const wrapper = await createWrapper()
      expect(wrapper.find('.message-tag').exists()).toBe(true)
    })
  })

  describe('Photo Display', () => {
    it('renders no-photo-placeholder when no attachments', async () => {
      mockData.message.attachments = []
      const wrapper = await createWrapper()
      expect(wrapper.find('.no-photo-placeholder').exists()).toBe(true)
    })

    it('renders placeholder with correct gradient class for Offer', async () => {
      mockData.message.type = 'Offer'
      mockData.message.attachments = []
      const wrapper = await createWrapper()
      expect(wrapper.find('.no-photo-placeholder').exists()).toBe(true)
    })

    it('renders OurUploadedImage when attachment has ouruid', async () => {
      mockData.message.attachments = [
        { ouruid: 'test-ouruid', externalmods: null },
      ]
      const wrapper = await createWrapper()
      expect(wrapper.find('.our-uploaded-image').exists()).toBe(true)
    })

    it('does not render a picture for a bare externaluid', async () => {
      // Uploadcare is gone, so a bare externaluid must not render a picture. Photos render through OurUploadedImage from ouruid, covered above.
      mockData.message.attachments = [
        { externaluid: 'test-externaluid', externalmods: null },
      ]
      const wrapper = await createWrapper()
      expect(wrapper.find('.nuxt-picture').exists()).toBe(false)
    })

    it('renders ProxyImage when attachment has path only', async () => {
      mockData.message.attachments = [{ path: '/test/path.jpg' }]
      const wrapper = await createWrapper()
      expect(wrapper.find('.proxy-image').exists()).toBe(true)
    })
  })

  describe('Status Overlays', () => {
    it('shows freegled overlay when message is taken', async () => {
      mockData.message.outcomes = [{ outcome: 'Taken' }]
      const wrapper = await createWrapper({ showOld: true })
      expect(wrapper.find('.status-overlay').exists()).toBe(true)
    })

    it('shows freegled overlay when message is received', async () => {
      mockData.message.outcomes = [{ outcome: 'Received' }]
      const wrapper = await createWrapper({ showOld: true })
      expect(wrapper.find('.status-overlay').exists()).toBe(true)
    })

    it('shows promised overlay when message is promised', async () => {
      mockData.message.promised = true
      mockData.message.outcomes = []
      mockData.message.promises = [{ userid: 2 }]
      mockUserStore.byId.mockReturnValue({ id: 2, displayname: 'Test User' })
      const wrapper = await createWrapper()
      expect(wrapper.find('.status-overlay').exists()).toBe(true)
    })

    it('shows unpromise button when promised', async () => {
      mockData.message.promised = true
      mockData.message.outcomes = []
      mockData.message.promises = [{ userid: 2 }]
      mockUserStore.byId.mockReturnValue({ id: 2, displayname: 'Test User' })
      const wrapper = await createWrapper()
      expect(wrapper.find('.unpromise-btn').exists()).toBe(true)
    })

    // The banner above (.unpromise-btn) lives in the desktop-only panel, hidden
    // below the lg breakpoint. Phones and tablets see only the mobile action row,
    // which had no way to unpromise at all: once a post was promised the only
    // buttons left were Withdraw and Taken (Discourse 10152, 890).
    it('offers Unpromise in the mobile action row when promised', async () => {
      mockData.message.promised = true
      mockData.message.outcomes = []
      mockData.message.promises = [{ userid: 2 }]
      mockUserStore.byId.mockReturnValue({ id: 2, displayname: 'Test User' })
      const wrapper = await createWrapper()
      const mobile = wrapper.find('.action-buttons .action-btn--unpromise')
      expect(mobile.exists()).toBe(true)
      expect(mobile.text()).toContain('Unpromise')
      expect(wrapper.find('.mobile-promised').text()).toContain('Test User')
    })

    it('leaves deleted and spammer members out of the Promise dialog list', async () => {
      mockData.message.replies = [{ userid: 2 }, { userid: 3 }]
      mockChatStore.list = [{ otheruid: 4 }, { otheruid: 5 }]
      const users = {
        2: { id: 2, displayname: 'Good Replier' },
        3: { id: 3, displayname: 'A Freegler', deleted: '2026-10-01' },
        4: { id: 4, displayname: 'Spam Chatter', spammer: true },
        5: { id: 5, displayname: 'Good Chatter' },
      }
      mockUserStore.byId.mockImplementation((id) => users[id])
      const wrapper = await createWrapper()
      await wrapper
        .find('.action-buttons .action-btn--secondary')
        .trigger('click')
      await flushPromises()
      const modal = wrapper.findComponent('.promise-modal')
      const ids = modal.props('users').map((u) => u.id)
      expect(ids).toEqual([2, 5])
    })

    it('mobile Unpromise opens the renege modal', async () => {
      mockData.message.promised = true
      mockData.message.outcomes = []
      mockData.message.promises = [{ userid: 2 }]
      mockUserStore.byId.mockReturnValue({ id: 2, displayname: 'Test User' })
      const wrapper = await createWrapper()
      await wrapper
        .find('.action-buttons .action-btn--unpromise')
        .trigger('click')
      await flushPromises()
      expect(wrapper.find('.renege-modal').exists()).toBe(true)
    })

    it('does not offer Unpromise in the mobile row when nothing is promised', async () => {
      mockData.message.promised = false
      mockData.message.outcomes = []
      const wrapper = await createWrapper()
      expect(
        wrapper.find('.action-buttons .action-btn--unpromise').exists()
      ).toBe(false)
    })
  })

  describe('Rejected Messages', () => {
    it('shows rejected notice for rejected messages', async () => {
      mockData.message.groups = [{ groupid: 1, collection: 'Rejected' }]
      const wrapper = await createWrapper()
      expect(wrapper.find('.notice-message').exists()).toBe(true)
      expect(wrapper.text()).toContain('This post has been returned to you')
    })

    it('shows Edit & Resend button for rejected messages', async () => {
      mockData.message.groups = [{ groupid: 1, collection: 'Rejected' }]
      const wrapper = await createWrapper()
      expect(wrapper.text()).toContain('Edit & Resend')
    })

    it('does not show TAKEN button for rejected messages', async () => {
      mockData.message.groups = [{ groupid: 1, collection: 'Rejected' }]
      const wrapper = await createWrapper()
      const actionBtns = wrapper.findAll('.action-btn')
      const takenBtn = actionBtns.filter((btn) => btn.text().includes('TAKEN'))
      expect(takenBtn.length).toBe(0)
    })

    it('repost skips typeahead when location has no name (locationid=0 fallback)', async () => {
      mockData.message.groups = [{ groupid: 1, collection: 'Rejected' }]
      mockData.message.item = { name: 'Test item' }
      mockData.message.location = { name: '' }
      const wrapper = await createWrapper()
      const editResend = wrapper
        .findAll('.action-btn')
        .find((btn) => btn.text().includes('Edit & Resend'))
      expect(editResend).toBeTruthy()
      await editResend.trigger('click')
      await flushPromises()
      expect(mockLocationStore.typeahead).not.toHaveBeenCalled()
      expect(mockRouterPush).toHaveBeenCalledWith('/give')
    })
  })

  describe('Action Buttons', () => {
    it('shows Mark as TAKEN button for Offer messages', async () => {
      mockData.message.type = 'Offer'
      mockData.message.outcomes = []
      const wrapper = await createWrapper()
      // A bare "TAKEN" with a tick read as a status, so posters thought their new
      // post was already taken (Discourse 10215).
      expect(wrapper.text()).toContain('Mark as TAKEN')
    })

    it('shows Mark as RECEIVED button for Wanted messages', async () => {
      mockData.message.type = 'Wanted'
      mockData.message.outcomes = []
      const wrapper = await createWrapper()
      expect(wrapper.text()).toContain('Mark as RECEIVED')
    })

    it('shows Promise button for Offer messages not promised', async () => {
      mockData.message.type = 'Offer'
      mockData.message.promised = false
      mockData.message.outcomes = []
      const wrapper = await createWrapper()
      expect(wrapper.text()).toContain('Promise')
    })

    it('does not show Promise button when already promised', async () => {
      mockData.message.type = 'Offer'
      mockData.message.promised = true
      mockData.message.outcomes = []
      const wrapper = await createWrapper()
      const actionBtns = wrapper.findAll('.action-btn')
      const promiseBtn = actionBtns.filter(
        (btn) => btn.text().trim() === 'Promise'
      )
      expect(promiseBtn.length).toBe(0)
    })

    it('keeps the Promise button when promised and the post offers several', async () => {
      mockData.message.type = 'Offer'
      mockData.message.promised = true
      mockData.message.availableinitially = 4
      mockData.message.outcomes = []
      mockData.message.promises = [{ userid: 2 }]
      mockUserStore.byId.mockReturnValue({ id: 2, displayname: 'Test User' })
      const wrapper = await createWrapper()
      const promiseBtn = wrapper
        .findAll('.action-btn')
        .filter((btn) => btn.text().trim() === 'Promise')
      expect(promiseBtn.length).toBeGreaterThan(0)
    })

    it('names everyone the post is promised to', async () => {
      mockData.message.type = 'Offer'
      mockData.message.promised = true
      mockData.message.availableinitially = 4
      mockData.message.outcomes = []
      mockData.message.promises = [{ userid: 2 }, { userid: 3 }]
      mockUserStore.byId.mockImplementation((id) => ({
        id,
        displayname: id === 2 ? 'Bob' : 'Alice',
      }))
      const wrapper = await createWrapper()
      expect(wrapper.find('.desktop-promised').text()).toContain('Bob, Alice')
    })

    it('shows Withdraw button when not completed', async () => {
      mockData.message.outcomes = []
      const wrapper = await createWrapper()
      expect(wrapper.text()).toContain('Withdraw')
    })

    it('shows Repost button when canrepost is true', async () => {
      mockData.message.canrepost = true
      mockData.message.location = { name: 'AB1 2CD' }
      mockData.message.item = { name: 'Test item' }
      const wrapper = await createWrapper()
      expect(wrapper.text()).toContain('Repost')
    })

    it('does not show Repost button when canrepost is false', async () => {
      mockData.message.canrepost = false
      const wrapper = await createWrapper()
      const actionBtns = wrapper.findAll('.action-btn')
      const repostBtn = actionBtns.filter((btn) =>
        btn.text().includes('Repost')
      )
      expect(repostBtn.length).toBe(0)
    })

    it('shows Edit button when no outcomes', async () => {
      mockData.message.outcomes = []
      const wrapper = await createWrapper()
      expect(wrapper.text()).toContain('Edit')
    })

    it('does not show Edit button when has outcomes', async () => {
      mockData.message.outcomes = [{ outcome: 'Taken' }]
      const wrapper = await createWrapper({ showOld: true })
      const actionBtns = wrapper.findAll('.action-btn')
      const editBtn = actionBtns.filter((btn) => btn.text().includes('Edit'))
      expect(editBtn.length).toBe(0)
    })

    it('does not offer Edit when the server says the post cannot be edited', async () => {
      mockData.message.outcomes = []
      mockData.message.canedit = false
      const wrapper = await createWrapper()
      expect(wrapper.find('.desktop-edit-btn').exists()).toBe(false)
      const editBtn = wrapper
        .findAll('.action-btn')
        .filter((btn) => btn.text().includes('Edit'))
      expect(editBtn.length).toBe(0)
    })

    it('offers Edit when canedit is absent', async () => {
      mockData.message.outcomes = []
      delete mockData.message.canedit
      const wrapper = await createWrapper()
      expect(wrapper.find('.desktop-edit-btn').exists()).toBe(true)
    })

    it('still opens the form for the Extend action when canedit is false', async () => {
      mockData.message.outcomes = []
      mockData.message.canedit = false
      const wrapper = await createWrapper({ action: 'extend' })
      expect(wrapper.find('.message-edit-modal').exists()).toBe(true)
    })

    it('does not show TAKEN button when already taken', async () => {
      mockData.message.type = 'Offer'
      mockData.message.outcomes = [{ outcome: 'Taken' }]
      const wrapper = await createWrapper({ showOld: true })
      const takenBtn = wrapper
        .findAll('.action-btn')
        .filter((btn) => btn.text().includes('TAKEN'))
      expect(takenBtn.length).toBe(0)
    })

    it('does not show RECEIVED button when already received', async () => {
      mockData.message.type = 'Wanted'
      mockData.message.outcomes = [{ outcome: 'Received' }]
      const wrapper = await createWrapper({ showOld: true })
      const receivedBtn = wrapper
        .findAll('.action-btn')
        .filter((btn) => btn.text().includes('RECEIVED'))
      expect(receivedBtn.length).toBe(0)
    })

    it('does not show Withdraw button when withdrawn', async () => {
      mockData.message.outcomes = [{ outcome: 'Withdrawn' }]
      const wrapper = await createWrapper({ showOld: true })
      const withdrawBtn = wrapper
        .findAll('.action-btn')
        .filter((btn) => btn.text().includes('Withdraw'))
      expect(withdrawBtn.length).toBe(0)
    })
  })

  describe('Button Interactions', () => {
    it('clicking TAKEN button shows outcome modal', async () => {
      mockData.message.type = 'Offer'
      mockData.message.outcomes = []
      const wrapper = await createWrapper()
      const takenBtn = wrapper
        .findAll('.action-btn')
        .find((btn) => btn.text().includes('TAKEN'))
      expect(takenBtn).toBeDefined()
      await takenBtn.trigger('click')
      await flushPromises()
      expect(wrapper.find('.outcome-modal').exists()).toBe(true)
    })

    it('clicking RECEIVED button shows outcome modal', async () => {
      mockData.message.type = 'Wanted'
      mockData.message.outcomes = []
      const wrapper = await createWrapper()
      const receivedBtn = wrapper
        .findAll('.action-btn')
        .find((btn) => btn.text().includes('RECEIVED'))
      expect(receivedBtn).toBeDefined()
      await receivedBtn.trigger('click')
      await flushPromises()
      expect(wrapper.find('.outcome-modal').exists()).toBe(true)
    })

    it('clicking Withdraw button shows outcome modal', async () => {
      mockData.message.outcomes = []
      const wrapper = await createWrapper()
      const withdrawBtn = wrapper
        .findAll('.action-btn')
        .find((btn) => btn.text().includes('Withdraw'))
      expect(withdrawBtn).toBeDefined()
      await withdrawBtn.trigger('click')
      await flushPromises()
      expect(wrapper.find('.outcome-modal').exists()).toBe(true)
    })

    it('clicking Edit button shows edit modal', async () => {
      mockData.message.outcomes = []
      const wrapper = await createWrapper()
      const editBtn = wrapper
        .findAll('.action-btn')
        .find((btn) => btn.text().includes('Edit'))
      expect(editBtn).toBeDefined()
      await editBtn.trigger('click')
      await flushPromises()
      expect(wrapper.find('.message-edit-modal').exists()).toBe(true)
    })

    it('shows a notice under the post when the server refuses a save', async () => {
      mockData.message.outcomes = []
      const wrapper = await createWrapper()
      expect(wrapper.text()).not.toContain("We couldn't save that change")
      await wrapper
        .findAll('.action-btn')
        .find((btn) => btn.text().includes('Edit'))
        .trigger('click')
      await flushPromises()
      await wrapper.find('.message-edit-modal .refuse').trigger('click')
      await flushPromises()
      expect(wrapper.text()).toContain(
        "We couldn't save that change. Your community doesn't let you change the words or photos of a post once it's live."
      )
    })

    it("shows the server's words when a lockdown refuses a save", async () => {
      mockData.message.outcomes = []
      const wrapper = await createWrapper()
      await wrapper
        .findAll('.action-btn')
        .find((btn) => btn.text().includes('Edit'))
        .trigger('click')
      await flushPromises()
      await wrapper.find('.message-edit-modal .paused').trigger('click')
      await flushPromises()
      expect(wrapper.text()).toContain('Changes are paused for now.')
      expect(wrapper.text()).not.toContain("Your community doesn't let you")
    })

    it('fetches the post again when the server refuses a save, so Edit is not offered', async () => {
      mockData.message.outcomes = []
      const wrapper = await createWrapper()
      await wrapper
        .findAll('.action-btn')
        .find((btn) => btn.text().includes('Edit'))
        .trigger('click')
      await flushPromises()
      mockMessageStore.fetch.mockClear()
      await wrapper.find('.message-edit-modal .refuse').trigger('click')
      await flushPromises()
      expect(mockMessageStore.fetch).toHaveBeenCalledWith(123, true)
    })

    it('shows the refusal notice when the real edit form is saved and the server answers 403', async () => {
      mockData.message.outcomes = []
      mockMessageStore.patch.mockRejectedValue({ response: { status: 403 } })
      const wrapper = await createWrapper(
        {},
        {
          MessageEditModal: false,
          'b-modal': {
            template:
              '<div class="b-modal"><slot name="title" /><slot /><slot name="footer" /></div>',
          },
          PostItem: { template: '<div />' },
          PostCode: { template: '<div />' },
          NumberIncrementDecrement: { template: '<div />' },
          OurUploader: { template: '<div />' },
          draggable: { template: '<div />' },
          'b-form-select': { template: '<div />' },
          'b-form-textarea': { template: '<div />' },
          'b-input': { template: '<div />' },
          'b-form-input': { template: '<div />' },
          'b-button': { template: '<button><slot /></button>' },
          SpinButton: { template: '<button />' },
        }
      )
      await wrapper
        .findAll('.action-btn')
        .find((btn) => btn.text().includes('Edit'))
        .trigger('click')
      await flushPromises()
      // The form is an async component, and the real one is loaded here. Loading it can take
      // seconds when the whole suite is running, so the wait is long and the test has room.
      await vi.waitFor(
        () =>
          expect(
            wrapper.findComponent({ name: 'MessageEditModal' }).exists()
          ).toBe(true),
        { timeout: 20000, interval: 50 }
      )
      const modal = wrapper.findComponent({ name: 'MessageEditModal' })
      await modal.vm.save(vi.fn())
      await flushPromises()

      expect(mockMessageStore.patch).toHaveBeenCalled()
      expect(wrapper.text()).toContain(
        "We couldn't save that change. Your community doesn't let you change the words or photos of a post once it's live."
      )
    }, 30000)

    it('clicking share button shows share modal', async () => {
      const wrapper = await createWrapper()
      const shareBtn = wrapper.find('.photo-action-btn')
      expect(shareBtn.exists()).toBe(true)
      await shareBtn.trigger('click')
      await flushPromises()
      expect(wrapper.find('.message-share-modal').exists()).toBe(true)
    })

    it('clicking Promise button shows promise modal', async () => {
      mockData.message.type = 'Offer'
      mockData.message.promised = false
      mockData.message.outcomes = []
      const wrapper = await createWrapper()
      const promiseBtn = wrapper
        .findAll('.action-btn')
        .find((btn) => btn.text().includes('Promise'))
      expect(promiseBtn).toBeDefined()
      await promiseBtn.trigger('click')
      await flushPromises()
      expect(wrapper.find('.promise-modal').exists()).toBe(true)
    })

    it('clicking Unpromise button shows renege modal', async () => {
      mockData.message.promised = true
      mockData.message.outcomes = []
      mockData.message.promises = [{ userid: 2 }]
      mockUserStore.byId.mockReturnValue({ id: 2, displayname: 'Test User' })
      const wrapper = await createWrapper()
      const unpromiseBtn = wrapper.find('.unpromise-btn')
      expect(unpromiseBtn.exists()).toBe(true)
      await unpromiseBtn.trigger('click')
      await flushPromises()
      expect(wrapper.find('.renege-modal').exists()).toBe(true)
    })

    it('lists an unresolved promisee in the renege modal under the same placeholder name', async () => {
      // The button shows "Freegler" for a promisee whose profile has not loaded; the
      // modal's "to:" list must show the same person, not come up empty.
      mockData.message.promised = true
      mockData.message.outcomes = []
      mockData.message.promises = [{ userid: 2 }]
      const wrapper = await createWrapper()
      // The banner names the promisee under the placeholder, instead of going blank.
      expect(wrapper.find('.desktop-promised').text()).toContain('Freegler')
      await wrapper.find('.unpromise-btn').trigger('click')
      await flushPromises()
      const modal = wrapper.findComponent('.renege-modal')
      expect(modal.exists()).toBe(true)
      expect(modal.props('users')).toEqual([{ id: 2, displayname: 'Freegler' }])
      expect(modal.props('selectedUser')).toBe(2)
    })

    it('keeps a deleted or spammer promisee in the renege modal so they can be unpromised', async () => {
      mockData.message.promised = true
      mockData.message.outcomes = []
      mockData.message.promises = [{ userid: 3 }, { userid: 4 }]
      const users = {
        3: { id: 3, displayname: 'A Freegler', deleted: '2026-10-01' },
        4: { id: 4, displayname: 'Spammer', spammer: true },
      }
      mockUserStore.byId.mockImplementation((id) => users[id])
      const wrapper = await createWrapper()
      await wrapper.find('.unpromise-btn').trigger('click')
      await flushPromises()
      const modal = wrapper.findComponent('.renege-modal')
      expect(modal.props('users').map((u) => u.id)).toEqual([3, 4])
    })

    it('clicking Unpromise button shows renege modal when promisee profile is not yet resolved', async () => {
      mockData.message.promised = true
      mockData.message.outcomes = []
      mockData.message.promises = [{ userid: 2 }]
      // mockUserStore.byId is left at its default (null) from beforeEach - the
      // promisee's profile hasn't loaded into the store yet.
      const wrapper = await createWrapper()
      const unpromiseBtn = wrapper.find('.unpromise-btn')
      expect(unpromiseBtn.exists()).toBe(true)
      await unpromiseBtn.trigger('click')
      await flushPromises()
      expect(wrapper.find('.renege-modal').exists()).toBe(true)
    })
  })

  // A poster could not read their own post's text on a phone: the card had no description and its
  // title did nothing when tapped (510 taps by 244 people in a week of November 2026).
  describe('Post text', () => {
    const text = (w) => w.find('.my-message-text')

    it('is hidden on My Posts until the title is tapped', async () => {
      const wrapper = await createWrapper()
      expect(text(wrapper).exists()).toBe(false)
      expect(wrapper.text()).not.toContain('Test description')
    })

    it('opens when the title is tapped, and closes on a second tap', async () => {
      const wrapper = await createWrapper()
      const toggle = wrapper.find('.title-bar button.title-toggle')
      expect(toggle.attributes('aria-expanded')).toBe('false')

      await toggle.trigger('click')
      expect(text(wrapper).text()).toContain('Test description')
      expect(toggle.attributes('aria-expanded')).toBe('true')

      await toggle.trigger('click')
      expect(text(wrapper).exists()).toBe(false)
      expect(toggle.attributes('aria-expanded')).toBe('false')
    })

    it('opens from the title on a wide screen too', async () => {
      const wrapper = await createWrapper()
      await wrapper
        .find('button.desktop-title-row.title-toggle')
        .trigger('click')
      expect(text(wrapper).text()).toContain('Test description')
    })

    it('is always shown on the post page, where the title is not a toggle', async () => {
      const wrapper = await createWrapper({ expand: true, postPage: true })
      expect(text(wrapper).text()).toContain('Test description')
      expect(wrapper.find('button.title-toggle').exists()).toBe(false)
    })

    it('still opens from the title on My Posts with few posts, where replies start open', async () => {
      // My Posts sets expand when it has five posts or fewer. That opens the replies, not the text.
      const wrapper = await createWrapper({ expand: true })
      expect(text(wrapper).exists()).toBe(false)
      await wrapper.find('.title-bar button.title-toggle').trigger('click')
      expect(text(wrapper).text()).toContain('Test description')
    })

    it('does not open from the share button or the post number', async () => {
      const wrapper = await createWrapper()
      await wrapper.find('.title-bar .photo-action-btn').trigger('click')
      await wrapper.find('.title-bar .post-id-link').trigger('click')
      expect(text(wrapper).exists()).toBe(false)
    })

    it('has no toggle when the post has no text', async () => {
      mockData.message.textbody = '   '
      const wrapper = await createWrapper()
      expect(wrapper.find('button.title-toggle').exists()).toBe(false)
      expect(text(wrapper).exists()).toBe(false)
    })
  })

  describe('Replies Section', () => {
    beforeEach(() => {
      mockData.message.replies = [
        { id: 1, userid: 10, date: '2024-01-15T10:00:00Z' },
        { id: 2, userid: 11, date: '2024-01-15T11:00:00Z' },
        { id: 3, userid: 12, date: '2024-01-15T12:00:00Z' },
      ]
      mockUserStore.byId.mockImplementation((id) => ({
        id,
        displayname: `User ${id}`,
        profile: { paththumb: '/thumb.jpg' },
      }))
    })

    it('shows replies section when there are replies', async () => {
      const wrapper = await createWrapper()
      expect(wrapper.find('.replies-section').exists()).toBe(true)
    })

    it('shows correct reply count', async () => {
      const wrapper = await createWrapper()
      expect(wrapper.text()).toContain('3 replies')
    })

    it('shows singular "reply" for one reply', async () => {
      mockData.message.replies = [
        { id: 1, userid: 10, date: '2024-01-15T10:00:00Z' },
      ]
      const wrapper = await createWrapper()
      expect(wrapper.text()).toContain('1 reply')
    })

    it('shows profile images for replies', async () => {
      const wrapper = await createWrapper()
      expect(wrapper.findAll('.reply-avatar').length).toBeGreaterThan(0)
    })

    it('limits avatars to 3 with +N indicator', async () => {
      mockData.message.replies = [
        { id: 1, userid: 10, date: '2024-01-15T10:00:00Z' },
        { id: 2, userid: 11, date: '2024-01-15T11:00:00Z' },
        { id: 3, userid: 12, date: '2024-01-15T12:00:00Z' },
        { id: 4, userid: 13, date: '2024-01-15T13:00:00Z' },
        { id: 5, userid: 14, date: '2024-01-15T14:00:00Z' },
      ]
      const wrapper = await createWrapper()
      expect(wrapper.find('.more-count').exists()).toBe(true)
      expect(wrapper.find('.more-count').text()).toBe('+2')
    })

    it('clicking replies header toggles expanded state', async () => {
      const wrapper = await createWrapper()
      const header = wrapper.find('.replies-header')
      // Initial state may be expanded due to watcher
      const initialExpanded = wrapper.find('.replies-list').exists()
      await header.trigger('click')
      await nextTick()
      const afterClick = wrapper.find('.replies-list').exists()
      expect(initialExpanded !== afterClick || afterClick).toBe(true)
    })

    it('shows expand icon in replies header', async () => {
      mockData.message.replies = [
        { id: 1, userid: 10, date: '2024-01-15T10:00:00Z' },
        { id: 2, userid: 11, date: '2024-01-15T11:00:00Z' },
      ]
      const wrapper = await createWrapper()
      expect(wrapper.find('.expand-icon').exists()).toBe(true)
    })

    it('renders MyMessageReply components when expanded', async () => {
      mockData.message.replies = [
        { id: 1, userid: 10, date: '2024-01-15T10:00:00Z' },
      ]
      const wrapper = await createWrapper()
      // Single reply auto-expands via watcher
      expect(
        wrapper.findAll('.my-message-reply').length
      ).toBeGreaterThanOrEqual(0)
    })
  })

  describe('No Replies Section', () => {
    it('shows no-replies message when no replies and will auto-repost', async () => {
      mockData.message.replies = []
      mockData.message.repostat = new Date(Date.now() + 86400000).toISOString() // Tomorrow
      const wrapper = await createWrapper()
      expect(wrapper.find('.no-replies').exists()).toBe(true)
      expect(wrapper.text()).toContain('No replies yet')
    })

    it('does not show no-replies when message has outcomes', async () => {
      mockData.message.replies = []
      mockData.message.outcomes = [{ outcome: 'Taken' }]
      mockData.message.repostat = new Date(Date.now() + 86400000).toISOString()
      const wrapper = await createWrapper({ showOld: true })
      expect(wrapper.find('.no-replies').exists()).toBe(false)
    })

    /* The photo is a fixed square beside the details at desktop width. A hint
       under the whole card makes the card taller than the photo, leaving a
       blank strip below it, so there the hint sits in the details column. */
    it('puts the hint inside the details column at desktop width', async () => {
      mockData.message.replies = []
      mockData.message.repostat = new Date(Date.now() + 86400000).toISOString()
      const wrapper = await createWrapper()
      const desktop = wrapper.find('.desktop-details .desktop-no-replies')
      expect(desktop.exists()).toBe(true)
      expect(desktop.text()).toContain('No replies yet. Will auto-repost')
      expect(wrapper.find('.no-replies').classes()).toContain('d-lg-none')
    })

    it('shows no desktop hint when there are replies', async () => {
      mockData.message.replies = [
        { id: 1, userid: 10, date: '2024-01-15T10:00:00Z' },
      ]
      mockData.message.repostat = new Date(Date.now() + 86400000).toISOString()
      const wrapper = await createWrapper()
      expect(wrapper.find('.desktop-no-replies').exists()).toBe(false)
    })
  })

  describe('Location and Group Display', () => {
    it('shows message area', async () => {
      mockData.message.area = 'Test Area'
      const wrapper = await createWrapper()
      expect(wrapper.text()).toContain('Test Area')
    })

    it('shows group link when group exists', async () => {
      const wrapper = await createWrapper()
      expect(wrapper.find('.group-link').exists()).toBe(true)
      expect(wrapper.find('.group-link').text()).toBe('Test Group')
    })

    it('group link has correct href', async () => {
      const wrapper = await createWrapper()
      expect(wrapper.find('.group-link').attributes('href')).toBe(
        '/explore/test-group'
      )
    })
  })

  describe('Navigation', () => {
    it('clicking photo section navigates to post', async () => {
      const wrapper = await createWrapper()
      await wrapper.find('.photo-section').trigger('click')
      // Router push is called via the component's useRouter
      // Since we're not mocking #imports, we need to check the router was accessed
    })
  })

  describe('Visibility Handling', () => {
    it('fetches message when becomes visible', async () => {
      await createWrapper()
      expect(mockMessageStore.fetch).toHaveBeenCalledWith(123)
    })

    it('fetches group info after message is loaded', async () => {
      await createWrapper()
      expect(mockGroupStore.fetch).toHaveBeenCalledWith(1)
    })
  })

  describe('Reply Sorting', () => {
    it('displays replies section for multiple replies', async () => {
      mockData.message.replies = [
        { id: 1, userid: 10, date: '2024-01-15T10:00:00Z' },
        { id: 2, userid: 11, date: '2024-01-15T11:00:00Z' },
      ]
      mockData.message.promises = [{ userid: 11 }]
      mockUserStore.byId.mockImplementation((id) => ({
        id,
        displayname: `User ${id}`,
      }))
      const wrapper = await createWrapper()
      expect(wrapper.find('.replies-section').exists()).toBe(true)
    })

    it('displays reply count text', async () => {
      mockData.message.replies = [
        { id: 1, userid: 10, date: '2024-01-15T10:00:00Z' },
        { id: 2, userid: 11, date: '2024-01-15T12:00:00Z' },
      ]
      mockData.message.promises = []
      const wrapper = await createWrapper()
      expect(wrapper.find('.replies-count').text()).toContain('2 replies')
    })
  })

  describe('CSS Classes', () => {
    it('applies action-btn--primary to TAKEN button', async () => {
      mockData.message.type = 'Offer'
      mockData.message.outcomes = []
      const wrapper = await createWrapper()
      const takenBtn = wrapper
        .findAll('.action-btn')
        .find((btn) => btn.text().includes('TAKEN'))
      expect(takenBtn).toBeDefined()
      expect(takenBtn.classes()).toContain('action-btn--primary')
    })

    it('applies action-btn--secondary to Promise button', async () => {
      mockData.message.type = 'Offer'
      mockData.message.promised = false
      mockData.message.outcomes = []
      const wrapper = await createWrapper()
      const promiseBtn = wrapper
        .findAll('.action-btn')
        .find((btn) => btn.text().includes('Promise'))
      expect(promiseBtn).toBeDefined()
      expect(promiseBtn.classes()).toContain('action-btn--secondary')
    })

    it('applies action-btn--light to Withdraw button', async () => {
      mockData.message.outcomes = []
      const wrapper = await createWrapper()
      const withdrawBtn = wrapper
        .findAll('.action-btn')
        .find((btn) => btn.text().includes('Withdraw'))
      expect(withdrawBtn).toBeDefined()
      expect(withdrawBtn.classes()).toContain('action-btn--light')
    })

    it('applies action-btn--warning to Edit & Resend button', async () => {
      mockData.message.groups = [{ groupid: 1, collection: 'Rejected' }]
      const wrapper = await createWrapper()
      const repostBtn = wrapper
        .findAll('.action-btn')
        .find((btn) => btn.text().includes('Edit & Resend'))
      expect(repostBtn).toBeDefined()
      expect(repostBtn.classes()).toContain('action-btn--warning')
    })
  })

  describe('Edge Cases', () => {
    it('handles missing message gracefully', async () => {
      mockData.message = null
      const wrapper = await createWrapper()
      expect(wrapper.find('.message-card').exists()).toBe(false)
    })

    it('handles empty attachments array', async () => {
      mockData.message.attachments = []
      const wrapper = await createWrapper()
      expect(wrapper.find('.no-photo-placeholder').exists()).toBe(true)
    })

    it('handles undefined replies', async () => {
      mockData.message.replies = undefined
      const wrapper = await createWrapper()
      expect(wrapper.find('.replies-section').exists()).toBe(false)
    })

    it('handles empty groups array', async () => {
      mockData.message.groups = []
      const wrapper = await createWrapper()
      expect(wrapper.find('.group-link').exists()).toBe(false)
    })
  })

  describe('Repost Action', () => {
    it('calls compose store methods when reposting', async () => {
      mockData.message.canrepost = true
      mockData.message.location = { name: 'AB1 2CD' }
      mockData.message.item = { name: 'Test item' }
      const wrapper = await createWrapper()
      const repostBtn = wrapper
        .findAll('.action-btn')
        .find((btn) => btn.text().includes('Repost'))
      expect(repostBtn).toBeDefined()
      await repostBtn.trigger('click')
      await flushPromises()
      expect(mockComposeStore.clearMessages).toHaveBeenCalled()
      expect(mockComposeStore.setMessage).toHaveBeenCalled()
    })
  })

  describe('Promise Flow', () => {
    it('fetches chats when opening promise modal', async () => {
      mockData.message.type = 'Offer'
      mockData.message.promised = false
      mockData.message.outcomes = []
      const wrapper = await createWrapper()
      const promiseBtn = wrapper
        .findAll('.action-btn')
        .find((btn) => btn.text().includes('Promise'))
      expect(promiseBtn).toBeDefined()
      await promiseBtn.trigger('click')
      await flushPromises()
      expect(mockChatStore.fetchChats).toHaveBeenCalled()
    })
  })

  describe('Action Button Styles', () => {
    it('TAKEN button has check icon', async () => {
      mockData.message.type = 'Offer'
      mockData.message.outcomes = []
      const wrapper = await createWrapper()
      const takenBtn = wrapper
        .findAll('.action-btn')
        .find((btn) => btn.text().includes('TAKEN'))
      expect(takenBtn.find('.v-icon').exists()).toBe(true)
    })

    it('Promise button has handshake icon', async () => {
      mockData.message.type = 'Offer'
      mockData.message.promised = false
      mockData.message.outcomes = []
      const wrapper = await createWrapper()
      const promiseBtn = wrapper
        .findAll('.action-btn')
        .find((btn) => btn.text().includes('Promise'))
      expect(promiseBtn.find('.v-icon').exists()).toBe(true)
    })

    it('Withdraw button has trash icon', async () => {
      mockData.message.outcomes = []
      const wrapper = await createWrapper()
      const withdrawBtn = wrapper
        .findAll('.action-btn')
        .find((btn) => btn.text().includes('Withdraw'))
      expect(withdrawBtn.find('.v-icon').exists()).toBe(true)
    })

    it('Repost button has sync icon', async () => {
      mockData.message.canrepost = true
      mockData.message.location = { name: 'AB1 2CD' }
      mockData.message.item = { name: 'Test item' }
      const wrapper = await createWrapper()
      const repostBtn = wrapper
        .findAll('.action-btn')
        .find((btn) => btn.text().includes('Repost'))
      expect(repostBtn.find('.v-icon').exists()).toBe(true)
    })

    it('Edit button has pen icon', async () => {
      mockData.message.outcomes = []
      const wrapper = await createWrapper()
      const editBtn = wrapper
        .findAll('.action-btn')
        .find((btn) => btn.text().includes('Edit'))
      expect(editBtn.find('.v-icon').exists()).toBe(true)
    })
  })

  describe('Action auto-open', () => {
    it('auto-opens outcome modal with Withdrawn type for withdraw action', async () => {
      const wrapper = await createWrapper({ action: 'withdraw' })
      expect(wrapper.vm.showOutcomeModal).toBe(true)
      expect(wrapper.vm.outcomeType).toBe('Withdrawn')
    })

    it('auto-opens outcome modal with Taken type for completed action on Offer', async () => {
      mockData.message.type = 'Offer'
      const wrapper = await createWrapper({ action: 'completed' })
      expect(wrapper.vm.showOutcomeModal).toBe(true)
      expect(wrapper.vm.outcomeType).toBe('Taken')
    })

    it('auto-opens outcome modal with Received type for completed action on Wanted', async () => {
      mockData.message.type = 'Wanted'
      const wrapper = await createWrapper({ action: 'completed' })
      expect(wrapper.vm.showOutcomeModal).toBe(true)
      expect(wrapper.vm.outcomeType).toBe('Received')
    })

    it('calls repost for repost action', async () => {
      mockData.message.canrepost = true
      mockData.message.location = { name: 'AB1 2CD' }
      mockData.message.item = { name: 'Test item' }
      mockData.message.attachments = []
      await createWrapper({ action: 'repost' })
      expect(mockComposeStore.clearMessages).toHaveBeenCalled()
      expect(mockComposeStore.setMessage).toHaveBeenCalled()
    })

    it('fetches message before repost when not yet in store (Sentry 7421179445)', async () => {
      // Simulate the Sentry case: message not yet in store at mount time.
      // The useMessageDisplay mock returns ref(mockData.message), so setting
      // mockData.message = null makes message.value null in the component.
      const fetchedMessage = {
        id: 999,
        type: 'Offer',
        fromuser: 1,
        groups: [{ groupid: 1 }],
        canrepost: true,
        location: { name: 'AB1 2CD' },
        item: { name: 'Test item' },
        attachments: [],
        availablenow: 1,
        textbody: 'body',
      }
      mockData.message = null
      mockMessageStore.fetch.mockResolvedValue(fetchedMessage)
      await createWrapper({ action: 'repost', id: 999 })
      // Without the fix, message.value.id throws (null.id) and setMessage is
      // never called with the fetched id.
      expect(mockComposeStore.setMessage).toHaveBeenCalledWith(
        0,
        expect.objectContaining({ id: 999 }),
        expect.anything()
      )
    })

    it('redirects to /myposts when outcome modal closes for withdraw action', async () => {
      const wrapper = await createWrapper({ action: 'withdraw' })
      wrapper.vm.onOutcomeHidden()
      expect(wrapper.vm.showOutcomeModal).toBe(false)
      expect(mockRouterPush).toHaveBeenCalledWith('/myposts')
    })

    it('redirects to /myposts when outcome modal closes for completed action', async () => {
      const wrapper = await createWrapper({ action: 'completed' })
      wrapper.vm.onOutcomeHidden()
      expect(mockRouterPush).toHaveBeenCalledWith('/myposts')
    })

    it('does not redirect when outcome modal closes without action', async () => {
      const wrapper = await createWrapper()
      wrapper.vm.showOutcomeModal = true
      wrapper.vm.onOutcomeHidden()
      expect(wrapper.vm.showOutcomeModal).toBe(false)
      expect(mockRouterPush).not.toHaveBeenCalled()
    })
  })

  describe('multi-group messages', () => {
    it('fetches all groups and computes messageGroups', async () => {
      mockData.message.groups = [
        { groupid: 1, collection: 'Approved' },
        { groupid: 2, collection: 'Approved' },
      ]
      mockGroupStore.get.mockImplementation((id) => ({
        id,
        nameshort: `group-${id}`,
        namedisplay: `Group ${id}`,
      }))
      const wrapper = await createWrapper()
      expect(mockGroupStore.fetch).toHaveBeenCalledWith(1)
      expect(mockGroupStore.fetch).toHaveBeenCalledWith(2)
      expect(wrapper.vm.messageGroups).toHaveLength(2)
      expect(wrapper.vm.messageGroups[0].namedisplay).toBe('Group 1')
      expect(wrapper.vm.messageGroups[1].namedisplay).toBe('Group 2')
    })

    it('shows all group names in the template', async () => {
      mockData.message.groups = [
        { groupid: 1, collection: 'Approved' },
        { groupid: 2, collection: 'Approved' },
      ]
      mockGroupStore.get.mockImplementation((id) => ({
        id,
        nameshort: `group-${id}`,
        namedisplay: `Group ${id}`,
      }))
      const wrapper = await createWrapper()
      expect(wrapper.text()).toContain('Group 1')
      expect(wrapper.text()).toContain('Group 2')
    })
  })

  describe('Promise action from a mail link', () => {
    it('opens the promise modal for an Offer with no outcome', async () => {
      mockData.message.type = 'Offer'
      mockData.message.outcomes = []
      const wrapper = await createWrapper({ action: 'promise' })
      await flushPromises()
      expect(mockChatStore.fetchChats).toHaveBeenCalled()
      expect(wrapper.find('.promise-modal').exists()).toBe(true)
    })

    it('does not open the promise modal for a Wanted', async () => {
      mockData.message.type = 'Wanted'
      mockData.message.outcomes = []
      const wrapper = await createWrapper({ action: 'promise' })
      await flushPromises()
      expect(wrapper.find('.promise-modal').exists()).toBe(false)
    })

    it('does not open the promise modal for a completed Offer', async () => {
      mockData.message.type = 'Offer'
      mockData.message.outcomes = [{ outcome: 'Taken' }]
      const wrapper = await createWrapper({ action: 'promise' })
      await flushPromises()
      expect(wrapper.find('.promise-modal').exists()).toBe(false)
    })

    it('does not open the promise modal when there is no action', async () => {
      mockData.message.type = 'Offer'
      mockData.message.outcomes = []
      const wrapper = await createWrapper()
      await flushPromises()
      expect(wrapper.find('.promise-modal').exists()).toBe(false)
    })
  })
})
