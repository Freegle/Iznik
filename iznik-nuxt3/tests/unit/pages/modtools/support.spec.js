import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { createPinia, setActivePinia } from 'pinia'
import { ref } from 'vue'
import SupportPage from '~/modtools/pages/support/[[id]].vue'
import { useLockdownStore } from '~/stores/lockdown'

const mockForumCount = vi.fn()
vi.mock('~/api', () => ({
  default: () => ({ forumreply: { count: mockForumCount } }),
}))

// Mock stores
const mockChatStore = {
  list: [],
  clear: vi.fn(),
}

vi.mock('~/stores/chat', () => ({
  useChatStore: () => mockChatStore,
}))

const mockMessageStore = {
  list: {},
  all: [],
  clear: vi.fn(),
  clearContext: vi.fn(),
  fetchMT: vi.fn().mockResolvedValue(null),
  searchMT: vi.fn().mockResolvedValue({}),
}

vi.mock('~/stores/message', () => ({
  useMessageStore: () => mockMessageStore,
}))

const mockSystemLogsStore = {
  clear: vi.fn(),
}

vi.mock('~/stores/systemlogs', () => ({
  useSystemLogsStore: () => mockSystemLogsStore,
}))

// Mock useMe composable
vi.mock('~/composables/useMe', () => ({
  useMe: () => ({
    supportOrAdmin: ref(true),
  }),
}))

// Mock route params
const mockRouteParams = ref({ id: undefined })
const mockRouteQuery = ref({})

vi.hoisted(() => {
  vi.resetModules()
})

vi.mock('#imports', async () => {
  const actual = await vi.importActual('#imports')
  return {
    ...actual,
    useRoute: () => ({
      params: mockRouteParams.value,
      query: mockRouteQuery.value,
      path: '/',
      name: 'modtools-support',
      fullPath: '/',
      matched: [],
      redirectedFrom: undefined,
      meta: {},
    }),
  }
})

globalThis.__testUseRoute = () => ({
  params: mockRouteParams.value,
  query: mockRouteQuery.value,
  path: '/',
  name: 'modtools-support',
  fullPath: '/',
  matched: [],
  redirectedFrom: undefined,
  meta: {},
})

describe('support/[[id]].vue page', () => {
  function mountComponent(pinia = createPinia()) {
    return mount(SupportPage, {
      global: {
        plugins: [pinia],
        stubs: {
          ModSupportFindUser: {
            template: '<div class="mod-support-find-user" />',
            props: ['id'],
          },
          ModSupportFindGroup: {
            template: '<div class="mod-support-find-group" />',
            methods: { loadCommunities: vi.fn() },
          },
          ModSupportListGroups: {
            template: '<div class="mod-support-list-groups" />',
            methods: { fetchCommunities: vi.fn() },
          },
          ModSupportContactGroup: {
            template: '<div class="mod-support-contact-group" />',
          },
          ModSupportAddGroup: {
            template: '<div class="mod-support-add-group" />',
          },
          ModSupportCheckVolunteers: {
            template: '<div class="mod-support-check-volunteers" />',
          },
          ModFindMessage: {
            template: '<div class="mod-find-message" />',
            props: ['messageTerm'],
            emits: ['searched', 'changed'],
          },
          ModMessage: {
            template: '<div class="mod-message" />',
            props: ['messageid', 'noactions'],
          },
          ModSystemLogs: {
            template: '<div class="mod-system-logs" />',
          },
          ModSupportEmailStats: {
            template: '<div class="mod-support-email-stats" />',
          },
          ModSupportIncomingEmail: {
            template: '<div class="mod-support-incoming-email" />',
          },
          ModIncomingEmailCharts: {
            template: '<div class="mod-incoming-email-charts" />',
          },
          ModSupportAIAssistant: {
            props: ['question'],
            template:
              '<div class="mod-support-ai-assistant">{{ question?.text }}</div>',
          },
          ModSupportConcernKeywords: {
            template: '<div class="mod-support-concern-keywords" />',
          },
          ModSupportForumReplies: {
            template:
              '<div class="mod-support-forum-replies" @click.stop="$emit(\'ask\', \'Why was it refused?\')" />',
            emits: ['count', 'ask'],
          },
          ModSupportLockdown: {
            template: '<div class="mod-support-lockdown" />',
          },
          NoticeMessage: {
            template: '<div class="notice-message"><slot /></div>',
            props: ['variant'],
          },
          ExternalLink: {
            template: '<a :href="href"><slot /></a>',
            props: ['href'],
          },
          'b-tabs': {
            template: '<div class="b-tabs"><slot /></div>',
            props: ['modelValue', 'contentClass', 'card'],
          },
          'b-tab': {
            template:
              '<div class="b-tab" @click="$emit(\'click\')"><slot /><slot name="title" /></div>',
            emits: ['click'],
          },
          'b-badge': {
            template: '<span class="b-badge"><slot /></span>',
            props: ['variant'],
          },
        },
      },
    })
  }

  beforeEach(() => {
    vi.clearAllMocks()
    mockForumCount.mockResolvedValue({ pending: 0 })
    setActivePinia(createPinia())
    mockRouteParams.value = { id: undefined }
    mockRouteQuery.value = {}
    mockMessageStore.all = []
  })

  describe('rendering', () => {
    it('renders the page when user has support access', () => {
      const wrapper = mountComponent()
      expect(wrapper.find('.b-tabs').exists()).toBe(true)
    })

    it('renders user tab component', () => {
      const wrapper = mountComponent()
      expect(wrapper.find('.mod-support-find-user').exists()).toBe(true)
    })

    // plans/active/2026-09-27-lockdown-switch.md section 11.11: the Lockdown
    // tab is red and sits just before the Cases tab.
    it('renders the Lockdown tab component', () => {
      const wrapper = mountComponent()
      expect(wrapper.find('.mod-support-lockdown').exists()).toBe(true)
    })

    it('ends with the Lockdown tab: there is no Cases tab', () => {
      const wrapper = mountComponent()
      const titles = wrapper.findAll('.b-tab').map((t) => t.text())
      expect(titles[titles.length - 1]).toContain('Lockdown')
      expect(titles.some((t) => t.includes('Cases'))).toBe(false)
    })

    it('puts the Discourse tab after Spam and before Lockdown', () => {
      const wrapper = mountComponent()
      const titles = wrapper.findAll('.b-tab').map((t) => t.text())
      const spam = titles.findIndex((t) => t.includes('Spam'))
      const forum = titles.findIndex((t) => t.includes('Discourse'))
      const lockdown = titles.findIndex((t) => t.includes('Lockdown'))
      expect(forum).toBe(spam + 1)
      expect(lockdown).toBe(forum + 1)
    })

    it('mounts the forum replies only once the tab is opened', async () => {
      const wrapper = mountComponent()
      expect(wrapper.find('.mod-support-forum-replies').exists()).toBe(false)
      const tab = wrapper
        .findAll('.b-tab')
        .find((t) => t.text().includes('Discourse'))
      await tab.trigger('click')
      await flushPromises()
      expect(wrapper.find('.mod-support-forum-replies').exists()).toBe(true)
    })

    it('takes a question about a fault to the AI Support Helper', async () => {
      const wrapper = mountComponent()
      await wrapper
        .findAll('.b-tab')
        .find((t) => t.text().includes('Discourse'))
        .trigger('click')
      await flushPromises()
      expect(wrapper.find('.mod-support-ai-assistant').exists()).toBe(false)
      await wrapper.find('.mod-support-forum-replies').trigger('click')
      await flushPromises()
      expect(wrapper.find('.mod-support-ai-assistant').text()).toBe(
        'Why was it refused?'
      )
      expect(wrapper.vm.activeTab).toBe(3)
    })

    it('shows the number waiting on the tab title', async () => {
      mockForumCount.mockResolvedValue({ pending: 3 })
      const wrapper = mountComponent()
      await flushPromises()
      expect(mockForumCount).toHaveBeenCalledTimes(1)
      expect(wrapper.find('[data-testid="forum-tab-count"]').text()).toBe('3')
    })

    it('shows no badge when nothing is waiting', async () => {
      const wrapper = mountComponent()
      await flushPromises()
      expect(wrapper.find('[data-testid="forum-tab-count"]').exists()).toBe(
        false
      )
    })

    it('shows no badge, and does not fail, when the count cannot be had', async () => {
      mockForumCount.mockRejectedValue(new Error('404'))
      const wrapper = mountComponent()
      await flushPromises()
      expect(wrapper.find('.b-tabs').exists()).toBe(true)
      expect(wrapper.find('[data-testid="forum-tab-count"]').exists()).toBe(
        false
      )
    })

    it('renders the Lockdown tab title in red', () => {
      const wrapper = mountComponent()
      const titles = wrapper.findAll('.b-tab').map((t) => t.text())
      expect(titles[0]).not.toContain('Lockdown')
      const lockdownTitle = wrapper.find('[data-testid="lockdown-tab-title"]')
      expect(lockdownTitle.exists()).toBe(true)
      expect(lockdownTitle.classes()).toContain('text-danger')
    })
  })

  describe('initial state', () => {
    it('clears stores on created', async () => {
      mountComponent()
      await flushPromises()
      expect(mockMessageStore.clear).toHaveBeenCalled()
    })

    it('parses id from route params', () => {
      mockRouteParams.value = { id: '123' }
      const wrapper = mountComponent()
      expect(wrapper.vm.id).toBe(123)
    })
  })

  describe('computed properties', () => {
    it('messages returns all from message store', () => {
      mockMessageStore.all = [{ id: 1 }, { id: 2 }]
      const wrapper = mountComponent()
      expect(wrapper.vm.messages).toHaveLength(2)
    })
  })

  describe('methods', () => {
    it('changedMessageTerm updates messageTerm', () => {
      const wrapper = mountComponent()
      wrapper.vm.changedMessageTerm('  test term  ')
      expect(wrapper.vm.messageTerm).toBe('test term')
    })

    it('searchedMessage calls clearContext and clear', async () => {
      const wrapper = mountComponent()
      wrapper.vm.messageTerm = '12345'
      await wrapper.vm.searchedMessage()
      expect(mockMessageStore.clearContext).toHaveBeenCalled()
      expect(mockMessageStore.clear).toHaveBeenCalled()
    })

    it('searchedMessage calls searchById for numeric term', async () => {
      const wrapper = mountComponent()
      wrapper.vm.messageTerm = '12345'
      await wrapper.vm.searchedMessage()
      expect(mockMessageStore.fetchMT).toHaveBeenCalledWith(
        { id: '12345' },
        false
      )
    })

    it('searchedMessage calls searchById for #id term', async () => {
      const wrapper = mountComponent()
      wrapper.vm.messageTerm = '#12345'
      await wrapper.vm.searchedMessage()
      expect(mockMessageStore.fetchMT).toHaveBeenCalledWith(
        { id: '12345' },
        false
      )
    })

    it('searchedMessage calls searchBySubject for text term', async () => {
      const wrapper = mountComponent()
      wrapper.vm.messageTerm = 'test subject'
      await wrapper.vm.searchedMessage()
      expect(mockMessageStore.searchMT).toHaveBeenCalledWith({
        term: 'test subject',
        groupid: undefined,
      })
    })

    it('onAIAssistantTab sets showAIAssistant', () => {
      const wrapper = mountComponent()
      wrapper.vm.onAIAssistantTab()
      expect(wrapper.vm.showAIAssistant).toBe(true)
    })
  })

  describe('tab query parameter handling', () => {
    it('sets activeTab from query param', async () => {
      mockRouteQuery.value = { tab: 'community' }
      const wrapper = mountComponent()
      await wrapper.vm.$nextTick()
      await flushPromises()
      expect(wrapper.vm.activeTab).toBe(1)
    })

    it('sets activeTab to 6 for the lockdown tab', async () => {
      mockRouteQuery.value = { tab: 'lockdown' }
      const wrapper = mountComponent()
      await wrapper.vm.$nextTick()
      await flushPromises()
      expect(wrapper.vm.activeTab).toBe(6)
    })

    it('sets activeTab to 5 and mounts the forum replies for the forum tab', async () => {
      mockRouteQuery.value = { tab: 'forum' }
      const wrapper = mountComponent()
      await wrapper.vm.$nextTick()
      await flushPromises()
      expect(wrapper.vm.activeTab).toBe(5)
      expect(wrapper.find('.mod-support-forum-replies').exists()).toBe(true)
    })

    it('sets activeTab to 5 and mounts the forum replies for the discourse tab, its name now', async () => {
      mockRouteQuery.value = { tab: 'discourse' }
      const wrapper = mountComponent()
      await wrapper.vm.$nextTick()
      await flushPromises()
      expect(wrapper.vm.activeTab).toBe(5)
      expect(wrapper.find('.mod-support-forum-replies').exists()).toBe(true)
    })
  })

  // Support cases are gone: there is no Cases tab, and no count moves the page off User.
  describe('no cases tab', () => {
    afterEach(() => {
      delete globalThis.__mockAuthStore
    })

    it('has no Cases tab, and ?tab=cases opens on User', async () => {
      mockRouteQuery.value = { tab: 'cases' }
      const wrapper = mountComponent()
      await flushPromises()
      expect(wrapper.find('[data-testid="cases-tab-title"]').exists()).toBe(
        false
      )
      expect(wrapper.vm.activeTab).toBe(0)
    })

    it('stays on User whatever work counts the session carries', () => {
      globalThis.__mockAuthStore = { work: { supportcases: 2 } }
      const pinia = createPinia()
      setActivePinia(pinia)
      const wrapper = mountComponent(pinia)
      expect(wrapper.vm.activeTab).toBe(0)
    })
  })

  // A bookmarked or shared /support link with no ?tab must keep opening on
  // User, same as before the Lockdown tab existed - it only jumps the
  // default when there's actually an incident to react to (or the link asks
  // for it explicitly, covered above).
  describe('default tab', () => {
    it('defaults to the User tab when no lockdown is active and no tab query param is set', () => {
      const wrapper = mountComponent()
      expect(wrapper.vm.activeTab).toBe(0)
    })

    it('defaults to the Lockdown tab when a lockdown is active', () => {
      const pinia = createPinia()
      setActivePinia(pinia)
      useLockdownStore().active = true
      const wrapper = mountComponent(pinia)
      expect(wrapper.vm.activeTab).toBe(6)
    })
  })
})
