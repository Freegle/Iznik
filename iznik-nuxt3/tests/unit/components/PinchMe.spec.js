import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { mount } from '@vue/test-utils'
import PinchMe from '~/components/PinchMe.vue'

// Stands in for the zoompinch library: a size on screen, and the zoom it is told to do.
const pinch = vi.hoisted(() => ({
  size: { width: 200, height: 400 },
  applyTransform: null,
}))

vi.mock('zoompinch', () => ({
  Zoompinch: {
    template: '<div class="zoom-pinch"><slot name="canvas" /></div>',
    emits: ['update:transform'],
    data: () => ({ wrapperBounds: { x: 100, y: 0, ...pinch.size } }),
    methods: {
      normalizeMatrixCoordinates: () => [0.3, 0.7],
      applyTransform(scale, ...args) {
        pinch.applyTransform(scale, ...args)
        this.$emit('update:transform', { x: 1, y: 1, scale, rotate: 0 })
      },
    },
    props: [
      'rotation',
      'bounds',
      'mouse',
      'touch',
      'wheel',
      'gesture',
      'minScale',
      'maxScale',
      'width',
      'height',
    ],
  },
}))

describe('PinchMe', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    vi.useFakeTimers()
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  function createWrapper(props = {}) {
    return mount(PinchMe, {
      props: {
        attachment: {
          ouruid: 'test-uid-123',
          externalmods: {},
          path: '/test/image.jpg',
        },
        width: 800,
        height: 600,
        ...props,
      },
      global: {
        stubs: {
          OurUploadedImage: {
            template:
              '<img class="our-uploaded-image" :data-src="src" :alt="alt" />',
            props: ['src', 'modifiers', 'alt', 'lazy'],
          },
          NuxtPicture: {
            template: '<img class="nuxt-picture" :src="src" :alt="alt" />',
            props: ['format', 'provider', 'src', 'modifiers', 'alt', 'lazy'],
          },
          'b-img': {
            template: '<img class="b-img" :src="src" :title="title" />',
            props: ['src', 'title', 'lazy'],
          },
        },
      },
    })
  }

  describe('rendering', () => {
    it('renders pinchwrapper container', () => {
      const wrapper = createWrapper()
      expect(wrapper.find('.pinchwrapper').exists()).toBe(true)
    })

    it('sets wrapper dimensions from props', () => {
      const wrapper = createWrapper({ width: 1000, height: 500 })
      const pinchwrapper = wrapper.find('.pinchwrapper')
      const style = pinchwrapper.attributes('style')
      expect(style).toContain('width: 950px')
      expect(style).toContain('height: 475px')
    })

    it('renders OurUploadedImage when attachment has ouruid', () => {
      const wrapper = createWrapper()
      expect(wrapper.find('.our-uploaded-image').exists()).toBe(true)
    })

    it('passes ouruid to OurUploadedImage src', () => {
      const wrapper = createWrapper()
      expect(wrapper.find('.our-uploaded-image').attributes('data-src')).toBe(
        'test-uid-123'
      )
    })

    it('does not render a picture for a bare externaluid', () => {
      // Uploadcare is gone, so a bare externaluid must not render a picture.
      const wrapper = createWrapper({
        attachment: {
          externaluid: 'external-123',
          externalmods: {},
        },
      })
      expect(wrapper.find('.nuxt-picture').exists()).toBe(false)
    })

    it('renders b-img as fallback when no ouruid or externaluid', () => {
      const wrapper = createWrapper({
        attachment: {
          path: '/fallback/image.jpg',
        },
      })
      expect(wrapper.find('.b-img').exists()).toBe(true)
    })

    it('renders no image for a masked AI picture with no path', () => {
      const wrapper = createWrapper({
        attachment: { ouruid: '', path: '', paththumb: '' },
      })
      expect(wrapper.find('.b-img').exists()).toBe(false)
      expect(wrapper.find('.our-uploaded-image').exists()).toBe(false)
    })
  })

  describe('props', () => {
    it('requires attachment prop', () => {
      const wrapper = createWrapper()
      expect(wrapper.props('attachment')).toEqual({
        ouruid: 'test-uid-123',
        externalmods: {},
        path: '/test/image.jpg',
      })
    })

    it('requires width prop', () => {
      const wrapper = createWrapper({ width: 640 })
      expect(wrapper.props('width')).toBe(640)
    })

    it('requires height prop', () => {
      const wrapper = createWrapper({ height: 480 })
      expect(wrapper.props('height')).toBe(480)
    })

    it('has default zoom of 1', () => {
      const wrapper = createWrapper()
      expect(wrapper.props('zoom')).toBe(1)
    })
  })

  describe('zooming with a click or a double tap', () => {
    function setup(size = { width: 200, height: 400 }) {
      pinch.size = size
      pinch.applyTransform = vi.fn()
      const wrapper = createWrapper()
      return { wrapper, photo: wrapper.find('.pinchwrapper') }
    }

    async function click(photo, { from = [150, 100], to = from, detail = 1 }) {
      await photo.trigger('mousedown', { clientX: from[0], clientY: from[1] })
      await photo.trigger('click', { clientX: to[0], clientY: to[1], detail })
    }

    async function tap(photo, { from = [150, 100], to = from } = {}) {
      const at = ([clientX, clientY]) => [{ clientX, clientY }]
      await photo.trigger('touchstart', { touches: at(from) })
      await photo.trigger('touchend', { touches: [], changedTouches: at(to) })
      // What a browser sends after a tap.
      await photo.trigger('click', { clientX: to[0], clientY: to[1] })
    }

    it('zooms in on the spot that was clicked, and back out on the next click', async () => {
      const { wrapper, photo } = setup()
      await click(photo, {})
      expect(pinch.applyTransform).toHaveBeenCalledWith(
        2.5,
        [0.25, 0.25],
        [0.3, 0.7]
      )
      expect(wrapper.vm.isZoomed).toBe(true)

      await click(photo, {})
      expect(wrapper.vm.isZoomed).toBe(false)
    })

    it('stays zoomed after a double click', async () => {
      const { wrapper, photo } = setup()
      await click(photo, { detail: 1 })
      await click(photo, { detail: 2 })
      expect(wrapper.vm.isZoomed).toBe(true)
    })

    it('does not zoom out when a zoomed photo is dragged', async () => {
      const { wrapper, photo } = setup()
      await click(photo, {})
      await click(photo, { from: [150, 100], to: [190, 100] })
      expect(wrapper.vm.isZoomed).toBe(true)
    })

    it('ignores one tap, and zooms in on a double tap', async () => {
      const { wrapper, photo } = setup()
      await tap(photo)
      expect(wrapper.vm.isZoomed).toBe(false)
      vi.advanceTimersByTime(150)
      await tap(photo)
      expect(wrapper.vm.isZoomed).toBe(true)
      expect(pinch.applyTransform).toHaveBeenCalledTimes(1)
    })

    it('does not take two quick swipes for a double tap', async () => {
      const { wrapper, photo } = setup()
      await tap(photo, { from: [250, 100], to: [120, 100] })
      vi.advanceTimersByTime(150)
      await tap(photo, { from: [250, 100], to: [120, 100] })
      expect(wrapper.vm.isZoomed).toBe(false)
    })

    it('forgets a tap that the browser cancelled', async () => {
      const { wrapper, photo } = setup()
      await tap(photo)
      await photo.trigger('touchcancel')
      vi.advanceTimersByTime(150)
      await tap(photo)
      expect(wrapper.vm.isZoomed).toBe(false)
    })

    it('does nothing until the photo has a size', async () => {
      const { photo } = setup({ width: 0, height: 0 })
      await click(photo, {})
      expect(pinch.applyTransform).not.toHaveBeenCalled()
    })
  })

  describe('exposed API', () => {
    it('exposes isZoomed computed', () => {
      const wrapper = createWrapper()
      expect(wrapper.vm.isZoomed).toBeDefined()
    })

    it('exposes transform ref', () => {
      const wrapper = createWrapper()
      expect(wrapper.vm.transform).toBeDefined()
    })

    it('exposes resetTransform method', () => {
      const wrapper = createWrapper()
      expect(typeof wrapper.vm.resetTransform).toBe('function')
    })

    it('isZoomed is false by default', () => {
      const wrapper = createWrapper()
      expect(wrapper.vm.isZoomed).toBe(false)
    })

    it('transform has default values', () => {
      const wrapper = createWrapper()
      expect(wrapper.vm.transform.x).toBe(0)
      expect(wrapper.vm.transform.y).toBe(0)
      expect(wrapper.vm.transform.scale).toBe(1)
      expect(wrapper.vm.transform.rotate).toBe(0)
    })
  })

  describe('isZoomed logic', () => {
    it('returns false when scale is 1', () => {
      const wrapper = createWrapper()
      wrapper.vm.transform.scale = 1
      expect(wrapper.vm.isZoomed).toBe(false)
    })

    it('returns false when scale is 1.04', () => {
      const wrapper = createWrapper()
      wrapper.vm.transform.scale = 1.04
      expect(wrapper.vm.isZoomed).toBe(false)
    })

    it('returns true when scale is 1.1', () => {
      const wrapper = createWrapper()
      wrapper.vm.transform.scale = 1.1
      expect(wrapper.vm.isZoomed).toBe(true)
    })

    it('returns true when scale is 2', () => {
      const wrapper = createWrapper()
      wrapper.vm.transform.scale = 2
      expect(wrapper.vm.isZoomed).toBe(true)
    })
  })

  describe('resetTransform', () => {
    it('resets all transform values', () => {
      const wrapper = createWrapper()
      wrapper.vm.transform.x = 100
      wrapper.vm.transform.y = 50
      wrapper.vm.transform.scale = 2
      wrapper.vm.transform.rotate = 45

      wrapper.vm.resetTransform()

      expect(wrapper.vm.transform.x).toBe(0)
      expect(wrapper.vm.transform.y).toBe(0)
      expect(wrapper.vm.transform.scale).toBe(1)
      expect(wrapper.vm.transform.rotate).toBe(0)
    })
  })
})
