import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { defineComponent, h, KeepAlive, ref, nextTick } from 'vue'

// Import the REAL composable via a relative path. ~/composables/useOurModal is
// aliased to a no-op mock in vitest.config.mts, so a normal import would test
// the mock instead of the production code.
import { useOurModal } from '../../../composables/useOurModal.js'

const mockBeforeEach = vi.fn(() => vi.fn())

// The shared #imports mock (tests/unit/mocks/nuxt-app.js) re-exports real Vue
// reactivity but NOT onUnmounted, and its default useRouter has no beforeEach.
// useOurModal needs both, so fill them in while keeping the real ref/onMounted.
vi.mock('#imports', async () => {
  const actual = await vi.importActual('#imports')
  const vue = await vi.importActual('vue')
  return {
    ...actual,
    ref: vue.ref,
    onMounted: vue.onMounted,
    onUnmounted: vue.onUnmounted,
    nextTick: vue.nextTick,
    useRouter: () => ({
      beforeEach: mockBeforeEach,
      push: () => {},
      replace: () => {},
      currentRoute: { value: { path: '/' } },
    }),
  }
})

const mountedWrappers = []

// Mount a host that wires a stand-in <b-modal> (exposing show()/hide()) to
// useOurModal's `modal` template ref — exactly as a real component does. This
// is what useOurModal.show()/.hide() and the onMounted auto-show call into.
function mountWith(options) {
  const showSpy = vi.fn()
  const hideSpy = vi.fn()
  const StubModal = defineComponent({
    setup(_, { expose }) {
      expose({ show: showSpy, hide: hideSpy })
      return () => h('div')
    },
  })
  let api
  const Harness = defineComponent({
    components: { StubModal },
    setup() {
      api = options === undefined ? useOurModal() : useOurModal(options)
      return { modal: api.modal }
    },
    template: '<StubModal ref="modal" />',
  })
  const wrapper = mount(Harness)
  mountedWrappers.push(wrapper)
  return { wrapper, showSpy, hideSpy, getApi: () => api }
}

describe('useOurModal', () => {
  beforeEach(() => {
    vi.clearAllMocks()
  })

  afterEach(() => {
    while (mountedWrappers.length) {
      mountedWrappers.pop().unmount()
    }
  })

  describe('auto-show on mount', () => {
    it('auto-shows the modal on mount by default (v-if-gated modals rely on this)', async () => {
      const { showSpy } = mountWith()
      await flushPromises()
      expect(showSpy).toHaveBeenCalledTimes(1)
    })

    it('still auto-shows when called with an empty options object', async () => {
      const { showSpy } = mountWith({})
      await flushPromises()
      expect(showSpy).toHaveBeenCalledTimes(1)
    })

    it('does NOT auto-show on mount when autoShow:false (opens only via .show())', async () => {
      // Regression: ContactSupportModal is always-mounted but must stay hidden
      // until the user clicks "Contact us". Auto-show-on-mount made it pop up on
      // page load (/unsubscribe).
      const { showSpy } = mountWith({ autoShow: false })
      await flushPromises()
      expect(showSpy).not.toHaveBeenCalled()
    })
  })

  describe('imperative show()/hide()', () => {
    it('show() opens the modal even when autoShow is false', async () => {
      const { showSpy, getApi } = mountWith({ autoShow: false })
      await flushPromises()
      expect(showSpy).not.toHaveBeenCalled()

      getApi().show()
      expect(showSpy).toHaveBeenCalledTimes(1)
    })

    it('hide() closes the modal', async () => {
      const { hideSpy, getApi } = mountWith({ autoShow: false })
      await flushPromises()

      getApi().hide()
      expect(hideSpy).toHaveBeenCalledTimes(1)
    })
  })

  describe('show() without a modal ref', () => {
    it('logs an error and does not mark shown', async () => {
      const err = vi.spyOn(console, 'error').mockImplementation(() => {})
      const Bare = defineComponent({
        setup() {
          const api = useOurModal({ autoShow: false })
          return { api }
        },
        template: '<div />',
      })
      const wrapper = mount(Bare)
      mountedWrappers.push(wrapper)
      await flushPromises()
      wrapper.vm.api.show()
      expect(err).toHaveBeenCalledWith('useOurModal show problem')
      err.mockRestore()
    })

    it('hide() with no modal ref does not throw', async () => {
      const Bare = defineComponent({
        setup() {
          return { api: useOurModal({ autoShow: false }) }
        },
        template: '<div />',
      })
      const wrapper = mount(Bare)
      mountedWrappers.push(wrapper)
      await flushPromises()
      expect(() => wrapper.vm.api.hide()).not.toThrow()
    })
  })

  describe('navigation guard', () => {
    function guard() {
      return mockBeforeEach.mock.calls[mockBeforeEach.mock.calls.length - 1][0]
    }

    it('lets navigation through when no modal is shown', async () => {
      mountWith({ autoShow: false })
      await flushPromises()
      const next = vi.fn()
      guard()({ query: {} }, {}, next)
      expect(next).toHaveBeenCalledWith()
    })

    it('cancels navigation and hides the modal when shown', async () => {
      const { hideSpy } = mountWith()
      await flushPromises()
      const next = vi.fn()
      guard()({ query: {} }, {}, next)
      expect(hideSpy).toHaveBeenCalledTimes(1)
      expect(next).toHaveBeenCalledWith(false)
    })

    it('lets a noguard navigation through even when shown', async () => {
      const { hideSpy } = mountWith()
      await flushPromises()
      const next = vi.fn()
      guard()({ query: { noguard: 'true' } }, {}, next)
      expect(hideSpy).not.toHaveBeenCalled()
      expect(next).toHaveBeenCalledWith()
    })

    it('copes with a route with no query', async () => {
      mountWith()
      await flushPromises()
      const next = vi.fn()
      guard()(undefined, {}, next)
      expect(next).toHaveBeenCalledWith(false)
    })

    it('stops guarding after hide()', async () => {
      const { getApi } = mountWith()
      await flushPromises()
      getApi().hide()
      const next = vi.fn()
      guard()({ query: {} }, {}, next)
      expect(next).toHaveBeenCalledWith()
    })
  })

  describe('on a page kept alive while the member is elsewhere', () => {
    let hideSpy
    let show

    function guard() {
      return mockBeforeEach.mock.calls[mockBeforeEach.mock.calls.length - 1][0]
    }

    function mountParkable() {
      hideSpy = vi.fn()
      const StubModal = defineComponent({
        setup(_, { expose }) {
          expose({ show: vi.fn(), hide: hideSpy })
          return () => h('div')
        },
      })
      const Page = defineComponent({
        name: 'ParkablePage',
        components: { StubModal },
        setup() {
          const ours = useOurModal()
          show = ours.show
          return { modal: ours.modal }
        },
        template: '<StubModal ref="modal" />',
      })
      const Other = defineComponent({
        name: 'OtherPage',
        render: () => h('div'),
      })
      const onPage = ref(true)
      const wrapper = mount(
        defineComponent({
          render: () =>
            h(KeepAlive, null, {
              default: () => h(onPage.value ? Page : Other),
            }),
        })
      )
      mountedWrappers.push(wrapper)
      return onPage
    }

    it('does not stop navigation while the page is parked', async () => {
      const onPage = mountParkable()
      await flushPromises()
      onPage.value = false
      await nextTick()

      const next = vi.fn()
      guard()({ query: {} }, {}, next)

      expect(next).toHaveBeenCalledWith()
    })

    // The modal is drawn at the end of <body>, so parking the page leaves it there.
    it('closes when the page is parked, so it does not sit over the next page', async () => {
      const onPage = mountParkable()
      await flushPromises()

      // Message in a member's profile leaves with the modal still open.
      const next = vi.fn()
      guard()({ query: { noguard: true } }, {}, next)
      expect(next).toHaveBeenCalledWith()
      expect(hideSpy).not.toHaveBeenCalled()

      onPage.value = false
      await nextTick()

      expect(hideSpy).toHaveBeenCalledTimes(1)
    })

    it('does not stop the first navigation once the page is back on screen', async () => {
      const onPage = mountParkable()
      await flushPromises()
      onPage.value = false
      await nextTick()
      onPage.value = true
      await nextTick()

      const next = vi.fn()
      guard()({ query: {} }, {}, next)

      expect(next).toHaveBeenCalledWith()
    })

    it('guards again when it is shown on the page that is back on screen', async () => {
      const onPage = mountParkable()
      await flushPromises()
      onPage.value = false
      await nextTick()
      onPage.value = true
      await nextTick()
      show()

      const next = vi.fn()
      guard()({ query: {} }, {}, next)

      expect(next).toHaveBeenCalledWith(false)
    })
  })

  describe('unmount', () => {
    it('unregisters the navigation guard', async () => {
      const unregister = vi.fn()
      mockBeforeEach.mockReturnValueOnce(unregister)
      const { wrapper } = mountWith()
      await flushPromises()
      wrapper.unmount()
      expect(unregister).toHaveBeenCalledTimes(1)
    })
  })
})
