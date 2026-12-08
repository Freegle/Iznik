import { describe, it, expect, vi, beforeEach, afterEach } from 'vitest'
import { mount, flushPromises } from '@vue/test-utils'
import { ref } from 'vue'

import UnsubscribePage from '~/pages/unsubscribe/[[id]].vue'

// Smoke test for the logged-out unsubscribe page: it should mount and render the
// email-entry form (with an EmailValidator). The detailed behaviour is covered
// elsewhere without a full page mount, which is unreliable here for template-ref
// wiring:
//   - the validate-before-proceed gate -> allValidatorsValid.spec.js
//   - the inline error + red invalid border -> EmailValidator.spec.js
//   - the Contact-us modal not auto-opening on load -> useOurModal.spec.js

const forget = vi.hoisted(() => vi.fn())
const routerPush = vi.hoisted(() => vi.fn())

vi.mock('~/stores/auth', () => ({
  useAuthStore: () => ({
    unsubscribe: vi.fn(),
    forget,
    loggedInEver: false,
    forceLogin: false,
  }),
}))

// Logged-out by default; a test can set these before mounting.
const meState = vi.hoisted(() => ({
  me: null,
  myid: null,
  loggedIn: false,
  // When set, useMe hands out this ref so a test can populate the member after mount.
  myidRef: null,
}))

vi.mock('~/composables/useMe', () => ({
  useMe: () => ({
    me: ref(meState.me),
    myid: meState.myidRef ?? ref(meState.myid),
    loggedIn: ref(meState.loggedIn),
  }),
}))

vi.mock('~/composables/useBuildHead', () => ({
  buildHead: vi.fn().mockReturnValue({}),
}))

// The page loads ConfirmModal with defineAsyncComponent, so it is mocked as a module. The
// stand-in shows the page's title and has one button that confirms.
vi.mock('~/components/ConfirmModal.vue', () => ({
  __esModule: true,
  default: {
    name: 'ConfirmModal',
    props: ['title', 'message'],
    emits: ['confirm', 'hidden'],
    template:
      '<div class="confirm-modal"><span class="confirm-title">{{ title }}</span><button class="confirm-yes" @click="$emit(\'confirm\')" /></div>',
  },
}))

vi.mock('~/components/EmailValidator.vue', () => ({
  default: {
    name: 'EmailValidator',
    template: '<input class="email-validator" />',
    emits: ['update:email', 'update:valid'],
  },
}))

function mountPage() {
  return mount(UnsubscribePage, {
    global: {
      stubs: {
        'client-only': { template: '<div><slot /></div>' },
        SpinButton: {
          props: ['label'],
          emits: ['handle'],
          template:
            '<button class="spin-btn" :data-label="label" @click="$emit(\'handle\', () => {})" />',
        },
        SupportLink: { template: '<span />' },
        ContactSupportModal: { template: '<div />' },
        ForgetFailModal: { template: '<div />' },
        NoticeMessage: { template: '<div><slot /></div>' },
        ExternalLink: { template: '<a><slot /></a>' },
        DeletedRestore: { template: '<div />' },
        NuxtLink: { template: '<a><slot /></a>' },
        'nuxt-link': { template: '<a><slot /></a>' },
        'b-row': { template: '<div><slot /></div>' },
        'b-col': { template: '<div><slot /></div>' },
        'b-button': { template: '<button><slot /></button>' },
        'v-icon': { template: '<i />' },
      },
    },
  })
}

describe('pages/unsubscribe/[[id]].vue', () => {
  beforeEach(() => {
    vi.clearAllMocks()
    // nuxt-app.js (aliased as #imports) reads these globals; logged-out + no
    // confirm query so the email-entry branch renders.
    globalThis.__testUseRoute = () => ({ params: { id: '0' }, query: {} })
    globalThis.__testUseRouter = () => ({
      push: vi.fn(),
      replace: () => {},
      currentRoute: { value: { path: '/' } },
    })
  })

  afterEach(() => {
    delete globalThis.__testUseRoute
    delete globalThis.__testUseRouter
    meState.me = null
    meState.myid = null
    meState.loggedIn = false
    meState.myidRef = null
  })

  it('offers get-fewer-emails and delete-account options when logged in', async () => {
    // There's only one national community, so there is no per-community
    // "leave a group" picker any more - just the email-frequency settings
    // link and full account deletion.
    meState.me = { id: 42 }
    meState.myid = 42
    meState.loggedIn = true

    const wrapper = mountPage()
    await flushPromises()

    expect(wrapper.text()).toContain('Get fewer emails')
    expect(wrapper.text()).toContain('Delete your account')
  })

  it('mounts without error when logged out', async () => {
    let err = null
    try {
      mountPage()
      await flushPromises()
    } catch (e) {
      err = e
    }
    expect(err).toBeNull()
  })

  it('renders the email-entry form (with a validator) when logged out', async () => {
    const wrapper = mountPage()
    await flushPromises()

    expect(wrapper.findAll('.email-validator').length).toBeGreaterThan(0)
  })

  // The emailed delete-account link logs the member in from its u and k, but that login
  // finishes after this page has mounted. Seeing no member yet must not be read as "the
  // link was already used": the account would be reported removed and left in place.
  //
  // The page is prerendered, and on a prerendered page route.query is empty when the page
  // mounts (app.vue and donate.vue read window.__initSearch for the same reason). So these
  // tests give the router an EMPTY query and put the link's query in window.__initSearch,
  // which is what production sees. A test that handed the page a populated route.query would
  // pass here and do nothing in production.
  //
  // Arriving by the link never deletes by itself: anyone can make the site send the link to
  // another person's address, and a mail scanner that runs JavaScript opens it. The member
  // has to click Delete in the confirmation.
  describe('the emailed delete-account link', () => {
    beforeEach(() => {
      vi.useFakeTimers()
      forget.mockResolvedValue(undefined)
      window.__initSearch = '?u=42&k=made-up-key&confirm=1'
      globalThis.__testUseRoute = () => ({
        params: { id: '42' },
        query: {},
      })
      globalThis.__testUseRouter = () => ({
        push: routerPush,
        replace: () => {},
        currentRoute: { value: { path: '/' } },
      })
    })

    afterEach(() => {
      vi.useRealTimers()
      delete window.__initSearch
    })

    it('asks first once the login from the link completes, and deletes nothing yet', async () => {
      const myidRef = ref(null)
      meState.myidRef = myidRef

      const wrapper = mountPage()
      await flushPromises()

      // Login not finished: nothing deleted, no question yet, and not told it is already gone.
      expect(forget).not.toHaveBeenCalled()
      expect(wrapper.find('.confirm-modal').exists()).toBe(false)
      expect(routerPush).not.toHaveBeenCalledWith('/unsubscribe/unsubscribed')

      myidRef.value = 42
      await flushPromises()

      expect(wrapper.find('.confirm-title').text()).toBe(
        'Permanently delete your account?'
      )
      expect(forget).not.toHaveBeenCalled()
    })

    it('deletes the account only when the member confirms', async () => {
      meState.myid = 42
      meState.me = { id: 42 }

      const wrapper = mountPage()
      await flushPromises()
      expect(forget).not.toHaveBeenCalled()

      await wrapper.find('.confirm-yes').trigger('click')
      await flushPromises()

      expect(forget).toHaveBeenCalledTimes(1)
      expect(routerPush).toHaveBeenCalledWith('/unsubscribe/unsubscribed')
    })

    it('does nothing when logged in as someone else', async () => {
      meState.myid = 7
      meState.me = { id: 7 }

      const wrapper = mountPage()
      await flushPromises()

      expect(wrapper.find('.confirm-modal').exists()).toBe(false)
      expect(wrapper.text()).toContain("you're logged in as")
      expect(forget).not.toHaveBeenCalled()
    })

    it('says the account is gone when the link was already used', async () => {
      // No u and k left in the link and no stored session: nobody will log in.
      window.__initSearch = '?confirm=1'

      const wrapper = mountPage()
      await flushPromises()

      expect(routerPush).toHaveBeenCalledWith('/unsubscribe/unsubscribed')
      expect(wrapper.find('.confirm-modal').exists()).toBe(false)
      expect(forget).not.toHaveBeenCalled()
    })

    it('does not ask when the link has no confirm', async () => {
      window.__initSearch = '?u=42&k=made-up-key'
      meState.myid = 42
      meState.me = { id: 42 }

      const wrapper = mountPage()
      await flushPromises()

      expect(wrapper.find('.confirm-modal').exists()).toBe(false)
      expect(forget).not.toHaveBeenCalled()
    })
  })
})
