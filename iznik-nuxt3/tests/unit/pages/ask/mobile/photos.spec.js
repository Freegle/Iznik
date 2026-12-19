import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { ref } from 'vue'

import PhotosPage from '~/pages/ask/mobile/photos.vue'

// ── Store mocks ───────────────────────────────────────────────────────────────

const mockRouterPush = vi.fn()
// useRouter is auto-imported (#imports); the test harness resolves it via the
// globalThis.__testUseRouter hook (see tests/unit/setup.ts), so override that.
globalThis.__testUseRouter = () => ({
  push: mockRouterPush,
  currentRoute: { value: { path: '/ask/mobile/photos' } },
})

const mockComposeAdd = vi.fn().mockReturnValue(42)
const mockSetType = vi.fn()
const mockSetAttachments = vi.fn()
let mockComposeMessages = {}
let mockComposeAll = []
let mockComposeAttachments = []
const mockAttachmentsTick = ref(0)

vi.mock('~/stores/compose', () => ({
  useComposeStore: () => ({
    add: mockComposeAdd,
    setType: mockSetType,
    setAttachmentsForMessage: mockSetAttachments,
    get messages() {
      return mockComposeMessages
    },
    get all() {
      return mockComposeAll
    },
    // Reads the tick so a test can change the photos and have the page see it, as the store would.
    attachments: vi.fn(() => {
      mockAttachmentsTick.value
      return mockComposeAttachments
    }),
  }),
}))

function setPhotos(list) {
  mockComposeAttachments = list
  mockAttachmentsTick.value++
}

vi.mock('~/stores/auth', () => ({
  useAuthStore: () => ({ user: { id: 1 } }),
}))

vi.mock('~/stores/misc', () => ({
  useMiscStore: () => ({ stickyAdRendered: false }),
}))

// ── Component stubs ───────────────────────────────────────────────────────────

const PhotoUploaderStub = {
  name: 'PhotoUploader',
  template: '<div class="photo-uploader-stub" />',
  props: ['modelValue', 'type', 'recognise'],
  emits: ['update:modelValue', 'photo-processed', 'skip'],
}

function mountPage() {
  return mount(PhotosPage, {
    global: {
      stubs: {
        PhotoUploader: PhotoUploaderStub,
        'b-button': {
          template:
            '<button class="b-btn" @click="$emit(\'click\')"><slot /></button>',
          props: ['variant', 'size'],
          emits: ['click'],
        },
        'v-icon': { template: '<i />' },
      },
    },
  })
}

// ── Tests ─────────────────────────────────────────────────────────────────────

describe('pages/ask/mobile/photos.vue', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockComposeMessages = { 42: { id: 42, type: 'Wanted' } }
    mockComposeAll = []
    setPhotos([])
    mockComposeAdd.mockReturnValue(42)
  })

  it('mounts and renders the PhotoUploader', () => {
    const wrapper = mountPage()
    expect(wrapper.find('.photo-uploader-stub').exists()).toBe(true)
  })

  it('goes to the details step when the member skips', async () => {
    const wrapper = mountPage()
    wrapper.findComponent(PhotoUploaderStub).vm.$emit('skip')
    await flushPromises()
    expect(mockRouterPush).toHaveBeenCalledWith('/ask/mobile/details')
  })

  // A photo still uploading is in the list before it has an id. If Next is tappable then, leaving the
  // page unmounts the uploader and strands the photo as failed, and the details step counts it as a
  // real photo, so the description is not asked for. Next shows but stays disabled until uploads finish.
  describe('Next button upload gating', () => {
    it('does not show Next when there are no photos', () => {
      const wrapper = mountPage()
      expect(wrapper.find('.b-btn').exists()).toBe(false)
    })

    it('disables Next while a photo is still uploading', () => {
      setPhotos([{ tempId: 'temp-1', uploading: true, progress: 30 }])
      const wrapper = mountPage()
      const next = wrapper.find('.b-btn')
      expect(next.exists()).toBe(true)
      expect(next.attributes('disabled')).toBeDefined()
    })

    it('enables Next once every photo has finished uploading', () => {
      setPhotos([{ id: 1, ouruid: 'abc', uploading: false }])
      const wrapper = mountPage()
      expect(wrapper.find('.b-btn').attributes('disabled')).toBeUndefined()
    })
  })
})
