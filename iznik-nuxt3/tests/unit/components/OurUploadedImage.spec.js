import { describe, it, expect, vi, beforeEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import OurUploadedImage from '~/components/OurUploadedImage.vue'

// Use vi.hoisted so the same vi.fn() reference is placed in the mock
// factory AND exposed to the tests below. A plain `vi.fn()` inside the
// factory produces a NEW function per module evaluation, so an assertion
// that re-imports `@sentry/browser` (via static or dynamic import) can
// end up checking a different fn than the one the component actually
// called — giving a confusing "Number of calls: 0" on a spy that was
// genuinely invoked.
const { mockCaptureMessage, mockReportImageFailure, mockNoteImageLoaded } =
  vi.hoisted(() => ({
    mockCaptureMessage: vi.fn(),
    mockReportImageFailure: vi.fn(),
    mockNoteImageLoaded: vi.fn(),
  }))

vi.mock('@sentry/browser', () => ({
  captureMessage: mockCaptureMessage,
}))

// Real load failures are handed to the diagnostics composable, which probes
// the URL and reports to Sentry itself (covered by its own spec).
vi.mock('~/composables/useImageFailureDiagnostics', () => ({
  reportImageFailure: mockReportImageFailure,
  noteImageLoaded: mockNoteImageLoaded,
}))

describe('OurUploadedImage', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  function createWrapper(props = {}) {
    return mount(OurUploadedImage, {
      props: {
        src: 'abc123',
        ...props,
      },
      global: {
        stubs: {
          NuxtPicture: {
            template:
              '<img class="nuxt-picture" :src="src" :alt="alt" :class="imageClass" :data-provider="provider" :data-modifiers="modString" :width="width" :height="height" :loading="loading" @error="$emit(\'error\', $event)" @load="$emit(\'load\', $event)" />',
            props: [
              'src',
              'alt',
              'format',
              'fit',
              'preload',
              'provider',
              'modifiers',
              'class',
              'width',
              'height',
              'loading',
              'sizes',
              'placeholder',
            ],
            emits: ['error', 'load'],
            computed: {
              imageClass() {
                return this.class
              },
              modString() {
                return JSON.stringify(this.modifiers)
              },
            },
          },
        },
      },
    })
  }

  describe('rendering', () => {
    it('renders NuxtPicture when show is true', () => {
      const wrapper = createWrapper()
      expect(wrapper.find('.nuxt-picture').exists()).toBe(true)
    })

    it('passes src to NuxtPicture', () => {
      const wrapper = createWrapper({ src: 'image123' })
      expect(wrapper.find('.nuxt-picture').attributes('src')).toBe('image123')
    })

    it('passes alt to NuxtPicture', () => {
      const wrapper = createWrapper({ alt: 'Test image' })
      expect(wrapper.find('.nuxt-picture').attributes('alt')).toBe('Test image')
    })
  })

  describe('provider selection', () => {
    it('uses weserv for freegletusd- prefixed sources', () => {
      const wrapper = createWrapper({ src: 'freegletusd-image.jpg' })
      expect(wrapper.find('.nuxt-picture').attributes('data-provider')).toBe(
        'weserv'
      )
    })

    it('uses weserv for an unprefixed source too, now uploadcare is gone', () => {
      const wrapper = createWrapper({ src: 'regular-image-id' })
      expect(wrapper.find('.nuxt-picture').attributes('data-provider')).toBe(
        'weserv'
      )
    })

    it('passes an unprefixed source through untouched', () => {
      const wrapper = createWrapper({ src: 'regular-image-id' })
      expect(wrapper.find('.nuxt-picture').attributes('src')).toBe(
        'regular-image-id'
      )
    })

    it.each([
      'https://www.example.com/x.jpg',
      'freegletusd-a/../b',
      '//example.com/x',
    ])('shows nothing for a source that is an address (%s)', (src) => {
      const wrapper = createWrapper({ src })
      expect(wrapper.find('.nuxt-picture').exists()).toBe(false)
    })

    it('tells the caller that a source that is an address will not show', async () => {
      const wrapper = createWrapper({ src: 'https://www.example.com/x.jpg' })
      await flushPromises()
      expect(wrapper.emitted('error')).toBeTruthy()
    })

    it('does not report an image id as broken', async () => {
      const wrapper = createWrapper({ src: 'freegletusd-myimage.jpg' })
      await flushPromises()
      expect(wrapper.emitted('error')).toBeFalsy()
    })

    it('strips freegletusd- prefix from source', () => {
      const wrapper = createWrapper({ src: 'freegletusd-myimage.jpg' })
      expect(wrapper.find('.nuxt-picture').attributes('src')).toBe(
        'myimage.jpg'
      )
    })
  })

  describe('modifiers', () => {
    it('passes null modifiers when not provided', () => {
      const wrapper = createWrapper()
      expect(wrapper.find('.nuxt-picture').attributes('data-modifiers')).toBe(
        'null'
      )
    })

    it('parses string modifiers to object', () => {
      const wrapper = createWrapper({
        modifiers: '{"rotate": 90}',
      })
      expect(wrapper.find('.nuxt-picture').attributes('data-modifiers')).toBe(
        '{"rotate":90}'
      )
    })

    it('passes object modifiers on', () => {
      const wrapper = createWrapper({
        modifiers: { rotate: 180 },
      })
      expect(wrapper.find('.nuxt-picture').attributes('data-modifiers')).toBe(
        '{"rotate":180}'
      )
    })

    it('passes on a turn and a crop and nothing else', () => {
      const wrapper = createWrapper({
        modifiers: {
          default: 'https://www.example.com/other.jpg',
          url: 'https://www.example.com/other.jpg',
          rotate: 90,
          cx: 10,
          cy: '20',
          cw: 300,
          ch: 200,
          fw: 1200,
          fh: 900,
          precrop: true,
          ai: false,
        },
      })
      expect(
        JSON.parse(wrapper.find('.nuxt-picture').attributes('data-modifiers'))
      ).toEqual({ rotate: 90, cx: 10, cy: 20, cw: 300, ch: 200, precrop: true })
    })

    it('drops a value that is not a number', () => {
      const wrapper = createWrapper({
        modifiers: '{"rotate": "90&default=https://www.example.com/x.jpg"}',
      })
      expect(wrapper.find('.nuxt-picture').attributes('data-modifiers')).toBe(
        '{}'
      )
    })
  })

  describe('CSS classes', () => {
    it('applies className when provided', () => {
      const wrapper = createWrapper({ className: 'custom-class' })
      expect(wrapper.find('.nuxt-picture').attributes('class')).toContain(
        'custom-class'
      )
    })

    it('applies img-fluid when fluid is true', () => {
      const wrapper = createWrapper({ fluid: true })
      expect(wrapper.find('.nuxt-picture').attributes('class')).toContain(
        'img-fluid'
      )
    })

    it('does not apply img-fluid when fluid is false', () => {
      const wrapper = createWrapper({ fluid: false })
      const classes = wrapper.find('.nuxt-picture').attributes('class') || ''
      expect(classes).not.toContain('img-fluid')
    })

    it('applies ai-image-duotone when modifiers has ai: true', () => {
      const wrapper = createWrapper({
        modifiers: { ai: true },
      })
      expect(wrapper.find('.nuxt-picture').attributes('class')).toContain(
        'ai-image-duotone'
      )
    })

    it('applies ai-image-duotone when string modifiers has ai: true', () => {
      const wrapper = createWrapper({
        modifiers: '{"ai": true}',
      })
      expect(wrapper.find('.nuxt-picture').attributes('class')).toContain(
        'ai-image-duotone'
      )
    })

    it('does not apply ai class when ai is false', () => {
      const wrapper = createWrapper({
        modifiers: { ai: false },
      })
      const classes = wrapper.find('.nuxt-picture').attributes('class') || ''
      expect(classes).not.toContain('ai-image-duotone')
    })

    it('combines multiple classes', () => {
      const wrapper = createWrapper({
        className: 'custom',
        fluid: true,
        modifiers: { ai: true },
      })
      const classes = wrapper.find('.nuxt-picture').attributes('class')
      expect(classes).toContain('custom')
      expect(classes).toContain('img-fluid')
      expect(classes).toContain('ai-image-duotone')
    })
  })

  describe('load tracking', () => {
    it('counts a loaded image, so a later failure can tell a drop from a block', async () => {
      const wrapper = createWrapper()

      await wrapper.find('.nuxt-picture').trigger('load')

      expect(mockNoteImageLoaded).toHaveBeenCalledTimes(1)
    })
  })

  describe('error handling', () => {
    it('hides image on error', async () => {
      const wrapper = createWrapper()
      expect(wrapper.find('.nuxt-picture').exists()).toBe(true)

      await wrapper.vm.brokenImage({ target: {} })
      await wrapper.vm.$nextTick()

      expect(wrapper.find('.nuxt-picture').exists()).toBe(false)
    })

    it('emits error event on broken image', async () => {
      const wrapper = createWrapper()
      const mockEvent = { target: {} }

      await wrapper.vm.brokenImage(mockEvent)

      expect(wrapper.emitted('error')).toBeTruthy()
      expect(wrapper.emitted('error')[0][0]).toBe(mockEvent)
    })

    it('reports a real load failure with the URL the browser tried', async () => {
      const wrapper = createWrapper({ src: 'freegletusd-abc123' })
      await wrapper.vm.brokenImage({
        target: {
          isConnected: true,
          currentSrc: 'https://delivery.test/?url=abc123&w=400',
        },
      })
      expect(mockReportImageFailure).toHaveBeenCalledTimes(1)
      expect(mockReportImageFailure).toHaveBeenCalledWith({
        src: 'freegletusd-abc123',
        url: 'https://delivery.test/?url=abc123&w=400',
      })
    })

    it('falls back to the element src when currentSrc is not set', async () => {
      const wrapper = createWrapper({ src: 'freegletusd-abc123' })
      await wrapper.vm.brokenImage({
        target: { isConnected: true, src: 'https://delivery.test/?url=abc123' },
      })
      expect(mockReportImageFailure).toHaveBeenCalledWith({
        src: 'freegletusd-abc123',
        url: 'https://delivery.test/?url=abc123',
      })
    })

    it('does not report when target is detached from DOM (cancelled request)', async () => {
      const wrapper = createWrapper({ src: 'freegletusd-abc123' })
      await wrapper.vm.brokenImage({ target: { isConnected: false } })
      expect(mockReportImageFailure).not.toHaveBeenCalled()
    })

    it('does not report when component is unmounting', () => {
      const wrapper = createWrapper({ src: 'freegletusd-abc123' })
      const brokenImage = wrapper.vm.brokenImage
      wrapper.unmount()
      brokenImage({ target: { isConnected: true } })
      expect(mockReportImageFailure).not.toHaveBeenCalled()
    })
  })

  describe('loading behavior', () => {
    it('uses lazy loading by default', () => {
      const wrapper = createWrapper()
      expect(wrapper.find('.nuxt-picture').attributes('loading')).toBe('lazy')
    })

    it('uses eager loading when preload is true', () => {
      const wrapper = createWrapper({ preload: true })
      expect(wrapper.find('.nuxt-picture').attributes('loading')).toBe('eager')
    })

    it('respects custom loading value when not preloading', () => {
      const wrapper = createWrapper({ loading: 'eager', preload: false })
      expect(wrapper.find('.nuxt-picture').attributes('loading')).toBe('eager')
    })
  })

  describe('image properties', () => {
    it('passes width and height', () => {
      const wrapper = createWrapper({ width: 300, height: 200 })
      expect(wrapper.find('.nuxt-picture').attributes('width')).toBe('300')
      expect(wrapper.find('.nuxt-picture').attributes('height')).toBe('200')
    })

    it('defaults format to webp', () => {
      const wrapper = createWrapper()
      expect(wrapper.props('format')).toBe('webp')
    })

    it('defaults fit to cover', () => {
      const wrapper = createWrapper()
      expect(wrapper.props('fit')).toBe('cover')
    })
  })

  describe('props', () => {
    it('requires src prop', () => {
      const wrapper = createWrapper({ src: 'test-src' })
      expect(wrapper.props('src')).toBe('test-src')
    })

    it('has optional modifiers prop', () => {
      const wrapper = createWrapper({ modifiers: { test: true } })
      expect(wrapper.props('modifiers')).toEqual({ test: true })
    })

    it('has optional preload prop defaulting to false', () => {
      const wrapper = createWrapper()
      expect(wrapper.props('preload')).toBe(false)
    })

    it('has optional className prop', () => {
      const wrapper = createWrapper({ className: 'my-class' })
      expect(wrapper.props('className')).toBe('my-class')
    })

    it('has optional fluid prop defaulting to false', () => {
      const wrapper = createWrapper()
      expect(wrapper.props('fluid')).toBe(false)
    })

    it('has optional sizes prop', () => {
      const wrapper = createWrapper({ sizes: '100vw' })
      expect(wrapper.props('sizes')).toBe('100vw')
    })

    it('has optional placeholder prop', () => {
      const wrapper = createWrapper({ placeholder: 'placeholder.jpg' })
      expect(wrapper.props('placeholder')).toBe('placeholder.jpg')
    })
  })
})
