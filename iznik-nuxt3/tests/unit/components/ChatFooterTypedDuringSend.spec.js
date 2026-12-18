import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import ChatFooter from '~/components/ChatFooter.vue'

const { mockChatStore, mockMiscStore, mockChat, mockOtheruser, mockMe } =
  vi.hoisted(() => {
    const { ref } = require('vue')

    return {
      mockChatStore: {
        send: vi.fn().mockResolvedValue(),
        fetchChat: vi.fn().mockResolvedValue(),
        typing: vi.fn().mockResolvedValue(),
        fetchMessages: vi.fn().mockResolvedValue(),
        markRead: vi.fn().mockResolvedValue(),
        nudge: vi.fn().mockResolvedValue(),
      },
      mockMiscStore: {
        get: vi.fn().mockReturnValue(false),
        set: vi.fn(),
        lastTyping: null,
      },
      mockChat: ref({
        id: 123,
        chattype: 'User2User',
        otheruid: 456,
        user1: 456,
        group: { id: 789 },
      }),
      mockMe: ref({ id: 999, settings: { enterNewLine: false } }),
      mockOtheruser: ref({
        id: 456,
        displayname: 'Test User',
        spammer: false,
        deleted: false,
        info: { ratings: { Up: 5, Down: 0, Mine: null } },
        comments: [],
      }),
    }
  })

vi.mock('~/composables/useChat', () => {
  const { computed, ref } = require('vue')
  return {
    setupChat: vi.fn(() => ({
      chat: mockChat,
      otheruser: mockOtheruser,
      tooSoonToNudge: computed(() => false),
      chatStore: mockChatStore,
      chatmessages: computed(() => []),
      crowmilesaway: ref(0),
      milesstring: ref(''),
    })),
  }
})

vi.mock('~/stores/misc', () => ({ useMiscStore: () => mockMiscStore }))
vi.mock('~/stores/auth', () => ({
  useAuthStore: () => ({ user: { id: 999 } }),
}))
vi.mock('~/stores/address', () => ({
  useAddressStore: () => ({ fetch: vi.fn(), properties: {} }),
}))
vi.mock('~/stores/message', () => ({
  useMessageStore: () => ({ byId: vi.fn(), fetch: vi.fn() }),
}))
vi.mock('~/stores/chatdraft', () => ({
  useChatDraftStore: () => ({
    saveDraft: vi.fn(),
    getDraft: vi.fn(() => ''),
    clearDraft: vi.fn(),
  }),
}))
vi.mock('pinia', () => {
  const { ref } = require('vue')
  return { storeToRefs: () => ({ lastTyping: ref(null) }) }
})
vi.mock('~/composables/useMe', () => ({
  useMe: () => ({ me: mockMe, myid: 999 }),
}))
vi.mock('~/composables/useTwem', () => ({ untwem: vi.fn((m) => m) }))
vi.mock('~/composables/useThrottle', () => ({
  fetchOurOffers: vi.fn().mockResolvedValue([]),
}))
vi.mock('~/composables/useClientLog', () => ({ action: vi.fn() }))
vi.mock('floating-vue', () => ({
  Dropdown: {
    template: '<div class="dropdown"><slot /><slot name="popper" /></div>',
  },
}))
vi.mock('floating-vue/dist/style.css', () => ({}))
vi.mock('textarea-caret', () => ({
  default: vi.fn(() => ({ top: 0, left: 0 })),
}))

describe('ChatFooter while a message is being sent', () => {
  const spinStub = {
    template: '<button class="spin-button" @click="fire"><slot /></button>',
    emits: ['handle'],
    methods: {
      fire() {
        this.$emit('handle', () => {})
      },
    },
  }

  const stubs = {
    'b-button': { template: '<button><slot /></button>' },
    'b-form-textarea': {
      template:
        '<textarea :id="id" :value="modelValue" @input="$emit(\'update:modelValue\', $event.target.value)"></textarea>',
      props: ['id', 'modelValue'],
    },
    JumpingDots: { template: '<span />' },
    ChatNotice: { template: '<div class="chat-notice"><slot /></div>' },
    NoticeMessage: { template: '<div />' },
    'v-icon': { template: '<i />' },
    NudgeWarningModal: { template: '<div />' },
    AddressModal: { template: '<div />' },
    OurUploader: { template: '<div />' },
    SpinButton: spinStub,
  }

  async function mountFooter() {
    const wrapper = mount(ChatFooter, {
      props: { id: 123 },
      global: { stubs, directives: { 'b-tooltip': {} } },
    })
    await flushPromises()
    return wrapper
  }

  beforeEach(() => {
    vi.clearAllMocks()
    vi.spyOn(console, 'error').mockImplementation(() => {})
    for (const fn of Object.values(mockChatStore)) {
      fn.mockResolvedValue()
    }
  })

  afterEach(() => {
    vi.restoreAllMocks()
  })

  it('keeps what the member types after pressing Send, while the send is still going', async () => {
    let finishSend
    mockChatStore.send.mockImplementationOnce(
      () =>
        new Promise((resolve) => {
          finishSend = resolve
        })
    )
    const wrapper = await mountFooter()
    const box = wrapper.find('#chatmessage')

    await box.setValue('first message')
    await wrapper.find('button.send-button').trigger('click')
    await flushPromises()
    expect(mockChatStore.send).toHaveBeenCalledWith(123, 'first message')

    // The next thing is typed before the server has answered.
    await box.setValue('second message')

    finishSend()
    await flushPromises()

    expect(box.element.value).toBe('second message')
  })

  it('gives the text back when the send fails', async () => {
    mockChatStore.send.mockRejectedValueOnce(
      Object.assign(new Error('refused'), { response: { status: 403 } })
    )
    const wrapper = await mountFooter()
    const box = wrapper.find('#chatmessage')

    await box.setValue('first message')
    await wrapper.find('button.send-button').trigger('click')
    await flushPromises()

    expect(box.element.value).toBe('first message')
    expect(wrapper.find('.chat-notice').exists()).toBe(true)
  })
})
