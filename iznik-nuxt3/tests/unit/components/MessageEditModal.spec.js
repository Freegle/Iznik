import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { ref } from 'vue'
import MessageEditModal from '~/components/MessageEditModal.vue'

const mockMessageStore = {
  byId: vi.fn(() => ({
    id: 1,
    subject: 'Test Subject',
    textbody: 'Test description',
    type: 'Offer',
    availablenow: 1,
    deadline: null,
    location: { name: 'AB1 2CD' },
    item: { name: 'Test Item' },
    attachments: [],
    groups: [{ groupid: 1 }],
  })),
  patch: vi.fn().mockResolvedValue({}),
}

const mockComposeStore = {
  uploading: false,
}

const mockGroupStore = {
  get: vi.fn(() => ({
    id: 1,
    settings: {
      keywords: {
        offer: 'OFFER',
        wanted: 'WANTED',
      },
    },
  })),
}

const mockModal = ref(null)

vi.mock('~/stores/message', () => ({
  useMessageStore: () => mockMessageStore,
}))

vi.mock('~/stores/image', () => ({
  useImageStore: () => ({ post: vi.fn().mockResolvedValue({}) }),
}))

vi.mock('~/stores/misc', () => ({
  useMiscStore: () => ({ breakpoint: 'md' }),
}))

vi.mock('~/stores/compose', () => ({
  useComposeStore: () => mockComposeStore,
}))

vi.mock('~/stores/group', () => ({
  useGroupStore: () => mockGroupStore,
}))

vi.mock('~/composables/useOurModal', () => ({
  useOurModal: () => ({
    modal: mockModal,
    hide: vi.fn(),
  }),
}))

vi.mock('~/composables/useId', () => ({
  uid: (prefix) => `${prefix}test-123`,
}))

vi.mock('~/constants', () => ({
  MESSAGE_EXPIRE_TIME: 31,
}))

describe('MessageEditModal', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    mockMessageStore.byId.mockReturnValue({
      id: 1,
      subject: 'Test Subject',
      textbody: 'Test description',
      type: 'Offer',
      availablenow: 1,
      deadline: null,
      location: { name: 'AB1 2CD' },
      item: { name: 'Test Item' },
      attachments: [],
      groups: [{ groupid: 1 }],
    })
    mockComposeStore.uploading = false
  })

  function createWrapper(props = {}, { realPostPhoto = false } = {}) {
    return mount(MessageEditModal, {
      props: {
        id: 1,
        ...props,
      },
      global: {
        stubs: {
          'b-modal': {
            template:
              '<div class="b-modal"><slot name="title" /><slot /><slot name="footer" /></div>',
            props: ['scrollable', 'size', 'titleClass'],
            emits: ['hidden'],
          },
          NoticeMessage: {
            template: '<div class="notice-message"><slot /></div>',
            props: ['variant'],
          },
          ...(realPostPhoto
            ? {
                'v-icon': { template: '<span class="v-icon" />' },
                'b-img': { template: '<img class="b-img" />' },
                OurUploadedImage: { template: '<img class="our-image" />' },
              }
            : {}),
          PostPhoto: realPostPhoto
            ? false
            : {
                template:
                  '<div class="post-photo" @click="$emit(\'click\')" />',
                props: [
                  'id',
                  'path',
                  'paththumb',
                  'thumbnail',
                  'externaluid',
                  'ouruid',
                  'externalmods',
                  'primary',
                ],
                emits: ['remove', 'click'],
              },
          OurUploader: {
            template: '<div class="our-uploader" />',
            props: ['modelValue', 'type', 'multiple'],
          },
          PostItem: {
            template:
              '<div class="post-item"><input :value="edititem" @blur="$emit(\'update:edititem\', \'Updated Item\')" /></div>',
            props: ['id', 'type', 'edit', 'edititem'],
            emits: ['update:edititem'],
          },
          PostCode: {
            template: '<div class="post-code" />',
            props: ['label', 'find', 'size', 'value'],
            emits: ['selected', 'cleared'],
          },
          NumberIncrementDecrement: {
            template:
              '<div class="number-increment" :data-value="modelValue" />',
            props: ['modelValue', 'label', 'appendText', 'size', 'min'],
            emits: ['update:modelValue'],
          },
          'b-form-select': {
            template:
              '<select class="b-form-select" :value="modelValue" @change="$emit(\'update:modelValue\', $event.target.value)"><option v-for="opt in options" :key="opt.value" :value="opt.value">{{ opt.text }}</option></select>',
            props: ['id', 'modelValue', 'options', 'size'],
            emits: ['update:modelValue'],
          },
          'b-form-textarea': {
            template:
              '<textarea class="b-form-textarea" :value="modelValue" :placeholder="placeholder" @input="$emit(\'update:modelValue\', $event.target.value)" />',
            props: ['modelValue', 'placeholder', 'rows', 'state'],
            emits: ['update:modelValue'],
          },
          'b-input': {
            template:
              '<input class="b-input" :value="modelValue" type="date" @input="$emit(\'update:modelValue\', $event.target.value)" />',
            props: ['id', 'modelValue', 'type', 'min', 'max'],
            emits: ['update:modelValue'],
          },
          'b-form-input': {
            template:
              '<input class="b-form-input" :value="modelValue" @input="$emit(\'update:modelValue\', $event.target.value)" />',
            props: ['modelValue'],
            emits: ['update:modelValue'],
          },
          'b-button': {
            template:
              '<button class="b-button" :disabled="disabled" @click="$emit(\'click\')"><slot /></button>',
            props: ['variant', 'disabled'],
            emits: ['click'],
          },
          SpinButton: {
            template:
              '<button class="spin-button" :disabled="disabled" @click="$emit(\'handle\')"><slot /></button>',
            props: ['variant', 'disabled', 'iconName', 'label'],
            emits: ['handle'],
          },
          draggable: {
            template:
              '<div class="draggable"><slot name="item" v-for="(el, i) in modelValue" :element="el" :index="i" /><slot name="footer" /></div>',
            props: [
              'modelValue',
              'itemKey',
              'animation',
              'ghostClass',
              'disabled',
            ],
            emits: ['update:modelValue', 'start', 'end'],
          },
        },
      },
    })
  }

  describe('rendering', () => {
    it('renders modal', () => {
      const wrapper = createWrapper()
      expect(wrapper.find('.b-modal').exists()).toBe(true)
    })

    it('renders form labels', () => {
      const wrapper = createWrapper()
      expect(wrapper.text()).toContain('What is it?')
    })

    it('renders photo uploader', () => {
      const wrapper = createWrapper()
      expect(wrapper.find('.our-uploader').exists()).toBe(true)
    })

    it('renders edit form when location exists', () => {
      const wrapper = createWrapper()
      expect(wrapper.find('.edit-form').exists()).toBe(true)
    })

    it('renders type select', () => {
      const wrapper = createWrapper()
      expect(wrapper.find('.b-form-select').exists()).toBe(true)
    })

    it('renders post item component', () => {
      const wrapper = createWrapper()
      expect(wrapper.find('.post-item').exists()).toBe(true)
    })

    it('renders postcode component', () => {
      const wrapper = createWrapper()
      expect(wrapper.find('.post-code').exists()).toBe(true)
    })

    it('renders description textarea', () => {
      const wrapper = createWrapper()
      expect(wrapper.find('.b-form-textarea').exists()).toBe(true)
    })

    it('renders deadline input', () => {
      const wrapper = createWrapper()
      expect(wrapper.find('.b-input').exists()).toBe(true)
    })

    it('renders cancel button', () => {
      const wrapper = createWrapper()
      const buttons = wrapper.findAll('.b-button')
      expect(buttons.length).toBeGreaterThan(0)
    })

    it('renders save button', () => {
      const wrapper = createWrapper()
      expect(wrapper.find('.spin-button').exists()).toBe(true)
    })
  })

  describe('props', () => {
    it('has required id prop', () => {
      const props = MessageEditModal.props || {}
      expect(props.id.required).toBe(true)
      expect(props.id.type).toBe(Number)
    })
  })

  describe('emits', () => {
    it('defines hidden emit', () => {
      const emits = MessageEditModal.emits || []
      expect(emits).toContain('hidden')
    })
  })

  describe('Offer vs Wanted type', () => {
    it('shows quantity control for Offer type', () => {
      const wrapper = createWrapper()
      expect(wrapper.find('.number-increment').exists()).toBe(true)
    })

    it('hides quantity control for Wanted type', () => {
      mockMessageStore.byId.mockReturnValue({
        id: 1,
        subject: 'Wanted Item',
        textbody: 'Looking for something',
        type: 'Wanted',
        availablenow: 1,
        deadline: null,
        location: { name: 'AB1 2CD' },
        item: { name: 'Test Item' },
        attachments: [],
        groups: [{ groupid: 1 }],
      })
      const wrapper = createWrapper()
      expect(wrapper.find('.number-increment').exists()).toBe(false)
    })

    it('shows offer placeholder for Offer type', () => {
      const wrapper = createWrapper()
      const textarea = wrapper.find('.b-form-textarea')
      expect(textarea.attributes('placeholder')).toContain(
        'colour, condition, size'
      )
    })

    it('shows wanted placeholder for Wanted type', () => {
      mockMessageStore.byId.mockReturnValue({
        id: 1,
        subject: 'Wanted Item',
        textbody: 'Looking for something',
        type: 'Wanted',
        availablenow: 1,
        deadline: null,
        location: { name: 'AB1 2CD' },
        item: { name: 'Test Item' },
        attachments: [],
        groups: [{ groupid: 1 }],
      })
      const wrapper = createWrapper()
      const textarea = wrapper.find('.b-form-textarea')
      expect(textarea.attributes('placeholder')).toContain(
        'specific requirements'
      )
    })
  })

  describe('store integration', () => {
    it('fetches message by id from store', () => {
      createWrapper({ id: 42 })
      expect(mockMessageStore.byId).toHaveBeenCalledWith(42)
    })

    it('fetches group from store', () => {
      createWrapper()
      expect(mockGroupStore.get).toHaveBeenCalled()
    })
  })

  describe('save button state', () => {
    it('save button enabled when description exists', () => {
      const wrapper = createWrapper()
      const saveBtn = wrapper.find('.spin-button')
      expect(saveBtn.attributes('disabled')).toBeUndefined()
    })

    it('save button enabled when attachments exist', () => {
      mockMessageStore.byId.mockReturnValue({
        id: 1,
        subject: 'Test Subject',
        textbody: '',
        type: 'Offer',
        availablenow: 1,
        deadline: null,
        location: { name: 'AB1 2CD' },
        item: { name: 'Test Item' },
        attachments: [{ id: 1, path: '/test.jpg' }],
        groups: [{ groupid: 1 }],
      })
      const wrapper = createWrapper()
      const saveBtn = wrapper.find('.spin-button')
      expect(saveBtn.attributes('disabled')).toBeUndefined()
    })
  })

  describe('uploading state', () => {
    it('disables buttons when uploading photo', async () => {
      mockComposeStore.uploading = true
      const wrapper = createWrapper()
      await flushPromises()
      const cancelBtn = wrapper.find('.b-button')
      expect(cancelBtn.attributes('disabled')).toBeDefined()
    })
  })

  describe('message without location', () => {
    it('shows simple subject input when no location and no item', () => {
      mockMessageStore.byId.mockReturnValue({
        id: 1,
        subject: 'Test Subject',
        textbody: 'Test description',
        type: 'Offer',
        availablenow: 1,
        deadline: null,
        location: null,
        item: null,
        attachments: [],
        groups: [],
      })
      const wrapper = createWrapper()
      expect(wrapper.find('.edit-form').exists()).toBe(false)
      expect(wrapper.find('.b-form-input').exists()).toBe(true)
    })

    it('shows full edit form when location is null but item exists', () => {
      mockMessageStore.byId.mockReturnValue({
        id: 1,
        subject: 'OFFER: Widget (AB1 2CD)',
        textbody: 'A nice widget',
        type: 'Offer',
        availablenow: 1,
        deadline: null,
        location: null,
        item: { name: 'Widget' },
        attachments: [],
        groups: [{ groupid: 1 }],
      })
      const wrapper = createWrapper()
      expect(wrapper.find('.edit-form').exists()).toBe(true)
      expect(wrapper.find('.b-form-input').exists()).toBe(false)
      expect(wrapper.find('.post-item').exists()).toBe(true)
      expect(wrapper.find('.post-code').exists()).toBe(true)
    })

    it('shows full edit form when item is null but location exists', () => {
      mockMessageStore.byId.mockReturnValue({
        id: 1,
        subject: 'OFFER: Gadget (AB1 2CD)',
        textbody: 'A gadget',
        type: 'Offer',
        availablenow: 1,
        deadline: null,
        location: { name: 'AB1 2CD' },
        item: null,
        attachments: [],
        groups: [{ groupid: 1 }],
      })
      const wrapper = createWrapper()
      expect(wrapper.find('.edit-form').exists()).toBe(true)
      expect(wrapper.find('.b-form-input').exists()).toBe(false)
    })
  })

  describe('itemName extraction from subject', () => {
    it('uses item.name when available', () => {
      mockMessageStore.byId.mockReturnValue({
        id: 1,
        subject: 'OFFER: Something Else (AB1 2CD)',
        textbody: 'desc',
        type: 'Offer',
        availablenow: 1,
        deadline: null,
        location: { name: 'AB1 2CD' },
        item: { name: 'Preferred Name' },
        attachments: [],
        groups: [{ groupid: 1 }],
      })
      const wrapper = createWrapper()
      const input = wrapper.find('.post-item input')
      expect(input.element.value).toBe('Preferred Name')
    })

    it('extracts item name from subject when item.name is empty', () => {
      mockMessageStore.byId.mockReturnValue({
        id: 1,
        subject: 'OFFER: Kitchen Table (EH1 1AA)',
        textbody: 'desc',
        type: 'Offer',
        availablenow: 1,
        deadline: null,
        location: { name: 'EH1 1AA' },
        item: { name: '' },
        attachments: [],
        groups: [{ groupid: 1 }],
      })
      const wrapper = createWrapper()
      const input = wrapper.find('.post-item input')
      expect(input.element.value).toBe('Kitchen Table')
    })

    it('extracts item name from Wanted subject', () => {
      mockMessageStore.byId.mockReturnValue({
        id: 1,
        subject: 'WANTED: Garden Tools (SW1 1AA)',
        textbody: 'desc',
        type: 'Wanted',
        availablenow: 1,
        deadline: null,
        location: { name: 'SW1 1AA' },
        item: { name: '' },
        attachments: [],
        groups: [{ groupid: 1 }],
      })
      const wrapper = createWrapper()
      const input = wrapper.find('.post-item input')
      expect(input.element.value).toBe('Garden Tools')
    })

    it('extracts item name from subject without location suffix', () => {
      mockMessageStore.byId.mockReturnValue({
        id: 1,
        subject: 'Offer: Blue Sofa',
        textbody: 'desc',
        type: 'Offer',
        availablenow: 1,
        deadline: null,
        location: { name: 'AB1 2CD' },
        item: { name: '' },
        attachments: [],
        groups: [{ groupid: 1 }],
      })
      const wrapper = createWrapper()
      const input = wrapper.find('.post-item input')
      expect(input.element.value).toBe('Blue Sofa')
    })

    it('returns empty string when subject does not match pattern', () => {
      mockMessageStore.byId.mockReturnValue({
        id: 1,
        subject: 'Random subject line',
        textbody: 'desc',
        type: 'Offer',
        availablenow: 1,
        deadline: null,
        location: { name: 'AB1 2CD' },
        item: { name: '' },
        attachments: [],
        groups: [{ groupid: 1 }],
      })
      const wrapper = createWrapper()
      const input = wrapper.find('.post-item input')
      expect(input.element.value).toBe('')
    })

    it('handles null item object by extracting from subject', () => {
      mockMessageStore.byId.mockReturnValue({
        id: 1,
        subject: 'OFFER: Bookshelf (N1 1AA)',
        textbody: 'desc',
        type: 'Offer',
        availablenow: 1,
        deadline: null,
        location: { name: 'N1 1AA' },
        item: null,
        attachments: [],
        groups: [{ groupid: 1 }],
      })
      const wrapper = createWrapper()
      const input = wrapper.find('.post-item input')
      expect(input.element.value).toBe('Bookshelf')
    })
  })

  describe('type options', () => {
    it('gets offer keyword from group settings', () => {
      const wrapper = createWrapper()
      expect(wrapper.text()).toContain('OFFER')
    })

    it('gets wanted keyword from group settings', () => {
      const wrapper = createWrapper()
      expect(wrapper.text()).toContain('WANTED')
    })
  })

  describe('attachments', () => {
    it('shows PostPhoto components when attachments exist', () => {
      mockMessageStore.byId.mockReturnValue({
        id: 1,
        subject: 'Test Subject',
        textbody: 'Test description',
        type: 'Offer',
        availablenow: 1,
        deadline: null,
        location: { name: 'AB1 2CD' },
        item: { name: 'Test Item' },
        attachments: [
          { id: 1, path: '/test1.jpg' },
          { id: 2, path: '/test2.jpg' },
        ],
        groups: [{ groupid: 1 }],
      })
      const wrapper = createWrapper()
      expect(wrapper.find('.photo-grid').exists()).toBe(true)
      expect(wrapper.findAll('.post-photo').length).toBe(2)
    })

    it('shows empty photo grid when no attachments', () => {
      const wrapper = createWrapper()
      expect(wrapper.find('.photo-grid').exists()).toBe(true)
      expect(wrapper.findAll('.post-photo').length).toBe(0)
    })

    // You should be able to see a photo properly before deciding to delete it.
    it('opens the full-screen viewer on the photo you clicked', async () => {
      mockMessageStore.byId.mockReturnValue({
        id: 1,
        subject: 'Test Subject',
        textbody: 'Test description',
        type: 'Offer',
        availablenow: 1,
        deadline: null,
        location: { name: 'AB1 2CD' },
        item: { name: 'Test Item' },
        attachments: [
          { id: 1, path: '/test1.jpg' },
          { id: 2, path: '/test2.jpg' },
        ],
        groups: [{ groupid: 1 }],
      })
      const wrapper = createWrapper()

      // The viewer teleports to the body, so it is not inside the wrapper.
      const viewer = () => document.body.querySelector('.fullscreen-viewer')
      expect(viewer()).toBeNull()

      await wrapper.findAll('.post-photo')[1].trigger('click')
      // Loaded on demand, so give the import a moment.
      await vi.waitFor(() => expect(viewer()).not.toBeNull(), { timeout: 5000 })

      expect(viewer().querySelectorAll('.image-slide')).toHaveLength(2)
      expect(viewer().querySelector('.image-counter').textContent.trim()).toBe(
        '2 / 2'
      )

      viewer().querySelector('.back-button').click()
      await flushPromises()
      expect(viewer()).toBeNull()

      wrapper.unmount()
    })

    it('wraps photos in draggable component for reordering', () => {
      mockMessageStore.byId.mockReturnValue({
        id: 1,
        subject: 'Test Subject',
        textbody: 'Test description',
        type: 'Offer',
        availablenow: 1,
        deadline: null,
        location: { name: 'AB1 2CD' },
        item: { name: 'Test Item' },
        attachments: [
          { id: 1, path: '/test1.jpg' },
          { id: 2, path: '/test2.jpg' },
        ],
        groups: [{ groupid: 1 }],
      })
      const wrapper = createWrapper()
      expect(wrapper.find('.draggable').exists()).toBe(true)
      expect(wrapper.findAll('.post-photo').length).toBe(2)
    })

    it('hides uploader during drag', async () => {
      const wrapper = createWrapper()
      expect(wrapper.find('.our-uploader').exists()).toBe(true)

      // Simulate drag start
      wrapper.vm.dragging = true
      await flushPromises()
      expect(wrapper.find('.our-uploader').exists()).toBe(false)

      // Simulate drag end
      wrapper.vm.dragging = false
      await flushPromises()
      expect(wrapper.find('.our-uploader').exists()).toBe(true)
    })
  })
  describe('a post whose content cannot be edited', () => {
    const NOTICE =
      "Your community doesn't let you change the words or photos of a post once it's live."

    function lockedMessage(extra = {}) {
      return {
        id: 1,
        subject: 'Test Subject',
        textbody: 'Test description',
        type: 'Offer',
        availablenow: 2,
        deadline: null,
        location: { name: 'AB1 2CD' },
        item: { name: 'Test Item' },
        attachments: [{ id: 5, path: '/a.jpg', paththumb: '/a.jpg' }],
        groups: [{ groupid: 1 }],
        canedit: false,
        ...extra,
      }
    }

    it('shows one notice at the top of the form', () => {
      mockMessageStore.byId.mockReturnValue(lockedMessage())
      const wrapper = createWrapper()
      expect(wrapper.text()).toContain(NOTICE)
      expect(wrapper.text()).toContain('You can still change')
    })

    it('shows no notice when canedit is absent', () => {
      const wrapper = createWrapper()
      expect(wrapper.text()).not.toContain(NOTICE)
    })

    it('disables the type, item, postcode and description controls', () => {
      mockMessageStore.byId.mockReturnValue(lockedMessage())
      const wrapper = createWrapper()
      expect(
        wrapper.find('.b-form-select').attributes('disabled')
      ).toBeDefined()
      expect(
        wrapper.find('.b-form-textarea').attributes('disabled')
      ).toBeDefined()
      expect(
        wrapper.find('.post-item').element.closest('fieldset').disabled
      ).toBe(true)
      expect(
        wrapper.find('.post-code').element.closest('fieldset').disabled
      ).toBe(true)
    })

    it('offers no way to add or remove photos', () => {
      mockMessageStore.byId.mockReturnValue(lockedMessage())
      const wrapper = createWrapper()
      expect(wrapper.find('.our-uploader').exists()).toBe(false)
      expect(
        wrapper.find('.post-photo').element.closest('fieldset').disabled
      ).toBe(true)
    })

    it('shows the photos with no rotate or remove control and no dragging', () => {
      mockMessageStore.byId.mockReturnValue(lockedMessage())
      const wrapper = createWrapper({}, { realPostPhoto: true })
      expect(wrapper.find('.image-wrapper').exists()).toBe(true)
      expect(wrapper.find('.topleft').exists()).toBe(false)
      expect(wrapper.find('.topright').exists()).toBe(false)
      expect(wrapper.find('.bottomright').exists()).toBe(false)
      expect(wrapper.findComponent('.draggable').props('disabled')).toBe(true)
    })

    it('leaves the photo controls and dragging when canedit is absent', () => {
      mockMessageStore.byId.mockReturnValue(
        lockedMessage({ canedit: undefined })
      )
      const wrapper = createWrapper({}, { realPostPhoto: true })
      expect(wrapper.find('.topleft').exists()).toBe(true)
      expect(wrapper.find('.bottomright').exists()).toBe(true)
      expect(wrapper.findComponent('.draggable').props('disabled')).toBe(false)
    })

    it('leaves the number left and the deadline editable', () => {
      mockMessageStore.byId.mockReturnValue(lockedMessage())
      const wrapper = createWrapper()
      expect(wrapper.find('.b-input').attributes('disabled')).toBeUndefined()
      expect(
        wrapper.find('.number-increment').element.closest('fieldset')
      ).toBeNull()
    })

    it('leaves everything editable when canedit is absent', () => {
      const wrapper = createWrapper()
      expect(
        wrapper.find('.b-form-select').attributes('disabled')
      ).toBeUndefined()
      expect(wrapper.find('.our-uploader').exists()).toBe(true)
      expect(wrapper.findAll('fieldset[disabled]').length).toBe(0)
    })

    it('saves with the same parameters as before', async () => {
      mockMessageStore.byId.mockReturnValue(lockedMessage())
      const wrapper = createWrapper()
      await wrapper.vm.save(vi.fn())
      expect(mockMessageStore.patch).toHaveBeenCalledWith({
        id: 1,
        groupid: 1,
        msgtype: 'Offer',
        item: 'Test Item',
        location: 'AB1 2CD',
        textbody: 'Test description',
        attachments: [5],
        availablenow: 2,
        availableinitially: 2,
        deadline: null,
      })
    })
  })
  describe('a save the server refuses', () => {
    it('tells the parent and does not throw on a 403', async () => {
      const onRefused = vi.fn()
      mockMessageStore.patch.mockRejectedValueOnce({
        response: { status: 403 },
      })
      const wrapper = createWrapper({ onRefused })
      await expect(wrapper.vm.save(vi.fn())).resolves.toBeUndefined()
      expect(onRefused).toHaveBeenCalledTimes(1)
    })

    it("passes on the server's words during a lockdown", async () => {
      const onRefused = vi.fn()
      mockMessageStore.patch.mockRejectedValueOnce({
        response: {
          status: 409,
          data: { lockdown: true, status: 'Changes are paused for now.' },
        },
      })
      const wrapper = createWrapper({ onRefused })
      await expect(wrapper.vm.save(vi.fn())).resolves.toBeUndefined()
      expect(onRefused).toHaveBeenCalledWith('Changes are paused for now.')
    })

    it('still closes the form before the save', async () => {
      const wrapper = createWrapper({ onRefused: vi.fn() })
      mockMessageStore.patch.mockRejectedValueOnce({
        response: { status: 403 },
      })
      await wrapper.vm.save(vi.fn())
      expect(wrapper.emitted('hidden')).toBeTruthy()
    })

    it.each([
      { response: { status: 500 } },
      { response: { status: 409, data: { ret: 2 } } },
    ])('rethrows any other error: %o', async (err) => {
      const onRefused = vi.fn()
      mockMessageStore.patch.mockRejectedValueOnce(err)
      const wrapper = createWrapper({ onRefused })
      await expect(wrapper.vm.save(vi.fn())).rejects.toBe(err)
      expect(onRefused).not.toHaveBeenCalled()
    })
  })
})
