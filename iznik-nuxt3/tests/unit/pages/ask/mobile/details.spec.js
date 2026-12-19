import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { ref } from 'vue'

import DetailsPage from '~/pages/ask/mobile/details.vue'

// ── Store mocks ───────────────────────────────────────────────────────────────

const mockRouterPush = vi.fn()
const mockRouterReplace = vi.fn()
globalThis.__testUseRouter = () => ({
  push: mockRouterPush,
  replace: mockRouterReplace,
  currentRoute: { value: { path: '/ask/mobile/details' } },
})

const mockSetItem = vi.fn()
const mockSetDescription = vi.fn()
const mockSetAttachments = vi.fn()
const mockSetType = vi.fn()
const mockSetAiDeclined = vi.fn()
let mockMessage = { id: 42, type: 'Wanted', item: '', description: '' }
let mockAttachments = []
const mockTick = ref(0)

vi.mock('~/stores/compose', () => ({
  useComposeStore: () => ({
    setItem: mockSetItem,
    setDescription: mockSetDescription,
    setAttachmentsForMessage: mockSetAttachments,
    setType: mockSetType,
    setAiDeclined: mockSetAiDeclined,
    get messages() {
      return { 42: mockMessage }
    },
    get all() {
      return [{ id: 42, type: 'Wanted' }]
    },
    message: vi.fn(() => {
      mockTick.value
      return mockMessage
    }),
    attachments: vi.fn(() => {
      mockTick.value
      return mockAttachments
    }),
  }),
}))

vi.mock('~/stores/auth', () => ({
  useAuthStore: () => ({ user: { id: 1 } }),
}))

vi.mock('~/stores/misc', () => ({
  useMiscStore: () => ({ stickyAdRendered: false }),
}))

vi.mock('~/api', () => ({
  default: () => ({ message: { getIllustration: vi.fn() } }),
}))

function setState({ item = '', description = '', photos = [] }) {
  mockMessage = { id: 42, type: 'Wanted', item, description }
  mockAttachments = photos
  mockTick.value++
}

const REAL_PHOTO = { id: 1, paththumb: 'https://example.com/1.jpg' }
const AI_PHOTO = {
  id: 'ai-1',
  paththumb: 'https://example.com/ai.jpg',
  externalmods: { ai: true },
}

function mountPage() {
  return mount(DetailsPage, {
    global: {
      stubs: {
        'b-button': {
          template:
            '<button class="next" @click="$emit(\'click\')"><slot /></button>',
          emits: ['click'],
        },
        'b-form-input': {
          template: '<input />',
          props: ['modelValue', 'state'],
        },
        'b-form-textarea': {
          template: '<textarea id="description" />',
          props: ['modelValue', 'state'],
        },
        'v-icon': { template: '<i />' },
        OurUploadedImage: { template: '<img />' },
      },
    },
  })
}

async function pressNext(wrapper) {
  await wrapper.find('.next').trigger('click')
  await flushPromises()
}

describe('pages/ask/mobile/details.vue', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    setState({})
  })

  describe('item notes', () => {
    it('tells someone asking for a car seat what to ask', () => {
      setState({ item: 'Car seat' })
      const wrapper = mountPage()
      expect(wrapper.text()).toContain('Car seats')
      expect(wrapper.text()).toContain('Ask for the make, model and age')
    })

    it('shows no note for an ordinary item', () => {
      setState({ item: 'Kids bike for 8 year old' })
      const wrapper = mountPage()
      expect(wrapper.text()).not.toContain('childcarseats.org.uk')
    })
  })

  describe('description', () => {
    it('no description and no photo: the item name stands as the description and it goes on', async () => {
      setState({ item: 'Kids bike for 8 year old' })
      const wrapper = mountPage()
      await pressNext(wrapper)
      expect(mockSetDescription).toHaveBeenCalledWith({
        id: 42,
        description: 'Kids bike for 8 year old',
      })
      expect(mockRouterPush).toHaveBeenCalledWith('/ask/mobile/whereami')
      expect(wrapper.text()).not.toContain('Please add a description')
    })

    it('an AI picture alone still lets the item name stand', async () => {
      setState({ item: 'Kids bike', photos: [AI_PHOTO] })
      const wrapper = mountPage()
      await pressNext(wrapper)
      expect(mockSetDescription).toHaveBeenCalledWith({
        id: 42,
        description: 'Kids bike',
      })
      expect(mockRouterPush).toHaveBeenCalledWith('/ask/mobile/whereami')
    })

    it('a number as the description is replaced by the item name', async () => {
      setState({ item: 'Kids bike', description: '24' })
      const wrapper = mountPage()
      await pressNext(wrapper)
      expect(mockSetDescription).toHaveBeenCalledWith({
        id: 42,
        description: 'Kids bike',
      })
    })

    it('an item name under 3 characters still gets the prompt', async () => {
      setState({ item: 'TV' })
      const wrapper = mountPage()
      await pressNext(wrapper)
      expect(mockSetDescription).not.toHaveBeenCalled()
      expect(wrapper.text()).toContain('Please add a description')
      expect(mockRouterPush).not.toHaveBeenCalled()
    })

    it('an empty item name is refused', async () => {
      setState({ item: '' })
      const wrapper = mountPage()
      await pressNext(wrapper)
      expect(mockSetDescription).not.toHaveBeenCalled()
      expect(mockRouterPush).not.toHaveBeenCalled()
    })

    it('a real photo and no description goes on without using the item name', async () => {
      setState({ item: 'Kids bike', photos: [REAL_PHOTO] })
      const wrapper = mountPage()
      await pressNext(wrapper)
      expect(mockSetDescription).not.toHaveBeenCalled()
      expect(mockRouterPush).toHaveBeenCalledWith('/ask/mobile/whereami')
    })

    it('a description the member typed is kept', async () => {
      setState({ item: 'Kids bike', description: 'Any colour is fine' })
      const wrapper = mountPage()
      await pressNext(wrapper)
      expect(mockSetDescription).not.toHaveBeenCalled()
      expect(mockRouterPush).toHaveBeenCalledWith('/ask/mobile/whereami')
    })

    it('a 3 character description goes on', async () => {
      setState({ item: 'Kids bike', description: 'any' })
      const wrapper = mountPage()
      await pressNext(wrapper)
      expect(mockRouterPush).toHaveBeenCalledWith('/ask/mobile/whereami')
    })

    it('a short description goes on when there is a real photo', async () => {
      setState({ item: 'Kids bike', description: 'hi', photos: [REAL_PHOTO] })
      const wrapper = mountPage()
      await pressNext(wrapper)
      expect(mockRouterPush).toHaveBeenCalledWith('/ask/mobile/whereami')
    })

    it('a description goes on to the next step', async () => {
      setState({ item: 'Kids bike', description: 'Any colour is fine' })
      const wrapper = mountPage()
      await pressNext(wrapper)
      expect(mockRouterPush).toHaveBeenCalledWith('/ask/mobile/whereami')
    })
  })
})
