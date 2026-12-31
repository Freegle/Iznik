import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount } from '@vue/test-utils'
import { ref } from 'vue'
import { createMockAlertStore } from '../../mocks/stores'
import ModAlertHistoryDetailsModal from '~/modtools/components/ModAlertHistoryDetailsModal.vue'

const mockAlertStore = createMockAlertStore()
const mockHide = vi.fn()
const mockShow = vi.fn()

// The shared stub passes HTML through untouched, so stand in for the cleaner here and
// check the page shows what the cleaner returns rather than the stored HTML.
const mockSanitize = vi.hoisted(() =>
  vi.fn((html) =>
    html.replace(/<script[\s\S]*?<\/script>|\son\w+="[^"]*"/g, '')
  )
)
vi.mock('isomorphic-dompurify', () => ({
  default: { sanitize: mockSanitize },
}))

vi.mock('~/stores/alert', () => ({
  useAlertStore: () => mockAlertStore,
}))

// Mock with proper Vue ref to avoid template ref warnings
vi.mock('~/composables/useOurModal', () => ({
  useOurModal: () => ({
    modal: ref(null),
    show: mockShow,
    hide: mockHide,
  }),
}))

describe('ModAlertHistoryDetailsModal', () => {
  const defaultProps = {
    id: 1,
  }

  function mountComponent(props = {}) {
    return mount(ModAlertHistoryDetailsModal, {
      props: { ...defaultProps, ...props },
      global: {
        stubs: {
          'b-modal': {
            template:
              '<div class="modal"><slot name="title" /><slot /><slot name="footer" /></div>',
          },
          'b-form-textarea': {
            template: '<textarea :value="modelValue" readonly />',
            props: ['modelValue'],
          },
          'b-button': {
            template: '<button @click="$emit(\'click\')"><slot /></button>',
          },
        },
      },
    })
  }

  beforeEach(() => {
    vi.clearAllMocks()
    mockAlertStore.get.mockReturnValue({
      id: 1,
      subject: 'Test Alert',
      text: 'Alert text content',
      html: '<p>Alert HTML content</p>',
    })
  })

  describe('rendering', () => {
    it('displays alert subject as title', () => {
      const wrapper = mountComponent()
      expect(wrapper.text()).toContain('Test Alert')
    })

    it('displays text version label', () => {
      const wrapper = mountComponent()
      expect(wrapper.text()).toContain('Text version')
    })
  })

  describe('HTML version', () => {
    it('keeps the formatting Support wrote', () => {
      mockAlertStore.get.mockReturnValue({
        id: 1,
        subject: 'Test Alert',
        text: 'x',
        html: '<p>Hello <b>volunteers</b> <a href="https://example.com/">read more</a></p>',
      })
      const html = mountComponent().find('.bg-info').html()
      expect(html).toContain('<b>volunteers</b>')
      expect(html).toContain('href="https://example.com/"')
    })

    it('drops script and event handlers', () => {
      mockAlertStore.get.mockReturnValue({
        id: 1,
        subject: 'Test Alert',
        text: 'x',
        html: '<p>Hi</p><img src="x" onerror="window.alertRan=1"><script>window.alertRan=1</script>',
      })
      const html = mountComponent().find('.bg-info').html()
      expect(html).toContain('<p>Hi</p>')
      expect(html).not.toContain('onerror')
      expect(html).not.toContain('<script')
      expect(mockSanitize).toHaveBeenCalledWith(
        expect.stringContaining('onerror')
      )
    })
  })

  describe('computed properties', () => {
    it('gets alert from store using id prop', () => {
      mountComponent({ id: 123 })
      expect(mockAlertStore.get).toHaveBeenCalledWith(123)
    })
  })

  describe('modal functionality', () => {
    it('exposes show and hide from composable', () => {
      const wrapper = mountComponent()
      expect(wrapper.vm.show).toBeDefined()
      expect(wrapper.vm.hide).toBeDefined()
    })
  })
})
